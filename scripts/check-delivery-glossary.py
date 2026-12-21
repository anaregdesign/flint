"""Check the admission, claim and operation receipt vocabulary in the reviewed contract."""

import re
import unicodedata
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1] / "docs"
WORKER = "worker.md"
SPEC = "external-specification.md"
WORD = re.compile(r"\w+(?:[./-]\w+)*")
# Reviewed prose and existing domain vocabulary outside the glossary's scope.
# New words in these passages need review even when updating the Git blob ID.
REVIEWED = set("""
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


if __name__ == "__main__":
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
