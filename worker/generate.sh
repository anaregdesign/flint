#!/usr/bin/env bash
# Keep Whistle's server module and its storage dependencies out of the Worker.
set -euo pipefail
cd "$(dirname "$0")"
export GOWORK=off
release=github.com/anaregdesign/whistle@v0.3.0
(cd "$(go env GOROOT)" && go mod download "$release")
source_dir="$(go env GOMODCACHE)/$release/pb/proto"
printf '%s  %s\n' 78254556113ac01babc48b853869258d8bd03a8056ee64fceccd97203baf32b0 \
  "$source_dir/whistle/v1/whistle.proto" | shasum -a 256 -c -
buf generate "$source_dir"
