#!/usr/bin/env bash
# Extract to a private user directory without changing the system package database.
set -euo pipefail
umask 077
export LC_ALL=C
cache=${VPSLAB_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/seagull-vpslab}
mkdir -p "$cache"
cd "$cache"
kernel=${VPSLAB_KERNEL:-$(apt-cache depends linux-image-virtual | awk '/Depends: linux-image-[0-9]/{sub(/linux-image-/,"",$2);if (!seen++) print $2}')}
[[ "$kernel" =~ ^[0-9.]+-[0-9]+-generic$ ]] || { echo "Set VPSLAB_KERNEL to an Ubuntu generic kernel version" >&2; exit 1; }
pg=${VPSLAB_PG:-18}
[[ "$pg" =~ ^[0-9]+$ ]]
tmp=$(mktemp -d "$cache/.prepare-XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
apt-get download qemu-system-x86 qemu-system-common qemu-system-data seabios libfdt1 \
  "linux-image-unsigned-$kernel" "linux-modules-$kernel" "postgresql-$pg" "postgresql-client-$pg"
mkdir tools
for pkg in *.deb; do dpkg-deb -x "$pkg" tools; done
sha256sum ./*.deb >tools/packages.sha256
LD_LIBRARY_PATH="$tmp/tools/usr/lib/x86_64-linux-gnu" tools/usr/bin/qemu-system-x86_64 --version
tools/usr/lib/postgresql/"$pg"/bin/postgres --version
target="$cache/$(basename "$tmp" | sed 's/.prepare-/tools-/')"
mv tools "$target"
ln -s "$target" "$tmp/link"
mv -Tf "$tmp/link" "$cache/tools"
printf 'Prepared %s\n' "$cache/tools"
