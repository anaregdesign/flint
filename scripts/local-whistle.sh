# Sourced before bootstrapping the disposable Hitch cluster.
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
publisher clientAuth URI:spiffe://flint.test/publisher
operator clientAuth URI:spiffe://flint.test/operator
worker serverAuth DNS:worker
EOF
 mkdir credentials
 cp -R "$work/whistle-coordinator" coordinator
 python3 - <<'PY'
import json, pathlib, secrets, os
namespace = os.environ["FLINT_NAMESPACE"]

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
    ("events", int(os.getenv("FLINT_SCALE_PARTITIONS", "2")), 10, "5s", "5m"),
    ("purge", 2, 12, "5s", "10m"),
):
    source = "flint." + lane
    group = source + ".worker"
    retry = source + ".redrive"
    for name in (source, retry):
        policy.append(dict(keyspace="whistle." + namespace, id=name, partitions=partitions, publishers=["whistle-fixture"],
                           groups={group: ["whistle-fixture"]}, retention_bytes=1048576, retain_until_ack=True))
    push = dict(endpoint="https://worker:8443/push/" + lane, timeout="20s",
                token_file=credential("credentials", lane+".push"))
    operator = dict(name="ops", client_uri="spiffe://flint.test/operator")
    subscription = dict(name=group, redrive_topic=retry, push=push, operators=[operator],
                        max_in_flight=partitions, retry=dict(max_attempts=attempts, initial_backoff=first,
                                                          max_backoff=maximum, multiplier=2, jitter=True))
    topic = dict(name=source, publish_client_uri="spiffe://flint.test/publisher",
                 subscriptions=[subscription])
    if lane == "reconcile":
        topic["tick_interval"] = "30s"
        topic["tick_on_assignment"] = True
    topics.append(topic)

scopes = [dict(name=namespace, topics=topics)]
if other := os.getenv("FLINT_TEST_OTHER_NAMESPACE"):
    peer_topics = json.loads(json.dumps(topics))
    for topic in peer_topics:
        topic["subscriptions"][0]["push"]["token_file"] = credential("credentials", "peer-" + topic["name"] + ".push")
    scopes.append(dict(name=other, topics=peer_topics))
    policy += [dict(item, keyspace="whistle." + other) for item in policy]
pathlib.Path("coordinator/messaging.json").write_text(json.dumps(policy))
pathlib.Path("topics.json").write_text(json.dumps(scopes))
PY
 chmod 755 coordinator credentials publisher operator worker
 chmod 444 coordinator/* credentials/* publisher/*.pem operator/*.pem worker/*.pem ca.pem
)
WHISTLE_FIXTURE_POLICY=$(cat "$WHISTLE_FIXTURE_DIR/coordinator/messaging.json")
WHISTLE_FIXTURE_NAMESPACES=$(cat "$WHISTLE_FIXTURE_DIR/topics.json")
export WHISTLE_FIXTURE_POLICY WHISTLE_FIXTURE_NAMESPACES
# Only the non-interactive smoke test needs quick retries and discard.
if [[ ${!#} -ef "$repo/scripts/compose-smoke.sh" ]]; then
    WHISTLE_FIXTURE_NAMESPACES=$(python3 - <<'PY'
import json, os
scopes = json.loads(os.environ["WHISTLE_FIXTURE_NAMESPACES"])
topics = scopes[0]["topics"]
events, = (item for item in topics if item["name"] == "flint.events")
route, = events["subscriptions"]
# Keep the same two HTTP failures and leave room to observe both heads
# before either retries. This affects only synthetic events after timing.
if os.getenv("FLINT_SCALE_PARTITIONS") == "9":
    route["max_in_flight"] = 3
route["retry"] = dict(max_attempts=2, initial_backoff="3s", max_backoff="3s")
route["operators"][0]["discard"] = True
print(json.dumps(scopes))
PY
    )
fi
