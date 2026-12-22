#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
(cd formal && lake env lean -DwarningAsError=true --run CommandOracle.lean) > "$tmp/commands"
export FLINT_COMMAND_ORACLE="$tmp/commands"
go -C core test -count=1 -race -v -run '^Test(Command|Disposal|Effect)' ./identity ./flashlightstore ./commandwire | tee "$tmp/tests"
for name in TestCommandOracle TestDisposalOracle TestCommandEnvelope TestCommandAdmission TestCommandSuspendWithoutSubscribers TestCommandSuspendedBeforeReply; do
  grep -q "^--- PASS: $name " "$tmp/tests"
done
wc -l "$tmp/commands"
