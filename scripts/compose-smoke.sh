#!/usr/bin/env bash
# Run inside scripts/flashlight-test.sh scripts/local.sh with a locally built image.
set -euo pipefail
if [[ ! ${FLINT_TEST_FLASHLIGHT_NETWORK:-} =~ ^flint-test-[0-9a-f]{16}$ || -z ${FLINT_TEST_SECRETS_DIR:-} ]]; then
    echo 'Run scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh' >&2
    exit 1
fi
# Leave an interactive fixture's loopback ports alone. local.sh owns and
# removes the private directory containing the override, outside the mounts.
override=$(mktemp "$FLINT_TEST_SECRETS_DIR/../smoke.XXXXXXXX")
cat > "$override" <<'EOF'
services:
  flint:
    ports: !override ["127.0.0.1::8443", "127.0.0.1::8081"]
  flint-peer:
    ports: !override ["127.0.0.1::8443", "127.0.0.1::8081"]
  worker:
    ports: ["127.0.0.1::8081"]
  mailpit:
    ports: !override ["127.0.0.1::8025"]
EOF
if [[ -n ${FLINT_SCALE_PARTITIONS:-} ]]; then
    cat >> "$override" <<'EOF'
  carabiner-worker:
    environment:
      WHISTLE_CONSUMER_ID: scale-1
EOF
fi
compose=(docker compose --project-name "$FLINT_TEST_FLASHLIGHT_NETWORK" -f deploy/compose/compose.yaml -f "$override" --profile failover)
if [[ ${FLINT_TEST_CARABINER_TTL_WORKER:-false} == true ]]; then
    compose+=(--profile flashlight-ttl)
fi
"${compose[@]}" config --quiet
cleanup() {
    local status=$?
    if [[ -n ${FLINT_SCALE_PARTITIONS:-} ]]; then
        "${compose[@]}" unpause worker >/dev/null 2>&1 || true
        docker rm -fv "$FLINT_TEST_FLASHLIGHT_NETWORK-scale-2" >/dev/null 2>&1 || true
    fi
    if (( status )); then
        services=(flint-init flint worker carabiner-worker)
        if [[ ${FLINT_TEST_CARABINER_TTL_WORKER:-false} == true ]]; then
            services+=(flashlight-worker)
        fi
        "${compose[@]}" logs --tail 20 "${services[@]}" >&2
    fi
    "${compose[@]}" down --timeout 30 --volumes
}
trap cleanup EXIT
"${compose[@]}" up -d
if [[ ${FLINT_TEST_CARABINER_TTL_WORKER:-false} == true ]]; then
    ttl_worker=$("${compose[@]}" ps --quiet flashlight-worker)
    if [[ -z $ttl_worker ]] || [[ $(docker inspect -f '{{.State.Status}}' "$ttl_worker") != running ]]; then
        if [[ -n $ttl_worker ]]; then docker logs "$ttl_worker" >&2; fi
        echo 'The selected Carabiner Flashlight TTL worker is not running.' >&2
        exit 1
    fi
    "${compose[@]}" stop flashlight-worker >/dev/null
    ttl_prefix=$(openssl rand -hex 8)
    FLINT_TEST_CARABINER_TTL_PREFIX="$ttl_prefix" go -C server test -mod=readonly -count=1 \
        -timeout=45s -v -run '^TestCarabinerServeRetainsExpiredDocument$' ./integration
    docker start "$ttl_worker" >/dev/null
    ttl_worker=$("${compose[@]}" ps --quiet flashlight-worker)
    if [[ -z $ttl_worker ]] || [[ $(docker inspect -f '{{.State.Status}}' "$ttl_worker") != running ]]; then
        if [[ -n $ttl_worker ]]; then docker logs "$ttl_worker" >&2; fi
        echo 'The selected Carabiner Flashlight TTL worker did not restart.' >&2
        exit 1
    fi
    FLINT_TEST_CARABINER_TTL_PREFIX="$ttl_prefix" go -C server test -mod=readonly -count=1 \
        -timeout=75s -v -run '^TestTTLWorkerRemovesOnlyEligibleDocument$' ./integration
fi
python3 - "$FLINT_TEST_SECRETS_DIR/tls.crt" "${compose[@]}" <<'PY'
import http.client
import json
import os
from pathlib import Path
import re
import ssl
import subprocess
import sys
import time

issuer = "https://localhost:8443"
tls = ssl.create_default_context(cafile=sys.argv[1])
compose = sys.argv[2:]


def published(service, target):
    binding = subprocess.check_output([*compose, "port", service, str(target)], text=True).strip()
    match = re.fullmatch(r"127\.0\.0\.1:([0-9]+)", binding)
    if not match or not 1 <= int(match.group(1)) <= 65535:
        sys.exit(f"Expected a loopback port for {service}")
    return int(match.group(1))


primary = published("flint", 8443)
peer = published("flint-peer", 8443)
mailpit = published("mailpit", 8025)
if len({primary, peer, mailpit}) != 3:
    sys.exit("Expected three independent loopback ports")


def request(path, payload=None, *, mailbox=False, port=None, bearer=None, key=None):
    # Route directly to one loopback socket while keeping the single public
    # issuer, Host, TLS name and Origin across both processes.
    headers = {}
    if mailbox:
        conn = http.client.HTTPConnection("127.0.0.1", mailpit, timeout=3)
        headers["Host"] = "localhost:8025"
    else:
        conn = http.client.HTTPSConnection("localhost", port or primary, context=tls, timeout=3)
        headers["Host"] = "localhost:8443"
        if key:
            headers["Idempotency-Key"] = key
        if bearer:
            headers["Authorization"] = "Bearer " + bearer
    try:
        if payload is None:
            conn.request("GET", path, headers=headers)
        else:
            headers["Content-Type"] = "application/json"
            if not bearer:
                headers["Origin"] = issuer
            conn.request("POST", path, json.dumps(payload), headers)
        res = conn.getresponse()
        return res.status, res.read()
    finally:
        conn.close()


def wait_for(check, name, interval=0.5):
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        try:
            result = check()
            if result:
                return result
        except (OSError, http.client.HTTPException):
            pass
        time.sleep(interval)
    sys.exit(f"Timed out waiting for {name}")


def check_port(port, path):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=3)
    try:
        conn.request("GET", path)
        res = conn.getresponse()
        if res.read() or res.getheader("Cache-Control") != "no-store":
            sys.exit("Unexpected private probe response")
        return res.status
    finally:
        conn.close()


def probe(service, path="/readyz"):
    return check_port(published(service, 8081), path)


wait_for(lambda: probe("flint") == 204, "Flint readiness")
wait_for(lambda: probe("worker") == 204, "Worker readiness")
for path in ("/livez", "/readyz", "/healthz"):
    if request(path)[0] != 404:
        sys.exit("Probe exposed on the public issuer")
secrets = Path(sys.argv[1]).parent
metrics = (secrets / "metrics-token").read_text().strip()
operator = (secrets / "operator-token").read_text().strip()
status, data = request("/metrics", bearer=metrics)
if status != 200 or b"flint_http_requests_total " not in data:
    sys.exit("Unable to read process counters with the monitoring credential")
if (request("/metrics")[0] != 403 or request("/metrics", bearer=operator)[0] != 403 or
        request("/operator", {"action": "audit"}, bearer=metrics)[0] != 403):
    sys.exit("Monitoring and operator credentials must be separate")
print("Read-only monitoring credential and operator separation passed")
if probe("flint", "/livez") != 204 or request("/")[0] != 200:
    sys.exit("Liveness or web UI check failed")
status, data = request("/.well-known/openid-configuration")
if status != 200 or json.loads(data)["issuer"] != issuer:
    sys.exit("Discovery returned the wrong issuer")
status, data = request("/api/appearance")
appearance = json.loads(data)
if status != 200 or appearance["display_name"] != "flint" or appearance["theme"] != "mono" or not appearance["version"]:
    sys.exit("Unexpected default appearance")


def request_signup(address, key=None):
    if request("/api/signup", {"email": address}, key=key)[0] != 202:
        sys.exit("Signup failed")

def confirmation_link(address):
    def confirmation():
        status, data = request("/api/v1/messages", mailbox=True)
        if status == 200:
            for msg in json.loads(data)["messages"]:
                if any(to["Address"] == address for to in msg["To"]):
                    return msg["ID"]

    return read_confirmation(wait_for(confirmation, "Mailpit signup message", 0.02))


def read_confirmation(mid):
    status, data = request("/api/v1/message/" + mid, mailbox=True)
    if status != 200 or json.loads(data)["From"]["Name"] != appearance["display_name"]:
        sys.exit("Unexpected sender display name")
    prefix = issuer + "/verify-email?purpose=signup#token="
    match = re.search(re.escape(prefix) + r"([A-Za-z0-9_-]+)", json.loads(data)["Text"])
    if status != 200 or not match:
        sys.exit("Missing confirmation link")
    return {"purpose": "signup", "token": match.group(1)}


def verify(verification, port):
    status, data = request("/api/verify", verification, port=port)
    if status != 200 or not json.loads(data).get("grant"):
        sys.exit("Email verification failed")
    return json.loads(data)["grant"]


def stop(service):
    container = subprocess.check_output([*compose, "ps", "-q", service], text=True).strip()
    subprocess.run([*compose, "stop", "-t", "30", service], check=True)
    state = subprocess.check_output(
        ["docker", "inspect", "-f", "{{.State.Status}} {{.State.ExitCode}}", container], text=True
    )
    if state.strip() != "exited 0":
        sys.exit(f"{service} shutdown failed")


def stopped_container(service):
    return subprocess.check_output([*compose, "ps", "-aq", service], text=True).strip()


def start(service, container=None):
    # Restart this exact container. The offline initializer must never rerun.
    container = container or stopped_container(service)
    launch = time.monotonic()
    subprocess.run(["docker", "start", container], check=True, stdout=subprocess.DEVNULL)
    return launch


def signup(address):
    request_signup(address)
    return confirmation_link(address)


def pending_mail():
    output = subprocess.check_output(["go", "test", "-mod=readonly", "-count=1", "-v",
                                      "-run", "^TestPendingMail$", "./integration"],
                                     cwd="server", text=True)
    result = re.search(r"publication fingerprint ([A-Za-z0-9_-]{43})", output)
    if not result:
        sys.exit("Could not inspect the five pending mail jobs")
    return result[1]


begin = time.monotonic()
verification = signup("smoke@example.test")
print(f"First signup to mailbox {time.monotonic()-begin:.2f}s")
verify(verification, primary)
if request("/api/verify", verification)[0] != 401:
    sys.exit("Verification link replay was not rejected")
print("HTTPS, Discovery, signup, STARTTLS delivery and single-use verification passed")

# Let a real SMTP attempt fail before restoring the relay. The Worker
# returns 503 so Whistle can retry without another signup or publication.
def transient_failures():
    logs = subprocess.check_output([*compose, "logs", "--no-color", "worker"], text=True)
    return logs.count("worker push route=mail.auth status=503 ")


before = transient_failures()
subprocess.run([*compose, "stop", "-t", "10", "mailpit"], check=True)
request_signup("retry@example.test")
wait_for(lambda: transient_failures() > before, "temporary SMTP failure on mail.auth")
start("mailpit")
mailpit = published("mailpit", 8025)
confirmation_link("retry@example.test")
print("Whistle retried mail.auth after SMTP recovery")

# Stop Whistle delivery during API processing. No issuer replica or
# in-process task may be needed to drain the sealed jobs after recovery.
stop("carabiner-worker")
stop("worker")
batch = [f"queued-{i}@example.test" for i in range(5)]
for i, address in enumerate(batch):
    request_signup(address, f"disposable-mail-{i}")
stop("flint")
stop("flint-peer")
# The five jobs must survive losing both issuer processes, the Worker and
# the first Carabiner replica. Never run an initializer on restart.
pending = pending_mail()
network = os.environ["FLINT_TEST_FLASHLIGHT_NETWORK"]
rpc = network + "-primary"
label = subprocess.check_output(["docker", "inspect", "--format",
    '{{index .Config.Labels "flint.fixture"}}', rpc], text=True).strip()
if label != network:
    sys.exit("Expected a disposable Carabiner replica")
subprocess.run(["docker", "restart", rpc], check=True, stdout=subprocess.DEVNULL)

def rebound(target):
    binding = subprocess.check_output(["docker", "port", rpc, f"{target}/tcp"], text=True).strip()
    if not re.fullmatch(r"127\.0\.0\.1:[0-9]+", binding):
        sys.exit("Expected a loopback port after restart")
    # Docker Desktop may briefly return port zero while rebinding.
    return int(binding.split(":")[1])


rpc_port = wait_for(lambda: rebound(8080), "Carabiner RPC port")
health_port = wait_for(lambda: rebound(8081), "Carabiner health port")
os.environ["FLINT_CARABINER_URL"] = f"https://127.0.0.1:{rpc_port}"
wait_for(lambda: check_port(health_port, "/readyz") == 204,
    "Carabiner readiness after restart")
# Preserve the original total including the second fingerprint and both
# container lookups. Compare before starting either delivery process.
begin = time.monotonic()
rechecked = pending_mail()
checked = time.monotonic()
if rechecked != pending:
    sys.exit("Pending Whistle publications changed across restart")
print("Five Whistle IDs preserved without any Outbox records before Worker restart")
worker_id = stopped_container("worker")
graph_id = stopped_container("carabiner-worker")
worker_start = start("worker", worker_id)
graph_start = start("carabiner-worker", graph_id)

# Observe the entire inbox in one pass. A slow first address must not
# obscure earlier delivery of another message. Validate each distinct link.
observed = {}
arrival = []
def collect_confirmations():
    status, data = request("/api/v1/messages", mailbox=True)
    if status == 200:
        for msg in json.loads(data)["messages"]:
            for to in msg["To"]:
                address = to["Address"]
                if address in batch and address not in observed:
                    observed[address] = read_confirmation(msg["ID"])
                    arrival.append(time.monotonic())
    return len(observed) == len(batch)


wait_for(collect_confirmations, "all distinct queued confirmations", 0.02)
queued = [observed[address] for address in batch]
if len({link["token"] for link in queued}) != len(batch):
    sys.exit("Repeated confirmation link")
sys.path.insert(0, "scripts")
sys.dont_write_bytecode = True
from scale_evidence import recipients as grants_match, timed
if not timed(int.from_bytes(pending.encode(), "big"), int.from_bytes(rechecked.encode(), "big"),
             begin, checked, worker_start, graph_start,
             arrival[0], arrival[-1], graph_start + 90, list(observed)):
    sys.exit("Rejected restart evidence")
print(f"Carabiner worker restart to {len(batch)} deliveries with both Servers stopped {arrival[-1]-begin:.2f}s (legacy total including pending check)")
observation_times = ", ".join(f"{t-begin:.6f}" for t in arrival)
print(f"Scale restart checked={checked-begin:.6f}s worker={worker_start-begin:.6f}s "
      f"graph={graph_start-begin:.6f}s observations_s=[{observation_times}]", flush=True)
for name, origin in [("legacy", begin), ("flint-worker", worker_start), ("carabiner-worker", graph_start)]:
    print(f"Stopped Servers origin={name} first_s={arrival[0]-origin:.3f} all_5_s={arrival[-1]-origin:.3f}", flush=True)

def check_queued_mailbox():
    status, data = request("/api/v1/messages", mailbox=True)
    if status != 200:
        sys.exit("Missing final confirmation evidence")
    recipients = [to["Address"] for msg in json.loads(data)["messages"] for to in msg["To"]]
    if any(recipients.count(address) != 1 for address in batch):
        sys.exit("Missing or duplicate queued confirmation")


check_queued_mailbox()
stop("worker")
subprocess.run(["go", "test", "-mod=readonly", "-count=1", "-v", "-run", "^TestIndependentCleanup$", "./integration"],
               cwd="server", check=True)
start("flint")
start("flint-peer")
primary = published("flint", 8443)
peer = published("flint-peer", 8443)
wait_for(lambda: probe("flint") == 204, "primary restart")
wait_for(lambda: probe("flint-peer") == 204, "peer restart")
grant_names = []
for confirmation in queued:
    signup_grant = verify(confirmation, primary)
    status, data = request("/api/passkeys/begin", {"mode": "signup", "grant": signup_grant}, port=primary)
    if status != 200:
        sys.exit("Could not verify queued recipient")
    grant_names.append(json.loads(data)["publicKey"]["user"]["name"])
    if request("/api/verify", confirmation, port=peer)[0] != 401:
        sys.exit("Link reuse succeeded with Worker stopped")
if not grants_match(list(batch), grant_names):
    sys.exit("Crossed queued confirmation")
print("Five confirmation grants matched their queued recipients")
print("Five links consumed once and replays rejected on the peer with Worker stopped")
start("worker")

link = Path(subprocess.check_output(
    [sys.executable, "scripts/local-setup.py"], text=True,
    env={**os.environ, "FLINT_TEST_SMOKE_PORT": str(primary)},
).strip())
if link.parent != Path(sys.argv[1]).resolve().parent.parent or link.stat().st_mode & 0o077:
    sys.exit("Setup handoff was not private")
if not re.search(r'https://localhost:8443/setup#grant=[a-zA-Z0-9_-]{43}"', link.read_text()):
    sys.exit("Missing local setup grant")
link.unlink()

# Issue a fresh link on A, redeem it with only B alive, and present B's
# enrollment grant to a restarted A after B has shut down.
wait_for(lambda: probe("flint-peer") == 204, "peer readiness")
address = "failover@example.test"
verification = signup(address)
stop("flint")
wait_for(lambda: probe("flint-peer") == 204, "independent peer readiness")
grant = verify(verification, peer)
start("flint")
primary = published("flint", 8443)
wait_for(lambda: probe("flint") == 204, "primary recovery")
stop("flint-peer")
if probe("flint") != 204 or request("/api/verify", verification)[0] != 401:
    sys.exit("The restarted replica must reject a link already used on its peer")
status, data = request("/api/passkeys/begin", {"mode": "signup", "grant": grant})
if status != 200:
    sys.exit("The restarted replica failed to continue enrollment")
options = json.loads(data)
pk = options["publicKey"]
if pk["rp"]["name"] != appearance["display_name"]:
    sys.exit("Unexpected WebAuthn display name")
if not options["challenge"] or not pk["challenge"] or pk["rp"]["id"] != "localhost" or pk["user"]["name"] != address:
    sys.exit("Unexpected WebAuthn challenge after failover")
stop("flint")
binding = os.environ["FLINT_CARABINER_URL"].removeprefix("https://")
if os.getenv("FLINT_SCALE_PARTITIONS"):
    os.environ["FLINT_SCALE_COMPOSE"] = json.dumps(compose)
    print("Flint scale images", os.environ.get("FLINT_TEST_SERVER_IMAGE", "local"),
          os.environ.get("FLINT_TEST_WORKER_IMAGE", "local"), flush=True)
subprocess.run([sys.executable, "-B", "scripts/whistle-smoke.py", binding], check=True)
stop("worker")
check_queued_mailbox()
print("Final mailbox contains exactly one confirmation for each queued signup")
print("Cross-replica link, replay rejection, WebAuthn begin and graceful shutdown passed")

# Keep the updated loopback binding after the Carabiner restart. Flint is
# stopped, but the separate Carabiner TTL worker can still reclaim expired
# versions. Bound both
# full reads by one verified interval. Never retry a fingerprint mismatch.
interval = subprocess.run(["go", "test", "-mod=readonly", "-count=1", "-v",
                           "-run", "^TestCheckpointInterval$", "./integration"],
                          cwd="server", stdout=subprocess.PIPE, text=True)
if interval.returncode:
    sys.exit(interval.stdout)
bounds = re.findall(r"checkpoint interval ends ([0-9]+)", interval.stdout)
if len(bounds) != 1:
    sys.exit("Missing TTL interval evidence")


def checkpoint():
    return subprocess.check_output([*compose, "run", "--rm", "--no-deps", "-T",
                                    "--entrypoint", "/flint-checkpoint", "flint"], text=True).rstrip("\n")


before = checkpoint()
after = checkpoint()
if time.time() >= int(bounds[0]):
    sys.exit("Offline reads exceeded the verified TTL interval")
if not re.fullmatch(r"[a-zA-Z0-9_-]{43}", before) or before != after:
    sys.exit("Offline checkpoint verification failed")
print("Offline checkpoint verified")
PY

"${compose[@]}" logs worker | grep -E 'worker push route=' | tail -10 || true
