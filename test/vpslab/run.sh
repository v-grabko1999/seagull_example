#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
export PYTHONDONTWRITEBYTECODE=1
if [[ ${1:-} == --help || ${1:-} == -h ]]; then exec python3 "$here/runner.py" --help; fi
export VPSLAB_CACHE=${VPSLAB_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/seagull-vpslab}
[[ -x "$VPSLAB_CACHE/tools/usr/bin/qemu-system-x86_64" ]] || "$here/prepare.sh"
for path in /dev/kvm /dev/vhost-net /dev/net/tun; do
  [[ -r "$path" && -w "$path" ]] || { echo "Cannot access $path" >&2; exit 1; }
done
for cmd in busybox ip tc cpio zstd mke2fs taskset unshare python3 openssl; do command -v "$cmd" >/dev/null; done
ulimit -c 0
ulimit -n 32768
build=$(mktemp -d)
trap 'rm -r -- "$build"' EXIT
export VPSLAB_BINARY="$build/lab"
(cd "$here" && GOWORK=off GOMAXPROCS=8 CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags='-s -w' -o "$VPSLAB_BINARY" .)
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy
for name in ${!PG@}; do unset "$name"; done
unshare --user --map-root-user --net --pid --fork --kill-child --mount-proc -- python3 -u "$here/runner.py" "$@"
