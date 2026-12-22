"""Audit all six glossary terms and the reviewed words in the Carabiner contract."""
from pathlib import Path
import re
import sys
import unicodedata

DOC = Path(__file__).resolve().parents[1] / "docs/carabiner.md"
# Product, protocol and role names retain their exact spelling.
NAMES = set("CA Carabiner Document Flashlight Flint HTTPS Hitch Lean Namespace Namespaces Push SAN SDKs Server TLS URI URL Whistle Worker".split())
# Ordinary English and inflections in this contract. Links and IDs are
# classified separately. New vocabulary requires a review with the prose.
PROSE = set("""
Exact Issuer derived selected explicit registered authorize before execution All Authorize Check Compare Contract Dedicated Each Every Existing Give Glossary ID Keep
Meaning One Register Reject Reopen Require Restarting Scope Term The Use Verify a access
account after an and another any application at authenticated authenticates authorized
bearer binds both by callers certificate changes client clients committed configuration
configured contract credential credentials data  dedicated distinct durable
each exclusive existing file four for generation governs grants have host incoming independent
ingress issuer its job jobs later lists look malformed missing model must names name
on one only optional or origin origins other outgoing own pending per port preserve private product
publish receipts reference rejected replaces replica requests requires restart role roles route same scheme
separate setting settings share shared storage successful that the through to topics two unless
up uses valid verified verify with work
""".split())


def audit(source, inventory=False):
    sections = re.split(r"^\*\*FLINT-CAR-(\d+)\*\* ", source, flags=re.M)
    if sections[1::2] != ["01", "02", "03"]:
        raise ValueError("Missing or duplicate Carabiner requirement")
    clauses = dict(zip(sections[1::2], sections[2::2]))
    terms = {}
    for ident, term, meaning, refs in re.findall(r"^\| (C\d+) \| (.+?) \| (.+?) \| (.+?) \|$", source, re.M):
        if ident in terms.values() or term.casefold() in {k.casefold() for k in terms} or not meaning.strip():
            raise ValueError(f"Duplicate or incomplete entry {ident}")
        for ref in refs.split(", "):
            if not re.search(r"\b" + re.escape(term) + r"\b", clauses.get(ref, "")):
                raise ValueError(f"{term} missing in FLINT-CAR-{ref}")
        terms[term] = ident
    if set(terms.values()) != {f"C{i:02d}" for i in range(1, 7)}:
        raise ValueError("Missing Carabiner glossary entry")
    phrase = r"\b(?:" + "|".join(map(re.escape, terms)) + r")\b"
    for number, line in enumerate(source.splitlines(), 1):
        def record(match, category):
            if inventory:
                print(f"{DOC}:{number}:{match.start()+1}\t{category}\t{match[0]}")
            return " " * len(match[0])

        if line != unicodedata.normalize("NFKC", line):
            raise ValueError(f"{DOC}:{number} noncanonical spelling")
        line = re.sub(r"\]\([^)]+\)|\b(?:FLINT-CAR(?:-\d+)?|C\d+|123c765|\d+)\b",
                      lambda m: record(m, "reference or quantity"), line)
        line = re.sub(phrase, lambda m: record(m, terms[m[0]]), line)
        for word in re.finditer(r"\w+(?:[./-]\w+)*", line):
            if word[0] in NAMES:
                record(word, "name")
            elif word[0] in PROSE:
                record(word, "prose")
            else:
                raise ValueError(f"{DOC}:{number}:{word.start()+1} unclassified {word[0]!r}")


source = DOC.read_text()
audit(source, "--inventory" in sys.argv)
for invalid in [source + "\nUnclassifiedTerm", source.replace("| C02 |", "| C01 |"),
                source.replace("publisher identity", "Publisher Identity", 1),
                source.replace("FLINT-CAR-03", "FLINT-CAR-02")]:
    try:
        audit(invalid)
    except ValueError:
        continue
    raise SystemExit("Accepted a broken Carabiner specification")
print("Checked six Carabiner glossary terms, three requirements and four negative cases")
