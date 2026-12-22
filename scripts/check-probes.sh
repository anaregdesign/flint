#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
(cd formal && lake env lean -DwarningAsError=true --run ProbeOracle.lean) > "$out/probes"
for role in server worker; do
  diff -u "$role/internal/health/testdata/probes.txt" "$out/probes"
  (cd "$role" && go test -count=1 -v -run '^TestPrivateProbes$' ./internal/health) >"$out/result"
  cat "$out/result"
  grep -q '^--- PASS: TestPrivateProbes ' "$out/result"
done
