#!/usr/bin/env bash
# Run inside scripts/flashlight-test.sh scripts/local.sh with a locally built image.
set -euo pipefail
if [[ ! ${FLINT_TEST_FLASHLIGHT_NETWORK:-} =~ ^flint-test-[0-9a-f]{16}$ || -z ${FLINT_TEST_SECRETS_DIR:-} ]]; then
    echo 'Run scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh' >&2
    exit 1
fi
compose=(docker compose --project-name "$FLINT_TEST_FLASHLIGHT_NETWORK" -f deploy/compose/compose.yaml --profile failover)
"${compose[@]}" config --quiet
cleanup() {
    "${compose[@]}" down --timeout 30
}
trap cleanup EXIT
"${compose[@]}" up -d
python3 - "$FLINT_TEST_SECRETS_DIR/tls.crt" "${compose[@]}" <<'PY'
import http.client
import json
from pathlib import Path
import re
import ssl
import subprocess
import sys
import time

issuer = "https://localhost:8443"
tls = ssl.create_default_context(cafile=sys.argv[1])
compose = sys.argv[2:]


def request(path, payload=None, *, mailbox=False, port=8443):
    # Route directly to one loopback socket while keeping the single public
    # issuer, Host, TLS name and Origin across both processes.
    headers = {}
    if mailbox:
        conn = http.client.HTTPConnection("localhost", 8025, timeout=3)
    else:
        conn = http.client.HTTPSConnection("localhost", port, context=tls, timeout=3)
        headers["Host"] = "localhost:8443"
    try:
        if payload is None:
            conn.request("GET", path, headers=headers)
        else:
            headers.update({"Content-Type": "application/json", "Origin": issuer})
            conn.request("POST", path, json.dumps(payload), headers)
        res = conn.getresponse()
        return res.status, res.read()
    finally:
        conn.close()


def wait_for(check, name):
    deadline = time.monotonic() + 40
    while time.monotonic() < deadline:
        try:
            result = check()
            if result:
                return result
        except (OSError, http.client.HTTPException):
            pass
        time.sleep(0.5)
    sys.exit(f"Timed out waiting for {name}")


wait_for(lambda: request("/readyz")[0] == 204, "Flint readiness")
if request("/healthz")[0] != 204 or request("/")[0] != 200:
    sys.exit("Liveness or web UI check failed")
status, data = request("/.well-known/openid-configuration")
if status != 200 or json.loads(data)["issuer"] != issuer:
    sys.exit("Discovery returned the wrong issuer")
status, data = request("/api/appearance")
appearance = json.loads(data)
if status != 200 or appearance["display_name"] != "Anareg ID" or appearance["theme"] != "night" or not appearance["version"]:
    sys.exit("Unexpected default appearance")


def signup(address):
    if request("/api/signup", {"email": address})[0] != 200:
        sys.exit("Signup failed")

    def confirmation():
        status, data = request("/api/v1/messages", mailbox=True)
        if status == 200:
            for msg in json.loads(data)["messages"]:
                if any(to["Address"] == address for to in msg["To"]):
                    return msg["ID"]

    mid = wait_for(confirmation, "Mailpit signup message")
    status, data = request("/api/v1/message/" + mid, mailbox=True)
    if json.loads(data)["From"]["Name"] != appearance["display_name"]:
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


verification = signup("smoke@example.test")
verify(verification, 8443)
if request("/api/verify", verification)[0] != 401:
    sys.exit("Verification link replay was not rejected")
print("HTTPS, Discovery, signup, STARTTLS delivery and single-use verification passed")

link = Path(subprocess.check_output([sys.executable, "scripts/local-setup.py"], text=True).strip())
if link.parent != Path(sys.argv[1]).resolve().parent.parent or link.stat().st_mode & 0o077:
    sys.exit("Setup handoff was not private")
if not re.search(r'https://localhost:8443/setup#grant=[a-zA-Z0-9_-]{43}"', link.read_text()):
    sys.exit("Missing local setup grant")
link.unlink()

# Issue a fresh link on A, redeem it with only B alive, and present B's
# enrollment grant to a restarted A after B has shut down.
binding = subprocess.check_output([*compose, "port", "flint-peer", "8443"], text=True).strip()
match = re.fullmatch(r"127\.0\.0\.1:([0-9]+)", binding)
if not match or int(match.group(1)) == 8443:
    sys.exit("Expected a distinct loopback port for the second replica")
peer = int(match.group(1))
wait_for(lambda: request("/readyz", port=peer)[0] == 204, "peer readiness")
address = "failover@example.test"
verification = signup(address)
stop("flint")
wait_for(lambda: request("/readyz", port=peer)[0] == 204, "independent peer readiness")
grant = verify(verification, peer)
subprocess.run([*compose, "start", "flint"], check=True)
wait_for(lambda: request("/readyz")[0] == 204, "primary recovery")
stop("flint-peer")
if request("/readyz")[0] != 204 or request("/api/verify", verification)[0] != 401:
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
print("Cross-replica link, replay rejection, WebAuthn begin and graceful shutdown passed")
PY
