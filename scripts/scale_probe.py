"""Disposable deployment and observation, separate from Flint request handling."""

import json
import os
from pathlib import Path
import secrets
import subprocess
import time

from scale_evidence import Operation, accept


def run(api):
    n = int(os.environ["FLINT_SCALE_PARTITIONS"])
    replicas = int(os.environ["FLINT_SCALE_REPLICAS"])
    compose = json.loads(os.environ["FLINT_SCALE_COMPOSE"])
    network = os.environ["FLINT_TEST_FLASHLIGHT_NETWORK"]
    work = Path(os.environ["WHISTLE_FIXTURE_DIR"]).parent
    store = os.environ["FLINT_SCALE_STORE"]
    check = api.check
    api.deadline = time.monotonic() + 300
    origin = time.monotonic()
    print(f"Scale origin_ms={int(time.time() * 1000)}", flush=True)
    expires_ms = int((time.time() + 300) * 1000)

    def command(*args):
        return subprocess.check_output(args, text=True, timeout=40).strip()

    a = command(*compose, "ps", "-q", "carabiner-worker")
    b = network + "-scale-2"

    def state(action="inspect"):
        return json.loads(command(
            "docker", "run", "--rm", "--label", "flint.fixture=" + network, "--network", network,
            "--entrypoint", "/roster", "-v", f"{work}/roster-tool/check:/roster:ro",
            "-v", f"{work}/whistle-coordinator:/coordinator:ro", "-v", f"{work}/roster:/operator:ro",
            store, os.environ["FLINT_NAMESPACE"], str(n), action))

    def assigned(owners, label):
        limit = time.monotonic() + 55
        while time.monotonic() < limit:
            rows = state()
            if all(r["Owner"] == owner and r["Epoch"] > 0 and r["LeaseActive"] for r, owner in zip(rows, owners, strict=True)):
                print(f"Scale {label} assignment_s={time.monotonic() - origin:.6f} "
                      f"owners={[r['Owner'] for r in rows]} epochs={[r['Epoch'] for r in rows]}", flush=True)
                return rows
            time.sleep(.15)
        raise RuntimeError(f"Assignment timeout for {label}")

    def split():
        command(*compose, "run", "--no-deps", "-d", "--name", b, "-e",
                "WHISTLE_CONSUMER_ID=scale-2", "carabiner-worker")
        state("split")
        return assigned(["scale-1" if i % 2 == 0 else "scale-2" for i in range(n)], "join")

    def progress():
        rows = [api.call("GetProgress", {"subscription": api.group, "lane": "LANE_NORMAL",
                                          "partition": part}) for part in range(n)]
        check(all(r["partitions"] == n and r.get("partition", 0) == i
                  for i, r in enumerate(rows)), "Wrong scale partition")
        return rows

    def settled():
        while True:
            rows = progress()
            high = api.positions(rows, "endOffset")
            if high == api.positions(rows, "settledNext") == api.positions(rows, "hitchNext"):
                return high
            time.sleep(.05)

    budget = api.call("GetSubscription", {"subscription": api.group})["maxInFlight"]
    check(budget == (3 if n == 9 else 2), "Mismatched global admission budget")
    first_owner = ["scale-1"] * n
    settled()
    state("first")
    current = assigned(first_owner, "initial")
    if replicas == 2:
        current = split()
    print(f"Scale sample replicas={replicas} partitions={n} max_in_flight={budget}", flush=True)
    time.sleep(1)

    def hold_first_attempts():
        # Only suspend this fixture's delivery target. The broker and its
        # shared, durable admission counter remain live on both replicas.
        worker = command(*compose, "ps", "-q", "worker")
        project = command("docker", "inspect", "-f", '{{index .Config.Labels "com.docker.compose.project"}}', worker)
        check(project == network, "Refusing to suspend a foreign worker")
        command("docker", "pause", worker)
        try:
            api.set_paused(False)
            limit = time.monotonic() + 2
            held = 0
            while time.monotonic() < limit:
                count = api.call("GetSubscription", {"subscription": api.group}).get("inFlight", 0)
                check(0 <= count <= budget, "Exceeded global admission")
                held = held + 1 if count == budget else 0
                if held == 2:
                    print(f"Scale admission slots={count}/{budget} partitions={n} held_samples=2", flush=True)
                    return count
                time.sleep(.15 if held else .02)
            raise RuntimeError("Did not observe the configured global limit")
        finally:
            command("docker", "unpause", worker)

    # Learn offsets at append time. A paused, isolated subscription and a
    # single sequential publisher let each increment identify its operation.
    def batch(label, full=False, target=None, while_queued=None):
        baseline = settled()
        cursor = list(baseline)
        probes = []
        entered = int(time.time() * 1000)
        if full:
            api.set_paused(True)
        try:
            for j in range(160):
                message = {"topic": "flint.events", "id": "scale-" + secrets.token_hex(16),
                           "correlationId": "shared-observation", "data": "e30="}
                body = {"message": message}
                pub = api.call("Publish", body, api.publisher)["publicationId"]
                if j == 0:
                    for _ in range(3):
                        repeated = api.call("Publish", body, api.publisher)
                        check(repeated["publicationId"] == pub, "Hot ID deduplication failed")
                high = api.positions(progress(), "endOffset")
                while high == cursor:
                    time.sleep(.02)
                    high = api.positions(progress(), "endOffset")
                delta = [x - y for x, y in zip(high, cursor)]
                check(sorted(delta) == [0] * (n - 1) + [1], "Missing, duplicate or foreign event")
                part = delta.index(1)
                probes.append(((message, pub), part, cursor[part]))
                cursor = high
                if full and min(x - y for x, y in zip(cursor, baseline)) > 0 and max(
                        x - y for x, y in zip(cursor, baseline)) >= 3:
                    break
                if not full and (target is None or cursor[target] > baseline[target]):
                    break
            else:
                raise RuntimeError("Incomplete partition coverage")
            if while_queued:
                while_queued()
        except BaseException:
            if full:
                api.set_paused(False)
            raise
        if full:
            occupied = hold_first_attempts()

        ids = {item[1]: i + 1 for i, (item, _, _) in enumerate(probes)}
        check(len(ids) == len(probes), "Crossed publication identities")
        ops = []
        attempts = []
        histories = [[] for _ in baseline]
        for probe, part, offset in probes:
            _, pub = probe
            action = api.resolve(probe, 0, "Discard", "REASON_UNPROCESSABLE", "STATE_DISCARDED")
            api.wait_for(probe, "STATE_DISCARDED", 0)
            history = api.call("ListDeliveryHistory", {"subscription": api.group, "publicationId": pub})
            records = history["records"]
            effects = [r for r in records if r.get("outcome") == "STATE_DISCARDED"]
            pair = [r for r in records if r.get("reasonCode") == "REASON_HTTP_REJECTED"]
            check([r["attempt"] for r in pair] == [1, 2] and effects == [action]
                  and not history.get("nextPageToken"), "Invalid terminal history")
            check(all(r["publicationId"] == pub and r["subscription"] == api.group
                      and r["lane"] == "LANE_NORMAL" and r["httpStatus"] == 400
                      and r.get("partition", 0) == part and int(r.get("offset", 0)) == offset
                      for r in pair), "Operation and delivery identity diverged")
            check(action["publicationId"] == pub and action["subscription"] == api.group
                  and action["lane"] == "LANE_NORMAL" and action.get("partition", 0) == part
                  and int(action.get("offset", 0)) == offset, "Crossed terminal identity")
            rows = [(int(row["reservedAt"]), int(row["finishedAt"])) for row in pair]
            check(all(entered <= start <= end for start, end in rows)
                  and rows[0][1] <= rows[1][0], "Invalid attempt clock")
            histories[part].append((offset, rows))
            attempts.extend(rows)
            ops.append(Operation(ids[pub], ids[action["publicationId"]], part, offset, len(pair),
                                 len(effects), int(action["operationId"], 16), rows[0][0], rows[1][1]))
        check(settled() == cursor, "Unconfirmed durable offsets")
        check(not api.call("ListDeadLetters", {"subscription": api.group}).get("deadLetters"),
              "Unresolved events")
        for i, events in enumerate(histories):
            check([offset for offset, _ in events] == list(range(baseline[i], cursor[i])), "Missing offset")
            for (_, left), (_, right) in zip(events, events[1:]):
                check(left[-1][1] <= right[0][0], "Hot partition overtook a blocked head")
        # Reservation timestamps can precede actual slot admission. Keep
        # interval overlap diagnostic and use the shared counter for admission.
        peak = max([1] + [sum(a <= start < b for a, b in attempts) for start, _ in attempts])
        check(time.monotonic() < api.deadline, "Expired sample")
        if full:
            check(accept(n, budget, occupied, expires_ms, ops), "Rejected scale evidence")
            heads = [events[0][1] for events in histories]
            check(max(head[0][0] for head in heads) < min(head[1][0] for head in heads),
                  "A partition stalled behind another retry")
        if target is not None:
            offset, rows = histories[target][0]
            if label == "KILL":
                check(rows[0][0] >= lost["Lease"], "Lost partition dispatched before lease expiry")
            print(f"Scale {label} target={target} offset={offset} target_first_ms={rows[0][0]} "
                  f"target_final_attempt_ms={rows[-1][1]}", flush=True)
        print(f"Scale {label} submitted={len(probes)} redeliveries={len(attempts)-len(ops)} "
              f"first_ms={min(op.first for op in ops)} settled_s={time.monotonic()-origin:.6f} "
              f"settled_ms={int(time.time()*1000)} baseline={baseline} settled={cursor} interval_overlap={peak} "
              f"attempts_ms={histories}", flush=True)

    # The post-idle publish and queued handoffs have no resume signal.
    batch("idle")
    batch("blocked", full=True)
    if replicas == 1:
        current = split()

    def stop(container, signal, code):
        label = command("docker", "inspect", "-f", '{{index .Config.Labels "flint.fixture"}}', container)
        check(label == network, "Refusing a non-fixture worker")
        if signal == "TERM":
            command("docker", "stop", "-t", "30", container)
        else:
            command("docker", "kill", "--signal=KILL", container)
        status = command("docker", "inspect", "-f", "{{.State.Status}} {{.State.ExitCode}}", container)
        check(status == f"exited {code}", f"Unexpected {signal} status")

    stop(b, "TERM", 0)
    released = state()
    for i in range(1, n, 2):
        check(not released[i]["Owner"] and released[i]["Lease"] == 0
              and released[i]["Epoch"] > current[i]["Epoch"], "Missing graceful handoff")

    def graceful():
        check(state()[1]["Next"] == released[1]["Next"], "Released position advanced without an owner")
        state("first")
        assigned(first_owner, "TERM")

    batch("TERM", target=1, while_queued=graceful)

    stop(a, "KILL", 137)
    lost = state()[0]

    def abrupt():
        check(lost["Owner"] == "scale-1" and lost["LeaseActive"] and lost["Lease"] > int(time.time() * 1000),
              "Lost assignment was released or expired before observation")
        command("docker", "start", b)
        state("second")
        recovered = assigned(["scale-2"] * n, "KILL")
        check(recovered[0]["Epoch"] > lost["Epoch"] and int(time.time()*1000) >= lost["Lease"],
              "Unmanaged ownership changed without lease expiry")
        print(f"Scale lost_epoch={lost['Epoch']} lease_until_ms={lost['Lease']}", flush=True)

    batch("KILL", target=0, while_queued=abrupt)
    stop(b, "TERM", 0)
