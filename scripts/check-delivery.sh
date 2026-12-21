#!/usr/bin/env bash
# Run after lake build. Regenerate every input and verdict before using
# the reviewed vectors in the actual Core and Worker packages.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 scripts/check-delivery-glossary.py
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
(
  cd formal
  lake env lean -DwarningAsError=true --run OutboxOracle.lean > "$tmp/outbox.tsv"
  lake env lean -DwarningAsError=true --run JobsOracle.lean > "$tmp/jobs.tsv"
  lake env lean -DwarningAsError=true --run ConformanceOracle.lean "$tmp"
)
for name in outbox jobs claims receipts; do
  diff -u "core/identity/testdata/$name.tsv" "$tmp/$name.tsv"
done
diff -u worker/internal/whistle/testdata/windows.tsv "$tmp/windows.tsv"

run_tests() {
  local module=$1 package=$2 name
  shift 2
  local pattern
  pattern=$(IFS='|'; echo "$*")
  if ! go -C "$module" test -race -count=1 -v -run "^($pattern)$" "$package" > "$tmp/tests" 2>&1; then
    cat "$tmp/tests"
    return 1
  fi
  for name in "$@"; do
    grep -F -- "--- PASS: $name (" "$tmp/tests"
  done
}

run_tests core ./identity TestOutboxOracle TestJobsOracle TestClaimsOracle TestReceiptsOracle \
  TestCompetingPushAfterLostClaim TestReconcileAdmissionWindow TestRollbackAfterLookup \
  TestReconcileLateConflictAfterSplit TestEarlyPushOutranksLateConflict
run_tests worker ./internal/whistle TestWindowsOracle TestPushAfterAdmissionConflict
wc -l "$tmp"/*.tsv
