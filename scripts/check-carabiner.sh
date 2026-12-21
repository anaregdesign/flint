#!/usr/bin/env bash
# Compare all flag combinations across the selected Namespace examples with the actual Worker and Core loaders.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
python3 scripts/check-carabiner.py
(
    cd formal
    lake env lean -DwarningAsError=true --run CarabinerOracle.lean > "$tmp/carabiner.tsv"
)
diff -u worker/internal/config/testdata/carabiner.tsv "$tmp/carabiner.tsv"
go -C worker test -race -count=1 -v -run '^Test(CarabinerOracle|PublisherIdentity|WorkerAuth|RejectTransportSettings)$' ./internal/config | tee "$tmp/observed"
for name in TestCarabinerOracle TestPublisherIdentity TestWorkerAuth TestRejectTransportSettings; do
    grep -q "^--- PASS: $name " "$tmp/observed"
done
wc -l "$tmp/carabiner.tsv"
