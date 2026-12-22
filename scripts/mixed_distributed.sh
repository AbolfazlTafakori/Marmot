#!/bin/sh
# Run from backend on an isolated Linux test machine with a high file limit.
# Four independent pairs of nodes share this host and start at one UTC instant.
set -eu
dir=$(mktemp -d)
trap 'rm -f "$dir/node" "$dir"/run-*.log; rmdir "$dir"' EXIT
go test -c -o "$dir/node" ./internal/node
export MARMOT_MIXED=1 MARMOT_MIXED_WARM=1 MARMOT_MIXED_USERS=5000
export GOMAXPROCS=${GOMAXPROCS:-4}
unset MARMOT_MIXED_DIRECT
failed=0
if [ "$#" = 0 ]; then set -- tcp/1x1 http2/2x2; fi
for mode in "$@"; do
    case "$mode" in
        tcp/[12]x[12]|http2/[12]x[12]) ;;
        *) echo "Unsupported topology $mode" >&2; exit 2 ;;
    esac
    MARMOT_MIXED_START=$(($(date +%s) + 20))
    export MARMOT_MIXED_START
    pids=""
    for i in 1 2 3 4; do
        "$dir/node" -test.v -test.timeout=2m -test.run="^TestMixedTraffic$/$mode" >"$dir/run-$i.log" 2>&1 &
        pids="$pids $!"
    done
    for pid in $pids; do
        wait "$pid" || failed=1
    done
    for i in 1 2 3 4; do
        cat "$dir/run-$i.log"
        grep -q 'users=5000 errors=0' "$dir/run-$i.log" || failed=1
    done
done
exit "$failed"
