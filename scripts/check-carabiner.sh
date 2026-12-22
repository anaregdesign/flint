#!/usr/bin/env bash
# Compare the same Lean inputs with all three configuration decisions.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
python3 scripts/check-carabiner.py
(
    cd formal
    lake env lean -DwarningAsError=true --run CarabinerOracle.lean > "$tmp/carabiner.tsv"
)
export FLINT_CARABINER_ORACLE="$tmp/carabiner.tsv"
check_role() {
    local role=$1 name
    shift
    go -C "$role" test -race -count=1 -v -run '^Test(CarabinerOracle|PublisherIdentity|DocumentIdentity|WorkerAuth|RejectTransportSettings)$' ./internal/config | tee "$tmp/$role"
    for name in TestCarabinerOracle "$@"; do
        grep -q "^--- PASS: $name " "$tmp/$role"
    done
}
check_role server TestPublisherIdentity
check_role worker TestDocumentIdentity TestWorkerAuth TestRejectTransportSettings
wc -l "$tmp/carabiner.tsv"
