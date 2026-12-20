#!/usr/bin/env bash
# Build the reference decoder under Whistle's own go.mod, outside the Worker.
set -euo pipefail
cd "$(dirname "$0")"
export GOWORK=off
release=github.com/anaregdesign/whistle@v0.3.0
(cd "$(go env GOROOT)" && go mod download "$release")
WHISTLE_SDK_DIR="$(go env GOMODCACHE)/$release" \
  go test -mod=readonly -count=1 -run '^TestSDKParity$' ./internal/whistle
