"""Check the admission, claim and operation receipt vocabulary in the reviewed contract."""

import re
import unicodedata
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1] / "docs"
WORKER = "legacy-delivery.md"
SPEC = "external-specification.md"
WORD = re.compile(r"\w+(?:[./-]\w+)*")
# Reviewed prose and existing domain vocabulary outside the glossary's scope.
# New words in these passages need review even when updating the Git blob ID.
REVIEWED = set("""
assignment hints periodic prompt ticks startup wake.md
100 30 503 5xx A After An Bind Bound CommitOutcomeUnknown Compare Concurrent Continue Create D1
D2 DLQ Equality ErrConflict ErrUnavailable ErrUnknown Execute Failures Flashlight For GetEvent
I/O In Include Index It Keep Late Neither Never On Once One Only Persist Preserve RCPT RP RPC
Re-read Read Recheck Record Redrive Reject Remove Require Reread Resolve Restoring Retry Return
Round SMTP Scope See Server Some Start The There Tick Transport Tx.Commit Unix Unresolved Use
Whistle Worker a about absence absent accelerate acceptance accepted account acquire across
address admission advance after all allocates allowing already ambiguous an and another any
applicable as at atomic atomic-changes attempts authenticated authorize automatic backoff based
batch before bind binding blindly body bounds broker budget budgets by bypass bytes call calls
can candidates cannot case change changes changing checkpoint checks chunk cleanup clock closed
commit completed completing completion conceal configuration confirm confirmed confirms
conflicting consent could crash create creation current cursor cursors cutoff days dead
decision definite definitive deletion deliveries delivery delivery-and-receipt-glossary
dependencies destination different differs digest discoverable down due duplicate earliest
early eligibility empty encrypted epoch even event every exact exclusive execution expired
external external-specification.md fail failed failures finishes finite five fixed
flint.continue.v2 flint.job.v2 flint.reconcile flow followed for four four-second fresh from
full glossary govern grant greatest guard guarded have health hint history identical if
immutable in including inconclusive independent index ingress initial inside interval invalid
investigation invocation is issue issued issuer/history it its job jobs jti key latches late
later least leave leaves letter limits link links live local locally lost mail matching
may means message milliseconds minus missed missing more most multi-step must mutations
negative never new newer next no no-op non-2xx non-reused nonempty nothing notifications
observation observed observing of old on one only operator or original otherwise out outbox
outlive overwrite own owns page pair pending per periodic permits positive premature present
previous primary progress prompts purge puts query re-publication recent reconciliation record
records recovery reference refuses registration rejection relay remain removal remove removed
reopen repeated replace replies reply request requires response restart restore resubmission
resubmit result resurrect retaining retries retry retryable retryably returns revalidate reveal
revoked rollback rounding row rows runs s safe same saved says schedule schedules scheduling
scope second seconds sending seven seven-day signup single-use spent stable stale start state
storage strictly subject submission subsequent succeeds success suffix temporary terms than
that the their these this through timer to token topic transaction transport unapplied under
undo unique unit unless unreadable unresolved until unvisited up use valid values verified
version was when whether window with within without work worker.md write writes zero
""".split())


def passages(worker, spec):
    for filename, text, start, end in [
        (WORKER, worker, "### D1 ·", "### D2 ·"),
        (WORKER, worker, "### D2 ·", "### D3 ·"),
        (SPEC, spec, "### Failures and restore", "- Fence old writers"),
    ]:
        if text.count(start) != 1 or text.count(end) != 1:
            raise ValueError(f"{filename}: missing or duplicated section {start}")
        offset = text.index(start)
        body = text[offset:text.index(end, offset)]
        if not body.strip():
            raise ValueError(f"{filename}: empty section {start}")
        yield filename, text.count("\n", 0, offset) + 1, body


def check(worker, spec):
    glossary = worker.split("## Delivery and receipt glossary\n")
    if len(glossary) != 2:
        raise ValueError(f"{WORKER}: expected one glossary")
    terms = {}
    ids = set()
    for line in glossary[1].splitlines():
        if not line.startswith("| G"):
            continue
        key, name, meaning, source = (s.strip() for s in line.strip("|").split("|"))
        normalized = unicodedata.normalize("NFKC", name).casefold()
        if key in ids or normalized in terms or not (name and meaning and source):
            raise ValueError(f"{WORKER}: duplicate or incomplete entry {key} {name}")
        terms[normalized] = name
        ids.add(key)
    if ids != {f"G{i:02}" for i in range(1, 20)}:
        raise ValueError(f"{WORKER}: missing or unreviewed glossary IDs")
    words = {w for name in terms.values() for w in WORD.findall(name)}
    used = set()
    for filename, line, body in passages(worker, spec):
        for token in WORD.finditer(body):
            raw = token[0]
            if raw not in REVIEWED and raw not in words:
                number = line + body.count("\n", 0, token.start())
                key = unicodedata.normalize("NFKC", raw).casefold()
                suggestion = terms.get(key, "classify this word or register a term")
                raise ValueError(f"{filename}:{number}: {raw!r} → {suggestion}")
        for canonical in terms.values():
            pattern = r"(?<![\w.-])" + r"\s+".join(canonical.split()) + r"(?![\w-])"
            for occurrence in re.finditer(pattern, body, re.IGNORECASE):
                spelling = " ".join(occurrence[0].split())
                if spelling != canonical:
                    number = line + body.count("\n", 0, occurrence.start())
                    raise ValueError(f"{filename}:{number}: {spelling!r} → {canonical}")
                used.add(canonical)
    if unused := set(terms.values()) - used:
        raise ValueError(f"{WORKER}: unused terms {sorted(unused)}")
    return len(used)


# Additional tools, protocol tokens and ordinary prose reviewed for the
# entire wake appendix. Domain spellings come from its glossary.
WAKE_WORDS = REVIEWED | set("""
Archived This commands commands.md contract ended event-driven legacy-delivery.md v0.14.0 v0.15.0
20 Limit eight older resumes unfinished 204 75 Accept Apply Business CA Cancel Carries Checks Close Compose Definition Do Elapsed Empty
End Event-driven Eventual Evidence FL-WAKE-01 FL-WAKE-02 FL-WAKE-03 Final Glossary HTTPS ID
Issue Measurement N No Observe Outbox POST Periodic Process Push Queue Repeated Requirement
Send Serialize Servers Stop Successful Term These They Topic W01 W02 W03 W04 W05 W06 W07
Wake.offer Wake.take acknowledgement addition advancing are assignment_epoch assumes attempt
authority available be bearer behind between bias bit both bounded business busy canonical
channel check claims closing coalesce codec.wake commits compare compose-smoke.sh concurrent
configured confirmations consumer continuation count credentials d1 data decisions dedicated
deferred deletes discovery dispatcher disposable distinct do drops durable each either elapsed
enable epochs events existing expiry extends failure fences fifth fingerprint first
github.com/anaregdesign/flint/issues/75 guarantee harmless healthy held host https identity
immediately impose in-flight include independently intervening join keep late-result latency
launch legacy log low-frequency network newly not notification off offer offers
one-publication-per-unit-of-work one-second operation order outcome overhead pages platform
poll private process publication push-boundary put read read-only receipt recipients redirects
restarts resuming returning route rule rules samples scan scans selects separately service
single single-partition so source space still stopped store subscription successful tick
tick_on_assignment time total trusted uint64 unconfirmed unknown unrelated used verification
verify visible wait waiting wake walk while whistle.tick.v1/assignment/N workers
""".split())


MANY_WORDS = WAKE_WORDS | set("""
command commands.md flint-scale-03 scale.md
10 15 25 400 76 Camp Check Delivery Each Exclusive FL-MANY-01 FL-MANY-02 FL-MANY-03 Flint HTTP Hitch
Independent M01 M02 M03 M04 M05 Meaning Missing Remote Resume Run SDK SubscribeMany Tarp This add
affect afterwards aggregate assignments authorized awaiting baseline bodies boundary carrying
comparable contract credit dead-lettering deadlines delay discard does earlier effect end equality
establish event-driven exactly example expected fails fairness fencing fixes five-confirmation fixture
fl-wake-03 general github.com/anaregdesign/flint/issues/76 gives head heads idle lack lease logical
matches measured measurement messages modules normal number offset once outcomes over partition
partitions pass pause per-partition plus polling pool precede produce public publications publish
publishes reach reads receiver receives recorded reservation resource responses sample sends
services settled settlement several shared side smoke solely starts stream streams synthetic
terminal test three-second timers timestamps traffic two unchanged underlying unsettled usage via
""".split())


SCALE_WORDS = MANY_WORDS | set("""
78 Capture Coverage FLINT-SCALE-01 FLINT-SCALE-02 FLINT-SCALE-03 IDs Leave Measure Namespace Observation
Operator Recovery Repeat Report Restart S01 S02 S03 S04 S05 SDKs Separate Store Time Verify abrupt action
active actual addresses administration blocked concurrency confirmation correlation coverage crossed
deduplication defaults fingerprints gaps github.com/anaregdesign/flint/issues/78 global graceful hot
identifiers identities image infer intended issuer launches leaders loss match matched monotonic nine
observations offsets ordering owner period position positions print processes production raw redeliveries
reject rejects replacement replay replica replicas reuse routing separate shutdown slots speedup
subscribe-many.md timeout timings tooling totals trigger using versions worker
Confirm belongs briefly during exceed isolated nine-partition occupied recipient resume suspend testing three
""".split())


def appendix(text, filename, prefix, count, first, words):
    terms = {}
    for number, line in enumerate(text.splitlines(), 1):
        for raw in WORD.findall(line):
            if raw not in words:
                raise ValueError(f"{filename}:{number}: classify {raw!r}")
        if line.startswith("| " + prefix):
            key, term, meaning, requirement, *evidence = (v.strip() for v in line.strip("|").split("|"))
            if key in terms or term in terms.values() or len(evidence) != int(prefix == "W") or not all([term, meaning, *evidence, requirement]):
                raise ValueError(f"{filename}:{number}: incomplete or duplicate entry")
            terms[key] = term
            if text.count(f"## {requirement} ·") != 1:
                raise ValueError(f"{filename}:{number}: missing requirement for {term}")
    if set(terms) != {f"{prefix}{i:02}" for i in range(1, count + 1)}:
        raise ValueError(f"{filename}: missing or unreviewed glossary IDs")
    body = " ".join(text[text.index("## " + first):].split())
    for term in terms.values():
        uses = re.findall(r"(?<![\w-])" + re.escape(term) + r"(?![\w-])", body, re.I)
        if not uses or any(use != term for use in uses):
            raise ValueError(f"{filename}: missing or inconsistent {term}")
    return len(terms)


def check_wake(text):
    return appendix(text, "wake.md", "W", 7, "FL-WAKE-01", WAKE_WORDS)


def check_many(text):
    return appendix(text, "subscribe-many.md", "M", 5, "FL-MANY-01", MANY_WORDS)


def check_scale(text):
    return appendix(text, "scale.md", "S", 5, "FLINT-SCALE-01", SCALE_WORDS)


if __name__ == "__main__":
    scale = (ROOT / "scale.md").read_text()
    print(f"Checked {check_scale(scale)} scale terms.")
    for change, replacement in [("hot key", "hot partition"), ("S04", "S05"),
                                ("Observation", "unspecified"), ("FLINT-SCALE-02", "Worker")]:
        try:
            check_scale(scale.replace(change, replacement, 1))
        except ValueError:
            continue
        raise ValueError(f"Undetected scale glossary mutation: {change}")
    many = (ROOT / "subscribe-many.md").read_text()
    print(f"Checked {check_many(many)} partition terms.")
    for change, replacement in [("settlement", "baseline"), ("M04", "M05"),
                                ("receiver", "unknownReceiver"), ("FL-MANY-02", "Worker")]:
        try:
            check_many(many.replace(change, replacement, 1))
        except ValueError:
            continue
        raise ValueError(f"Undetected partition glossary mutation: {change}")
    wake = (ROOT / "wake.md").read_text()
    print(f"Checked {check_wake(wake)} wake terms.")
    for change, replacement in [("dispatcher", "unknownTerm"), ("Outbox write", "wake"),
                                ("FL-WAKE-01", "Worker"), ("W03", "W01")]:
        try:
            check_wake(wake.replace(change, replacement, 1))
        except ValueError:
            continue
        raise ValueError(f"Undetected wake glossary mutation: {change}")
    worker, spec = (ROOT / WORKER).read_text(), (ROOT / SPEC).read_text()
    count = check(worker, spec)
    # Exercise the scanner independently of the document hash check.
    for original, mutation in [
        ("another publication ID", "another traceMarker"),
        ("A quarantined step", "A ＱＵＡＲＡＮＴＩＮＥＤ step"),
        ("| G02 | publication ID |", "| G02 | producer ID |"),
        ("### D1 ·", "### D1 removed ·"),
    ]:
        try:
            check(worker.replace(original, mutation, 1), spec)
        except ValueError:
            continue
        raise ValueError(f"Undetected glossary mutation: {mutation}")
    print(f"Checked {count} delivery terms in D1, D2 and guarded writes.")


def check_commands(text):
    if unicodedata.normalize("NFKC", text) != text:
        raise ValueError("commands.md: noncanonical text")
    rows = re.findall(r"^\| (CJ\d+) \| (.*?) \| (.*?) \| (.*?) \|$", text, re.M)
    ids = [key for key, _, meaning, use in rows if meaning and use]
    if ids != [f"CJ{i:02}" for i in range(1, 19)] or len({row[1].casefold() for row in rows}) != 18:
        raise ValueError("commands.md: incomplete or duplicate definition")
    if re.findall(r"^## (FJ-\d+)", text, re.M) != [f"FJ-0{i}" for i in range(1, 7)]:
        raise ValueError("commands.md: missing requirement")
    body = " ".join(text[text.index("## FJ-01"):].split())
    for key, term, _, _ in rows:
        if not re.search(r"\b" + re.escape(term) + r"s?\b", body, re.I):
            raise ValueError(f"commands.md: unused definition {key}")
    for term in ("Whistle-Continue", "Whistle-Progress", "Idempotency-Key",
                 "Flint-Operation-Receipt", "Flint-Operation-Status", "operation ID"):
        occurrences = re.findall(r"\b" + term + r"\b", text, re.I)
        if not occurrences or any(value != term for value in occurrences):
            raise ValueError(f"commands.md: review spelling of {term}")
    return len(rows)


if __name__ == "__main__":
    commands = (ROOT / "commands.md").read_text()
    print(f"Checked {check_commands(commands)} command terms.")
    for original, mutation in [("CJ03", "CJ02"), ("FJ-06 ·", "FJ-07 ·"),
                               ("Whistle-Continue", "Whistle-continue"), ("operation ID", "operation id")]:
        try:
            check_commands(commands.replace(original, mutation, 1))
        except ValueError:
            continue
        raise ValueError(f"Undetected command mutation: {mutation}")
