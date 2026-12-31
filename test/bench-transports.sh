#!/usr/bin/env bash
# Build with a synthetic identity in a disposable tree. The Linux comparison isolates loopback.
# The server initiates every upgrade. Both endpoints and the node are checked in Go.
set -euo pipefail
cd "$(dirname "$0")/.."
out=${1:?usage: test/bench-transports.sh OUTPUT_DIR [all|matrix|repeat|balanced|host|smoke]}
phase=${2:-all}
case "$phase" in all|matrix|repeat|balanced|host|smoke) ;; *) echo "invalid phase" >&2; exit 2;; esac
mkdir -p "$out"
out=$(realpath "$out")
work=$(mktemp -d /tmp/seagull-transport.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
node test/prepare-bench.mjs "$work"
isolated="$work/seagull_example"
export GOMAXPROCS="${GOMAXPROCS:-8}" SEAGULL_BENCH_MAX_CLIENTS=500 SEAGULL_BENCH_MAX_NODES=8
export SEAGULL_BENCH_NODE_BIN="$isolated/bin/seagull-node-chat"
export SEAGULL_BENCH_SIGNER_DIR="$isolated"
# Saturate the given number of slots and match both links for the matrix.
unset SEAGULL_BENCH_RATE SEAGULL_BENCH_NODE_TRANSPORT
failed=0
run() {
    local name=$1 filter=$2 duration=$3 count=$4 slots=$5
    local path="$out/$name.txt"
    if [[ -e $path ]]; then echo "Refusing to overwrite $path" >&2; exit 1; fi
    printf '%s %s\n' "$(date -u +%FT%TZ)" "$name"
    export SEAGULL_BENCH_INFLIGHT=$slots
    local -a wrapper=(unshare --user --map-root-user --net bash -ec 'ip link set lo up; exec "$@"' bench)
    if [[ $phase == host || $phase == smoke ]]; then wrapper=(); fi
    "${wrapper[@]}" \
        "$isolated/bin/client.test" -test.run='^$' -test.bench="$filter" -test.benchtime="$duration" \
        -test.count="$count" -test.benchmem -test.timeout=50m > "$path" 2>&1 || {
        tail -10 "$path" >&2
        failed=1
        return 0
    }
    grep -q '^Benchmark' "$path" && grep -qx PASS "$path" || failed=1
}
all='^BenchmarkChatSendProcesses$'
peak='/^clients=500$/^nodes=8$/^key=user$'
if [[ $phase == smoke ]]; then
    export SEAGULL_BENCH_MAX_CLIENTS=1 SEAGULL_BENCH_MAX_NODES=1
    for profile in ws webrtc quic; do
        export SEAGULL_BENCH_TRANSPORT=$profile
        run "smoke-$profile" "$all/^clients=1$/^nodes=1$/^key=room$" 1x 1 1
    done
    exit "$failed"
fi
if [[ $phase == balanced ]]; then
    # Each transport runs first, second and last the same number of times.
    # Each test point uses a separate process and a fresh network namespace.
    round=0
    for order in 'ws quic webrtc' 'webrtc quic ws' 'quic webrtc ws' \
                 'ws webrtc quic' 'webrtc ws quic' 'quic ws webrtc'; do
        round=$((round+1))
        for profile in $order; do
            export SEAGULL_BENCH_TRANSPORT=$profile SEAGULL_BENCH_NODE_TRANSPORT=$profile
            run "$round-$profile" "$all$peak" 500x 1 8
            if ((failed)); then exit 1; fi
        done
    done
    exit 0
fi
if [[ $phase == host ]]; then
    # Control outside the isolated comparison, with the ordinary network stack.
    for profile in ws webrtc quic; do
        export SEAGULL_BENCH_TRANSPORT=$profile
        run "host-$profile" "$all$peak" 500x 1 8
    done
    exit "$failed"
fi
if [[ $phase != repeat ]]; then
    for profile in ws webrtc quic; do
        export SEAGULL_BENCH_TRANSPORT=$profile
        run "processes-$profile" "$all" 500x 1 8
    done
    for profile in ws webrtc quic; do
        export SEAGULL_BENCH_TRANSPORT=$profile
        run "burst-$profile" "$all$peak" 500x 1 500
        run "parallel-$profile" '^BenchmarkChatSendParallel$'"$peak" 500x 1 8
        run "placement-$profile" '^BenchmarkChatPlacement$' 500x 6 8
    done
    export SEAGULL_BENCH_TRANSPORT=webrtc SEAGULL_BENCH_NODE_TRANSPORT=quic
    run "mixed-webrtc-quic" "$all$peak" 500x 1 8
    unset SEAGULL_BENCH_NODE_TRANSPORT
fi
if [[ $phase != matrix ]]; then
    # The matrix contains one such point per profile. Add five for benchstat.
    for profile in quic webrtc ws; do
        export SEAGULL_BENCH_TRANSPORT=$profile
        run "repeat-$profile" "$all$peak" 500x 5 8
    done
fi
exit "$failed"
