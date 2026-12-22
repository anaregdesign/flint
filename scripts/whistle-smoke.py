"""Exercise Whistle's operator API against the disposable Compose fixture only."""

import http.client
import json
import os
from pathlib import Path
import re
import secrets
import socket
import ssl
import sys
import time

from partition_progress import Sample, progressed


def check(condition, message):
    if not condition:
        sys.exit(message)


binding = re.fullmatch(r"127\.0\.0\.1:([0-9]+)", sys.argv[1]) if len(sys.argv) == 2 else None
check(binding and 1 <= int(binding[1]) <= 65535 and
      re.fullmatch(r"flint-test-[0-9a-f]{16}", os.getenv("FLINT_TEST_FLASHLIGHT_NETWORK", "")),
      "Run through scripts/compose-smoke.sh with the private Carabiner port")
fixture = Path(os.environ["WHISTLE_FIXTURE_DIR"])
check(fixture.parent == Path(os.environ["FLINT_TEST_FLASHLIGHT_TLS_DIR"]).parent,
      "Expected disposable Whistle credentials")


def client_context(role):
    tls = ssl.create_default_context(cafile=os.environ["FLINT_CARABINER_CA_FILE"])
    tls.minimum_version = ssl.TLSVersion.TLSv1_3
    tls.load_cert_chain(fixture / role / "cert.pem", fixture / role / "key.pem")
    return tls


operator = client_context("operator")
publisher = client_context("publisher")
group = "flint.events.worker"
deadline = time.monotonic() + 30


class Whistle(http.client.HTTPSConnection):
    def connect(self):
        # Dial only loopback while verifying the fixture's DNS identity.
        raw = socket.create_connection(("127.0.0.1", self.port), self.timeout)
        self.sock = self._context.wrap_socket(raw, server_hostname=self.host)


def call(method, body, tls=operator):
    body = {**body, "namespace": os.environ["FLINT_NAMESPACE"]}
    remaining = deadline - time.monotonic()
    check(remaining > 0, f"Timed out in Whistle {method}")
    conn = Whistle("carabiner", int(binding[1]), timeout=min(4, remaining), context=tls)
    try:
        conn.request("POST", "/whistle.v1.WhistleService/" + method, json.dumps(body), {
            "Connect-Protocol-Version": "1", "Content-Type": "application/json",
        })
        res = conn.getresponse()
        check(res.status == 200, f"Whistle {method} returned HTTP {res.status}")
        return json.loads(res.read(512 * 1024))
    finally:
        conn.close()


def check_auth_mail():
    # One initial signup, one with SMTP unavailable, five queued while
    # the Whistle worker was stopped and one during failover. The 503 must
    # not cause an extra publication. The disposable topics start at offset zero.
    expected = 1 + 1 + 5 + 1
    auth = "flint.mail.auth.worker"
    subscription = call("GetSubscription", {"subscription": auth})
    check(subscription["maxInFlight"] == 4, "Unexpected mail.auth concurrency limit")
    while True:
        rows = [call("GetProgress", {"subscription": auth, "lane": "LANE_NORMAL",
                                     "partition": partition}) for partition in range(4)]
        check(all(row["partitions"] == 4 for row in rows), "Unexpected mail.auth partition count")
        check(sum(int(row.get("endOffset", 0)) for row in rows) == expected,
              "Expected exactly one mail.auth publication per signup")
        if sum(int(row.get("settledNext", 0)) for row in rows) == expected:
            break
        time.sleep(0.2)
    check(not call("ListDeadLetters", {"subscription": auth}).get("deadLetters"),
          "Unexpected mail.auth dead letter after SMTP recovery")
    print(f"Whistle settled exactly {expected} mail.auth publications across four partitions")


def set_paused(paused):
    before = call("GetSubscription", {"subscription": group})
    check(before.get("paused", False) != paused and before["maxInFlight"] == (3 if os.getenv("FLINT_SCALE_PARTITIONS") == "9" else 2)
          and not before.get("inFlight"), "Unexpected Whistle subscription state")
    request = {"subscription": group, "paused": paused, "operationId": secrets.token_hex(16),
               "expectedRevision": before.get("revision", "0")}
    action = call("SetPaused", request)
    after = call("GetSubscription", {"subscription": group})
    check(action == call("SetPaused", request) and action["actor"] == "ops"
          and after.get("paused", False) == paused and after["revision"] == action["revision"]
          and int(after["revision"]) == int(request["expectedRevision"]) + 1,
          "Pause or resume did not persist exactly once")


def publish_probe():
    msg = {"topic": "flint.events", "id": "smoke-" + secrets.token_hex(16), "data": "e30="}
    return msg, call("Publish", {"message": msg}, publisher)["publicationId"]


def wait_for(probe, state, cycle):
    message, publication = probe
    while time.monotonic() < deadline:
        event = call("GetEvent", {"publicationId": publication}, publisher)
        status, = event["subscriptions"]
        check(event["id"] == message["id"] and status["subscription"] == group,
              "Unexpected publication or subscription")
        if status["state"] == state and int(status.get("cycle", 0)) == cycle:
            return status
        time.sleep(0.2)
    sys.exit(f"Timed out waiting for Whistle {state} in cycle {cycle}")


def resolve(probe, cycle, method, reason, outcome):
    _, publication = probe
    status = wait_for(probe, "STATE_DEAD_LETTERED", cycle)
    key = status["deadLetterId"]
    letter = call("GetDeadLetter", {"deadLetterId": key})["deadLetter"]
    check(letter["publicationId"] == publication and letter["revision"] == status["revision"]
          and letter["reasonCode"] == "REASON_HTTP_REJECTED", "Expected a rejected Push")
    request = {"deadLetterId": key, "expectedRevision": letter["revision"],
               "operationId": secrets.token_hex(16), "reasonCode": reason}
    result = call(method, request)
    check(result == call(method, request) and result["action"]["outcome"] == outcome
          and result["action"]["actor"] == "ops", f"Unconfirmed Whistle {method}")
    check(result["action"]["operationId"] == request["operationId"], "Crossed resolution")
    return result["action"]


check_auth_mail()

# A valid Whistle message containing {} cannot name a business job. Only
# the isolated events subscription is paused. Periodic reconciliation runs on.
set_paused(True)
try:
    probe = publish_probe()
    _, publication = probe
    ready = wait_for(probe, "STATE_READY", 0)
    check(not ready.get("attempt"), "A paused subscription reserved a delivery")
finally:
    set_paused(False)

resolve(probe, 0, "Redrive", "REASON_RETRY_APPROVED", "STATE_REDRIVE_QUEUED")
resolve(probe, 1, "Discard", "REASON_UNPROCESSABLE", "STATE_DISCARDED")
wait_for(probe, "STATE_DISCARDED", 1)
history = call("ListDeliveryHistory", {"subscription": group, "publicationId": publication})
attempts = [(row["lane"], row["attempt"], row["httpStatus"]) for row in history["records"]
            if row.get("reasonCode") == "REASON_HTTP_REJECTED"]
check(attempts == [(lane, n, 400) for lane in ("LANE_NORMAL", "LANE_REDRIVE") for n in (1, 2)],
      "Expected two Worker HTTP 400 responses on each Whistle lane")
check(not call("ListDeadLetters", {"subscription": group}).get("deadLetters"),
      "Events DLQ still contains open work")
print("Whistle pause, resume, rejected Push, retries, redrive and discard passed")


def progress():
    rows = [call("GetProgress", {"subscription": group, "lane": "LANE_NORMAL",
                                 "partition": part}) for part in range(2)]
    check(all(r["partitions"] == 2 and r.get("partition", 0) == i
              for i, r in enumerate(rows)), "Wrong events partitions")
    return rows


def positions(rows, key):
    return [int(row.get(key, 0)) for row in rows]


def drained():
    while True:
        rows = progress()
        if positions(rows, "endOffset") == positions(rows, "settledNext") == positions(rows, "hitchNext"):
            return rows
        time.sleep(0.1)


def check_partition_progress():
    base = positions(drained(), "endOffset")
    probes = []
    # Routing is opaque. Observe the two high-water marks while paused
    # instead of trying to select a partition with a client-supplied key.
    set_paused(True)
    try:
        for _ in range(48):
            probes.append(publish_probe())
            high = positions(progress(), "endOffset")
            while sum(high) < sum(base) + len(probes):
                time.sleep(0.1)
                high = positions(progress(), "endOffset")
            check(sum(high) == sum(base) + len(probes), "Unexpected extra event")
            if all(end > start for start, end in zip(base, high)):
                break
        else:
            sys.exit("Sample did not cover both event partitions")
    finally:
        set_paused(False)

    check(len({pub for _, pub in probes}) == len(probes), "Repeated publication ID")
    outcomes = [{}, {}]
    for item in probes:
        _, pub = item
        resolve(item, 0, "Discard", "REASON_UNPROCESSABLE", "STATE_DISCARDED")
        wait_for(item, "STATE_DISCARDED", 0)
        records = call("ListDeliveryHistory", {"subscription": group, "publicationId": pub})
        pair = [row for row in records["records"] if row.get("reasonCode") == "REASON_HTTP_REJECTED"]
        check([row["attempt"] for row in pair] == [1, 2], "Missing normal Worker attempts")
        partition = pair[0].get("partition", 0)
        offset = int(pair[0].get("offset", 0))
        check(partition in (0, 1) and offset not in outcomes[partition]
              and all(row["publicationId"] == pub and row["subscription"] == group
                      and row["lane"] == "LANE_NORMAL" and row["httpStatus"] == 400
                      and row.get("partition", 0) == partition and int(row.get("offset", 0)) == offset
                      for row in pair), "Unexpected delivery history")
        outcomes[partition][offset] = tuple(int(row["reservedAt"]) for row in pair)

    rows = drained()
    samples = []
    for i, row in enumerate(rows):
        check(set(outcomes[i]) == set(range(base[i], high[i])), "Missing event offsets")
        first, retry = outcomes[i][base[i]]
        samples.append(Sample(base[i], high[i] - base[i], len(outcomes[i]),
                              int(row["endOffset"]), int(row["settledNext"]),
                              int(row["hitchNext"]), first, retry))
    check(progressed(*samples), "A partition stalled before retry or did not settle")
    check(not call("ListDeadLetters", {"subscription": group}).get("deadLetters"),
          "Unexpected pending event dead letters")
    print(f"Both event partitions progressed before either retry and settled {len(probes)} publications")


# Independent of the mail timing and the single-publication redrive test.
deadline = time.monotonic() + 120
if os.getenv("FLINT_SCALE_PARTITIONS"):
    import scale_probe
    scale_probe.run(sys.modules[__name__])
else:
    check_partition_progress()
