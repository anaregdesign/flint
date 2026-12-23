#!/usr/bin/env bash
# Run the live Go tests, or a supplied command, against a disposable local cluster.
set -euo pipefail
umask 077
repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
fixture_namespace() {
    (cd "$repo/server" && go run -mod=readonly ./integration/fixturens)
}
export FLINT_NAMESPACE=${FLINT_NAMESPACE-flint}
selected=$(fixture_namespace)
provision=("$selected")
# A normal issuer uses one namespace. Only the standalone isolation test
# requests another, validated using the same environment parser.
if [[ $# -eq 0 && -n ${FLINT_TEST_OTHER_NAMESPACE:-} ]]; then
    other=$(FLINT_NAMESPACE="$FLINT_TEST_OTHER_NAMESPACE" fixture_namespace)
    if [[ "$other" == "$selected" ]]; then
        echo 'The isolation test requires distinct namespace names.' >&2
        exit 1
    fi
    provision+=("$other")
else
    unset FLINT_TEST_OTHER_NAMESPACE
fi
# Canonical Keyspace names contain no quotes or JSON escapes.
namespaces=$(printf '"%s",' "${provision[@]}")
namespaces="[${namespaces%,}]"
# Grant the two coordinators access only to their own Keyspaces.
grants=$(printf 'coordinator/flint-fixture=flashlight.%s,' "${provision[@]}")
grants+=$(printf 'coordinator/whistle-fixture=whistle.%s,' "${provision[@]}")
grants=${grants%,}
host=${DOCKER_HOST:-$(docker context inspect --format '{{.Endpoints.docker.Host}}')}
if [[ "$host" != unix://* ]]; then
    echo 'The test fixture requires a local Docker daemon.' >&2
    exit 1
fi

# Multi-platform indexes for Carabiner v0.7.0, Flashlight v0.22.0 and Hitch Store v0.24.0.
flashlight=${FLINT_TEST_INIT_IMAGE:-ghcr.io/anaregdesign/flashlight@sha256:9897e610ae33fa731e344537a76454955f4049cfd31de195ff5674b0e1a537e2}
export CARABINER_IMAGE=${FLINT_TEST_CARABINER_IMAGE:-ghcr.io/anaregdesign/carabiner@sha256:c09dd475a0b49c6d6bc6e3c15336401106da72c05146302622e70d2df4b02ba6}
ttl_worker=${FLINT_TEST_CARABINER_TTL_WORKER:-false}
case "$ttl_worker" in
    true)
        if [[ -z ${FLINT_TEST_CARABINER_IMAGE:-} ]]; then
            echo 'Set FLINT_TEST_CARABINER_IMAGE to a compatible Carabiner image before enabling the Flashlight TTL worker.' >&2
            exit 2
        fi
        case ",${COMPOSE_PROFILES:-}," in
            *,flashlight-ttl,*) ;;
            *) export COMPOSE_PROFILES="${COMPOSE_PROFILES:+$COMPOSE_PROFILES,}flashlight-ttl" ;;
        esac
        ;;
    false) ;;
    *) echo 'FLINT_TEST_CARABINER_TTL_WORKER must be true or false.' >&2; exit 2 ;;
esac
case ",${COMPOSE_PROFILES:-}," in
    *,flashlight-ttl,*)
        if [[ $ttl_worker != true ]]; then
            echo 'The flashlight-ttl Compose profile requires FLINT_TEST_CARABINER_TTL_WORKER=true and an explicit compatible image.' >&2
            exit 2
        fi
        ;;
esac
store=ghcr.io/anaregdesign/hitch-store@sha256:0af45d2edc42ff36050e1817cfb1a91df72153be376328857b5c8579f3d0fe27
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

stores=3
extra=
if [[ -n ${FLINT_SCALE_PARTITIONS:-} ]]; then
    case "$FLINT_SCALE_REPLICAS:$FLINT_SCALE_PARTITIONS" in
        1:2|2:2) ;;
        2:9) stores=9 ;;
        *) echo 'Invalid disposable scale profile' >&2; exit 2 ;;
    esac
    extra='hitch roster clientAuth URI:hitch://operator/ops'
    grants+=",operator/ops=whistle.$selected"
    if ((stores==9)); then
        for id in {4..9}; do
            extra+=$'\n'"hitch store-$id serverAuth,clientAuth DNS:store-$id,URI:hitch://store/$id"
        done
    fi
    # Keep this public SDK consumer outside every Flint module.
    mkdir "$work/roster-tool"
    cp "$repo/scripts/testdata/roster.go" "$work/roster-tool/"
    (
        cd "$work/roster-tool"
        export GOWORK=off
        go mod init example.org/flint-scale
        go mod edit -require=github.com/anaregdesign/hitch/sdk@v0.18.0
        go mod tidy
        CGO_ENABLED=0 GOOS=linux GOARCH="$(docker version --format '{{.Server.Arch}}')" go build -mod=readonly -o "$work/roster-tool/check" .
        chmod 755 "$work/roster-tool/check"
    )
    export FLINT_SCALE_STORE="$store"
    echo "Flint scale Store=$store Carabiner=$CARABINER_IMAGE Flashlight=$flashlight"
fi

certificates() {
    local authority role usage san dir
    for authority in hitch flashlight; do
        openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
            -subj "/CN=$name-$authority" -config /dev/null -addext basicConstraints=critical,CA:TRUE \
            -addext keyUsage=critical,keyCertSign -keyout "$work/$authority.key" -out "$work/$authority.pem"
    done
    while read -r authority role usage san; do
        [[ -n $role ]] || continue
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
hitch whistle-coordinator clientAuth URI:hitch://coordinator/whistle-fixture
flashlight server serverAuth IP:127.0.0.1,DNS:carabiner,DNS:carabiner-peer
flashlight document clientAuth URI:spiffe://flint.test/document
$extra
EOF
}

certificates
source "$repo/scripts/local-whistle.sh"
network_args=(network create)
if [[ -n ${HITCH_FIXTURE_SUBNET:-} ]]; then
    network_args+=(--subnet "$HITCH_FIXTURE_SUBNET")
fi
network=$(docker "${network_args[@]}" "$name")
run=(docker run --network "$name" --label "flint.fixture=$name")
incarnation=$(openssl rand -hex 16)
splits="flashlight.$selected:03"
if ((stores==9)); then
    positions=("whistle.$selected/flint.events/"{0..8})
    fixture=(python3 -B "$repo/scripts/testdata/leaders.py")
    splits=$("${fixture[@]}" splits "${positions[@]}")
fi
for ((id=1; id<=stores; id++)); do
    args=()
    if ((id<=3)); then
        args+=(--env HITCH_STORE_BOOTSTRAP=true --env HITCH_CLUSTER_INCARNATION="$incarnation" --env HITCH_STORE_SPLITS="$splits")
        if ((stores==9)); then args+=(-p 127.0.0.1::8443); fi
    elif ((id==4)); then
        "${fixture[@]}" ready --name "$name" --tls "$work/roster" "${positions[@]}"
    fi
    "${run[@]}" --detach --network-alias "store-$id" --name "$name-store-$id" \
        --mount type=volume,target=/var/lib/hitch \
        --mount "type=bind,source=$work/store-$id,target=/tls,readonly" \
        --env HITCH_STORE_ID="$id" --env HITCH_STORE_DATA_DIR=/var/lib/hitch \
        --env HITCH_STORE_KEYSPACE_GRANTS="$grants" --env HITCH_STORE_MESSAGING="$WHISTLE_FIXTURE_POLICY" \
        --env HITCH_STORE_SEEDS="$seeds" "${args[@]}" \
        --env HITCH_TLS_CA_FILE=/tls/ca.pem --env HITCH_TLS_CERT_FILE=/tls/cert.pem \
        --env HITCH_TLS_KEY_FILE=/tls/key.pem "$store" >/dev/null
done

if ((stores==9)); then
    "${fixture[@]}" spread --name "$name" --tls "$work/roster" "${positions[@]}"
fi

namespace=("${run[@]}" --mount "type=bind,source=$work/coordinator,target=/hitch,readonly"
    --env FLASHLIGHT_HITCH_MODE=direct --env FLASHLIGHT_HITCH_SEEDS="$seeds"
    --env FLASHLIGHT_HITCH_CA_FILE=/hitch/ca.pem --env FLASHLIGHT_HITCH_CERT_FILE=/hitch/cert.pem
    --env FLASHLIGHT_HITCH_KEY_FILE=/hitch/key.pem)

# Wait for an authenticated read of the empty Keyspace. Never retry initialization.
for attempt in {1..15}; do
    "${namespace[@]}" --rm --entrypoint /usr/local/bin/flashlight --env FLASHLIGHT_NAMESPACES="$namespaces" \
        --mount "type=bind,source=$work/server,target=/tls,readonly" \
        --env FLASHLIGHT_TLS_CERT_FILE=/tls/cert.pem --env FLASHLIGHT_TLS_KEY_FILE=/tls/key.pem \
        --env FLASHLIGHT_TLS_CLIENT_CA_FILE=/tls/ca.pem \
        --env 'FLASHLIGHT_TLS_DOCUMENT_CLIENT_URIS=["spiffe://flint.test/document"]' \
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
for target in "${provision[@]}"; do
    "${namespace[@]}" --rm --entrypoint /usr/local/bin/flashlight-init \
        --env 'FLASHLIGHT_TTL_COLLECTIONS=["flint"]' --env FLASHLIGHT_NAMESPACE="$target" \
        --env 'FLASHLIGHT_INDEXES=[
          {"collection":"flint","name":"by_expiry","fields":[{"path":["expiry_ms"],"type":"int64"}]},
          {"collection":"flint","name":"by_audit_expiry","fields":[{"path":["audit_order"],"type":"int64"}]}
        ]' "$flashlight"
done

if [[ $ttl_worker == true && $# -eq 0 ]]; then
    "${run[@]}" --detach --name "$name-flashlight-worker" \
        --mount "type=bind,source=$work/coordinator,target=/hitch,readonly" \
        --env CARABINER_MODE=worker --env CARABINER_WORKERS=flashlight \
        --env FLASHLIGHT_WORKLOADS=ttl --env FLASHLIGHT_NAMESPACES="$namespaces" \
        --env FLASHLIGHT_HITCH_MODE=direct --env FLASHLIGHT_HITCH_SEEDS="$seeds" \
        --env FLASHLIGHT_HITCH_CA_FILE=/hitch/ca.pem \
        --env FLASHLIGHT_HITCH_CERT_FILE=/hitch/cert.pem \
        --env FLASHLIGHT_HITCH_KEY_FILE=/hitch/key.pem \
        "$CARABINER_IMAGE" >/dev/null
fi

export FLINT_CARABINER_CA_FILE="$work/document/ca.pem"
export FLINT_FLASHLIGHT_CERT_FILE="$work/document/cert.pem"
export FLINT_FLASHLIGHT_KEY_FILE="$work/document/key.pem"
start_server() {
    local role=$1 alias=$2
    "${namespace[@]}" --detach --name "$name-$role" --network-alias "$alias" --publish 127.0.0.1::8080 --publish 127.0.0.1::8081 \
        --mount "type=bind,source=$work/server,target=/tls,readonly" \
        --mount "type=bind,source=$WHISTLE_FIXTURE_DIR/coordinator,target=/coordinator,readonly" \
        --mount "type=bind,source=$WHISTLE_FIXTURE_DIR/credentials,target=/credentials,readonly" \
        --mount "type=bind,source=$WHISTLE_FIXTURE_DIR/ca.pem,target=/whistle-ca.pem,readonly" \
        --env CARABINER_MODE=serve --env CARABINER_PRODUCTS=whistle,flashlight \
        --env CARABINER_LISTEN_ADDR=:8080 \
        --env CARABINER_TLS_CERT_FILE=/tls/cert.pem --env CARABINER_TLS_KEY_FILE=/tls/key.pem \
        --env CARABINER_HEALTH_ADDR=:8081 \
        --env FLASHLIGHT_NAMESPACES="$namespaces" --env FLASHLIGHT_TLS_CLIENT_CA_FILE=/tls/ca.pem \
        --env 'FLASHLIGHT_TLS_DOCUMENT_CLIENT_URIS=["spiffe://flint.test/document"]' \
        --env WHISTLE_HITCH_SEEDS="$seeds" \
        --env WHISTLE_HITCH_CA_FILE=/coordinator/ca.pem --env WHISTLE_HITCH_CERT_FILE=/coordinator/cert.pem \
        --env WHISTLE_HITCH_KEY_FILE=/coordinator/key.pem --env WHISTLE_HITCH_POLICY_FILE=/coordinator/messaging.json \
        --env WHISTLE_NAMESPACES="$WHISTLE_FIXTURE_NAMESPACES" --env WHISTLE_TLS_CLIENT_CA_FILE=/whistle-ca.pem \
        "$CARABINER_IMAGE" >/dev/null
    wait_server "$role"
}
wait_server() {
    local role=$1 url health
    health="http://$(docker port "$name-$role" 8081/tcp)" || return 1
    url="https://$(docker port "$name-$role" 8080/tcp)" || {
        docker logs "$name-$role" >&2
        return 1
    }
    for _ in {1..60}; do
        if [[ $(curl -q --silent --noproxy '*' --max-time 3 --output /dev/null \
            --write-out '%{http_code}' "$health/readyz") == 204 ]]; then
            echo "$url"
            return
        fi
        sleep 0.25
    done
    docker logs "$name-$role" >&2
    return 1
}
FLINT_CARABINER_URL=$(start_server primary carabiner)
FLINT_TEST_FLASHLIGHT_PEER_URL=$(start_server peer carabiner-peer)
export FLINT_CARABINER_URL FLINT_TEST_FLASHLIGHT_PEER_URL
if [[ $# -gt 0 ]]; then
    export FLINT_TEST_FLASHLIGHT_NETWORK="$name"
    export FLINT_TEST_CARABINER_INTERNAL_URL=https://carabiner:8080
    export FLINT_TEST_FLASHLIGHT_TLS_DIR="$work/document"
    export FLINT_TEST_FLASHLIGHT_HITCH_TLS_DIR="$work/coordinator"
    "$@"
    if ((stores==9)); then
        "${fixture[@]}" check --name "$name" --tls "$work/roster" "${positions[@]}"
    fi
else
    if [[ -n ${FLINT_TEST_OTHER_NAMESPACE:-} ]]; then
        publication() {
            FLINT_TEST_PUBLICATION_PHASE="$1" go -C "$repo/server" test -mod=readonly -race -count=1 \
                -timeout=1m -v -run '^TestNamespacePublication$' ./internal/whistle
        }
        publication publish
        docker restart "$name-primary" >/dev/null
        FLINT_CARABINER_URL=$(wait_server primary)
        publication recover
    fi
    cd "$repo/server"
    go test -mod=readonly -race -count=1 -timeout=3m -v -run '^TestFlashlight' ./integration
fi
