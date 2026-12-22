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
  lake env lean -DwarningAsError=true --run PartitionOracle.lean > "$tmp/partitions.tsv"
  lake env lean -DwarningAsError=true --run ScaleOracle.lean > "$tmp/scale.tsv"
  lake env lean -DwarningAsError=true --run WakeOracle.lean > "$tmp/wake.tsv"
  lake env lean -DwarningAsError=true --run OutboxOracle.lean > "$tmp/outbox.tsv"
  lake env lean -DwarningAsError=true --run JobsOracle.lean > "$tmp/jobs.tsv"
  lake env lean -DwarningAsError=true --run ConformanceOracle.lean "$tmp"
)
python3 -B scripts/partition_progress.py < "$tmp/partitions.tsv"
python3 -B scripts/scale_evidence.py < "$tmp/scale.tsv"
diff -u core/wake/testdata/wake.tsv "$tmp/wake.tsv"
for name in outbox jobs claims receipts; do
  diff -u "core/identity/testdata/$name.tsv" "$tmp/$name.tsv"
done
# Windows in ConformanceOracle describe the archived Worker publisher.
# Compare the live Server publisher's strict deadline and lookup below.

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

run_tests core ./wake TestWakeOracle TestWakeLifecycle
run_tests core ./identity TestOutboxWake TestSignupWakeIndependentOfDispatcher TestNoWakeOnInterruptedApply TestWakeAfterOldCheckpoint \
  TestOutboxOracle TestJobsOracle TestClaimsOracle TestReceiptsOracle \
  TestCompetingPushAfterLostClaim TestReconcileAdmissionWindow TestRollbackAfterLookup \
  TestReconcileLateConflictAfterSplit TestEarlyPushOutranksLateConflict
run_tests worker ./internal/whistle TestPushAuthenticationBeforeRead TestPushOutcomeAndDeadline TestPushContinue TestNamespacePrecedesDelivery TestPushRejectsForgedCommands TestPushAcrossColdStarts
run_tests worker ./cmd/flint-worker TestWorkerRoutes
run_tests server ./internal/whistle TestPublishLookup TestResendCutoff
run_tests server ./internal/httpserver TestOnlyPublisherWrites TestOperationReceipt TestOperatorSuspendCommand TestAccessHTTPBoundary
run_tests server ./internal/config TestManagedIngress
wc -l "$tmp"/*.tsv
scripts/check-commands.sh
