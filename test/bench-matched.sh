#!/usr/bin/env bash
# Run G1/G2/G3 with identical application and storage code. Pass the two
# original seagull-rpc module directories and a NEW output directory.
set -euo pipefail
if [[ $# != 3 ]]; then
  echo "usage: bash test/bench-matched.sh G1_RPC_DIR G2_RPC_DIR OUTPUT_DIR" >&2
  exit 2
fi
example=$(cd "$(dirname "$0")/.." && pwd -P)
declare -a sources
sources[1]=$(realpath "$1")
sources[2]=$(realpath "$2")
sources[3]=$(realpath "$example/../seagull-rpc")
mkdir -- "$3"
out=$(realpath "$3")
sandbox=$(mktemp -d)
trap 'rm -rf -- "$sandbox"' EXIT
export GOMAXPROCS=${GOMAXPROCS:-8}
unset GOWORK
rounds=${ROUNDS:-8}
duration=${BENCHTIME:-950ms}
[[ $rounds =~ ^[1-9][0-9]*$ ]]
for gen in 1 2 3; do
  root="$sandbox/g$gen"
  mkdir -p "$root/seagull_example/"{test,internal/modules}
  ln -s "${sources[$gen]}" "$root/seagull-rpc"
  ln -s "$example/../seagull-rpc-ts" "$root/seagull-rpc-ts"
  cd "$root/seagull_example"
  cp "$example"/{go.mod,go.sum} .
  for file in go.work go.work.sum; do
    if [[ -f "$example/$file" ]]; then cp "$example/$file" .; fi
  done
  cp -R "$example/test/benchmarks" test/
  cp -R "$example/internal/storages" internal/
  cp -R "$example"/internal/modules/{room,users,bookmarks} internal/modules/
  case $gen in
    1) printf 'package measurement\nfunc init() { modes=modes[:1] }\n' > test/benchmarks/mono_test.go ;;
    2) cp test/benchmarks/testdata/callbacks_test.go test/benchmarks/ ;;
  esac
  module=$(go list -f '{{.Dir}}' "$(cd ../seagull-rpc && go list -m -f '{{.Path}}')/cluster")
  [[ $(realpath "$module") == "${sources[$gen]}/cluster" ]]
  go test -c -o "$sandbox/g$gen.test" ./test/benchmarks
done
for ((round=0; round<rounds; round++)); do
  for offset in 0 1 2; do
    gen=$(((round + offset) % 3 + 1))
    cd "$sandbox/g$gen/seagull_example"
    echo "round=$((round+1)) generation=$gen" >&2
    "$sandbox/g$gen.test" -test.run '^$' -test.bench '^BenchmarkMatched$' \
      -test.benchmem -test.benchtime="$duration" -test.count=1 >> "$out/g$gen.txt"
  done
done
