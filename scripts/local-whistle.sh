# Sourced by local.sh only. Provision Whistle with a separate coordinator,
# three fresh Store identities and no credentials shared with the issuer.
export WHISTLE_FIXTURE_DIR="$work/whistle"
mkdir -p "$WHISTLE_FIXTURE_DIR"
(
 cd "$WHISTLE_FIXTURE_DIR"
 openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
   -subj /CN=whistle-fixture -config /dev/null -addext basicConstraints=critical,CA:TRUE \
   -addext keyUsage=critical,keyCertSign -keyout ca.key -out ca.pem
 while read -r role usage san; do
    mkdir "$role"
    cp ca.pem "$role/"
    openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -config /dev/null \
       -subj "/CN=$role" -keyout "$role/key.pem" -out request.csr
    openssl x509 -req -in request.csr -CA ca.pem -CAkey ca.key \
       -set_serial "0x$(openssl rand -hex 16)" -days 1 -out "$role/cert.pem" -extfile /dev/stdin <<EOF
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature
extendedKeyUsage=$usage
subjectAltName=$san
EOF
 done <<EOF
store-1 serverAuth,clientAuth DNS:whistle-store-1,URI:hitch://store/1
store-2 serverAuth,clientAuth DNS:whistle-store-2,URI:hitch://store/2
store-3 serverAuth,clientAuth DNS:whistle-store-3,URI:hitch://store/3
coordinator clientAuth URI:hitch://coordinator/whistle-fixture
whistle serverAuth DNS:whistle
worker serverAuth DNS:worker
EOF
 mkdir credentials
 python3 - <<'PY'
import json, pathlib, secrets

def credential(directory, name):
    path = pathlib.Path(directory, name)
    path.write_text(secrets.token_hex(32))
    return "/" + str(path)

policy, topics = [], []
# Each source and its private redrive topic have the same partition count.
# Each partition processes one head at a time, including its retry delay.
for lane, partitions, attempts, first, maximum in (
    ("reconcile", 1, 5, "1s", "8s"),
    ("mail.auth", 4, 6, "1s", "15s"),
    ("mail.notification", 2, 8, "2s", "60s"),
    ("events", 2, 10, "5s", "5m"),
    ("purge", 2, 12, "5s", "10m"),
):
    source = "flint." + lane
    group = source + ".worker"
    retry = source + ".redrive"
    for name in (source, retry):
        policy.append(dict(keyspace="whistle", id=name, partitions=partitions, publishers=["whistle-fixture"],
                           groups={group: ["whistle-fixture"]}, retention_bytes=1048576, retain_until_ack=True))
    push = dict(endpoint="https://worker:8443/push/" + lane, timeout="20s",
                token_file=credential("credentials", lane+".push"))
    operator = dict(name="ops", token_file=credential("coordinator", lane+".operator"))
    subscription = dict(name=group, redrive_topic=retry, push=push, operators=[operator],
                        max_in_flight=partitions, retry=dict(max_attempts=attempts, initial_backoff=first,
                                                          max_backoff=maximum, multiplier=2, jitter=True))
    topic = dict(name=source, publish_token_file=credential("credentials", lane+".publish"),
                 subscriptions=[subscription])
    if lane == "reconcile":
        topic["tick_interval"] = "5s"
    topics.append(topic)

pathlib.Path("coordinator/messaging.json").write_text(json.dumps(policy))
pathlib.Path("topics.json").write_text(json.dumps(topics))
PY
 chmod 755 store-* coordinator credentials whistle worker
 chmod 444 store-*/*.pem coordinator/* credentials/* whistle/*.pem worker/*.pem
)
WHISTLE_FIXTURE_POLICY=$(cat "$WHISTLE_FIXTURE_DIR/coordinator/messaging.json")
WHISTLE_FIXTURE_TOPICS=$(cat "$WHISTLE_FIXTURE_DIR/topics.json")
WHISTLE_FIXTURE_INCARNATION=$(openssl rand -hex 16)
export WHISTLE_FIXTURE_POLICY WHISTLE_FIXTURE_TOPICS WHISTLE_FIXTURE_INCARNATION
