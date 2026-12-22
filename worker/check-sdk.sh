#!/usr/bin/env bash
# Exercise the actual Remote SDK and its decoder, with no vendored wire copy.
set -euo pipefail
cd "$(dirname "$0")"
export GOWORK=off
for spec in whistle/sdks/go@v0.11.0 whistle/pb@v0.7.0 flashlight/sdks/go@v0.17.0 flashlight/pb@v0.12.0; do
    module="github.com/anaregdesign/${spec%@*}"
    test "$(go list -mod=readonly -m -f '{{if .Replace}}replaced{{else}}{{.Version}}{{end}}' "$module")" = "${spec#*@}"
done
deps=$(go list -mod=readonly -m all)
if grep -Eq '^github.com/anaregdesign/((flashlight|whistle)/(server|sdks/go/direct)|hitch|tarp)([ /]|$)' <<< "$deps"; then
    echo "Worker must use Remote SDKs only" >&2
    exit 1
fi
out=$(mktemp)
trap 'rm "$out"' EXIT
go test -mod=readonly -count=1 -v -run '^Test(NamespacePrecedesDelivery|DecodePush|PushAuthenticationBeforeRead|PushOutcomeAndDeadline|PushContinue|PushRejectsForgedCommands)$' ./internal/whistle | tee "$out"
for name in TestNamespacePrecedesDelivery TestDecodePush TestPushAuthenticationBeforeRead TestPushOutcomeAndDeadline TestPushContinue TestPushRejectsForgedCommands; do
    grep -q "^--- PASS: $name " "$out"
done
