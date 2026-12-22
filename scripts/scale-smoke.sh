#!/usr/bin/env bash
# Same private fixture and five-mail timing procedure, plus opt-in routing
# and loss checks. No operator credential is mounted on an application.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
case "${1:-all}" in
    all) cases=(1x2 2x2 2x9) ;;
    1x2|2x2|2x9) cases=("$1") ;;
    *) echo 'Expected all, 1x2, 2x2 or 2x9' >&2; exit 2 ;;
esac
for sample in "${cases[@]}"; do
    export FLINT_SCALE_REPLICAS="${sample%x*}" FLINT_SCALE_PARTITIONS="${sample#*x}"
    echo "Scale sample $sample"
    scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh
done
