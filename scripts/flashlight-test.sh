#!/usr/bin/env bash
# Run the live Go tests, or a supplied command, against a disposable local cluster.
set -euo pipefail
umask 077
repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
fixture_database() {
    (cd "$repo/server" && go run -mod=readonly ./integration/fixturedb)
}
selected=$(fixture_database)
provision=("$selected")
# A normal issuer uses one database. Only the standalone isolation test
# requests another, validated using the same environment parser.
if [[ $# -eq 0 && -n ${FLINT_TEST_FLASHLIGHT_OTHER_DATABASE:-} ]]; then
    other=$(FLINT_FLASHLIGHT_DATABASE="$FLINT_TEST_FLASHLIGHT_OTHER_DATABASE" fixture_database)
    if [[ "$other" == "$selected" ]]; then
        echo 'The isolation test requires distinct database names.' >&2
        exit 1
    fi
    provision+=("$other")
else
    unset FLINT_TEST_FLASHLIGHT_OTHER_DATABASE
fi
# Canonical Keyspace names contain no quotes or JSON escapes.
databases=$(printf '"%s",' "${provision[@]}")
databases="[${databases%,}]"
# Only the Flashlight coordinator needs access to the provisioned Keyspaces.
grants=$(printf 'coordinator/flint-fixture=%s,' "${provision[@]}")
grants=${grants%,}
host=${DOCKER_HOST:-$(docker context inspect --format '{{.Endpoints.docker.Host}}')}
if [[ "$host" != unix://* ]]; then
    echo 'The test fixture requires a local Docker daemon.' >&2
    exit 1
fi

# Multi-platform indexes from the Flashlight v0.13.3 / Hitch Store v0.19.0 release.
flashlight=ghcr.io/anaregdesign/flashlight@sha256:dfb4bb3d44e836b5375ec67aba96d12c850250f0bee23692219650c57ed74adf
store=ghcr.io/anaregdesign/hitch-store@sha256:65f62c077d1eae477d3ce5328f49aadb23ea11a11ba3c578bfd65c86c9c212c6
seeds=1=https://store-1:8443,2=https://store-2:8443,3=https://store-3:8443
name="flint-test-$(openssl rand -hex 8)"
work=$(mktemp -d "${TMPDIR:-/tmp}/flint-test.XXXXXXXX")
work=$(cd "$work" && pwd -P)
network=
cleanup() {
    local status=$? id
    set +e
    for id in $(docker container ls --all --quiet --filter "label=flint.fixture=$name"); do
        docker container rm --force --volumes "$id" >/dev/null || status=1
    done
    if [[ -n "$network" ]]; then
        docker network rm "$network" >/dev/null || status=1
    fi
    rm -rf -- "$work"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

certificates() {
    local authority role usage san dir
    for authority in hitch flashlight; do
        openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
            -subj "/CN=$name-$authority" -config /dev/null -addext basicConstraints=critical,CA:TRUE \
            -addext keyUsage=critical,keyCertSign -keyout "$work/$authority.key" -out "$work/$authority.pem"
    done
    while read -r authority role usage san; do
        dir="$work/$role"
        mkdir "$dir"
        cp "$work/$authority.pem" "$dir/ca.pem"
        openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -config /dev/null \
            -subj "/CN=$role" -keyout "$dir/key.pem" -out "$work/request.csr"
        openssl x509 -req -in "$work/request.csr" -CA "$dir/ca.pem" -CAkey "$work/$authority.key" \
            -set_serial "0x$(openssl rand -hex 16)" -days 1 -out "$dir/cert.pem" -extfile /dev/stdin <<EOF
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature
extendedKeyUsage=$usage
subjectAltName=$san
EOF
        # Container users can read only their role's mounted files. The parent stays private.
        chmod 755 "$dir"
        chmod 644 "$dir"/*.pem
    done <<EOF
hitch store-1 serverAuth,clientAuth DNS:store-1,URI:hitch://store/1
hitch store-2 serverAuth,clientAuth DNS:store-2,URI:hitch://store/2
hitch store-3 serverAuth,clientAuth DNS:store-3,URI:hitch://store/3
hitch coordinator clientAuth URI:hitch://coordinator/flint-fixture
flashlight server serverAuth IP:127.0.0.1,DNS:flashlight
flashlight document clientAuth URI:spiffe://flint.test/document
EOF
}

certificates
network_args=(network create)
if [[ -n ${HITCH_FIXTURE_SUBNET:-} ]]; then
    network_args+=(--subnet "$HITCH_FIXTURE_SUBNET")
fi
network=$(docker "${network_args[@]}" "$name")
run=(docker run --network "$name" --label "flint.fixture=$name")
incarnation=$(openssl rand -hex 16)
for id in 1 2 3; do
    "${run[@]}" --detach --network-alias "store-$id" --name "$name-store-$id" \
        --mount type=volume,target=/var/lib/hitch \
        --mount "type=bind,source=$work/store-$id,target=/tls,readonly" \
        --env HITCH_STORE_ID="$id" --env HITCH_STORE_DATA_DIR=/var/lib/hitch \
        --env HITCH_STORE_KEYSPACE_GRANTS="$grants" \
        --env HITCH_STORE_SEEDS="$seeds" --env HITCH_STORE_BOOTSTRAP=true \
        --env HITCH_CLUSTER_INCARNATION="$incarnation" --env HITCH_STORE_SPLITS="$selected:03" \
        --env HITCH_TLS_CA_FILE=/tls/ca.pem --env HITCH_TLS_CERT_FILE=/tls/cert.pem \
        --env HITCH_TLS_KEY_FILE=/tls/key.pem "$store" >/dev/null
done

database=("${run[@]}" --mount "type=bind,source=$work/coordinator,target=/hitch,readonly"
    --env FLASHLIGHT_HITCH_MODE=direct --env FLASHLIGHT_HITCH_SEEDS="$seeds"
    --env FLASHLIGHT_HITCH_CA_FILE=/hitch/ca.pem --env FLASHLIGHT_HITCH_CERT_FILE=/hitch/cert.pem
    --env FLASHLIGHT_HITCH_KEY_FILE=/hitch/key.pem)

# Wait for an authenticated read of the empty Keyspace. Never retry initialization.
for attempt in {1..15}; do
    "${database[@]}" --rm --env FLASHLIGHT_DATABASES="$databases" \
        --env FLASHLIGHT_HITCH_OPERATION_TIMEOUT=3s "$flashlight" >"$work/check.log" 2>&1 || true
    if grep -Fq 'Flashlight keyspace is not initialized' "$work/check.log"; then
        break
    fi
    if [[ $attempt == 15 ]]; then
        cat "$work/check.log" >&2
        exit 1
    fi
    sleep 0.5
done
for db in "${provision[@]}"; do
    "${database[@]}" --rm --entrypoint /usr/local/bin/flashlight-init \
        --env FLASHLIGHT_DATABASE="$db" \
        --env 'FLASHLIGHT_INDEXES=[
          {"collection":"flint","name":"by_expiry","fields":[{"path":["expiry_ms"],"type":"int64"}]},
          {"collection":"flint","name":"by_audit_expiry","fields":[{"path":["audit_order"],"type":"int64"}]}
        ]' "$flashlight"
done

export FLINT_FLASHLIGHT_CA_FILE="$work/document/ca.pem"
export FLINT_FLASHLIGHT_CERT_FILE="$work/document/cert.pem"
export FLINT_FLASHLIGHT_KEY_FILE="$work/document/key.pem"
start_server() {
    local role=$1 alias=$2 url
    "${database[@]}" --detach --name "$name-$role" --network-alias "$alias" --publish 127.0.0.1::8080 \
        --mount "type=bind,source=$work/server,target=/tls,readonly" \
        --env FLASHLIGHT_DATABASES="$databases" \
        --env FLASHLIGHT_LISTEN_ADDR=0.0.0.0:8080 \
        --env FLASHLIGHT_TLS_CERT_FILE=/tls/cert.pem --env FLASHLIGHT_TLS_KEY_FILE=/tls/key.pem \
        --env FLASHLIGHT_TLS_CLIENT_CA_FILE=/tls/ca.pem \
        --env 'FLASHLIGHT_TLS_DOCUMENT_CLIENT_URIS=["spiffe://flint.test/document"]' "$flashlight" >/dev/null
    url="https://$(docker port "$name-$role" 8080/tcp)"
    for _ in {1..60}; do
        if curl --silent --fail --noproxy '*' --max-time 1 --output /dev/null \
            --cacert "$FLINT_FLASHLIGHT_CA_FILE" --cert "$FLINT_FLASHLIGHT_CERT_FILE" \
            --key "$FLINT_FLASHLIGHT_KEY_FILE" "$url/readyz"; then
            echo "$url"
            return
        fi
        sleep 0.25
    done
    docker logs "$name-$role" >&2
    return 1
}
FLINT_FLASHLIGHT_URL=$(start_server primary flashlight)
FLINT_TEST_FLASHLIGHT_PEER_URL=$(start_server peer flashlight-peer)
export FLINT_FLASHLIGHT_URL FLINT_TEST_FLASHLIGHT_PEER_URL
if [[ $# -gt 0 ]]; then
    export FLINT_TEST_FLASHLIGHT_NETWORK="$name"
    export FLINT_TEST_FLASHLIGHT_INTERNAL_URL=https://flashlight:8080
    export FLINT_TEST_FLASHLIGHT_TLS_DIR="$work/document"
    "$@"
else
    cd "$repo/server"
    go test -mod=readonly -race -count=1 -timeout=3m -v -run '^TestFlashlight' ./integration
fi
