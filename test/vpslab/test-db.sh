#!/usr/bin/env bash
# Use a dedicated test database over a Unix socket, independent of the system cluster.
set -euo pipefail
umask 077
cd "$(dirname "$0")"
cache=${VPSLAB_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/seagull-vpslab}
pg=("$cache"/tools/usr/lib/postgresql/*/bin)
export PATH="${pg[0]}:$PATH"
unset PGHOST PGDATABASE PGSERVICE PGSERVICEFILE PGOPTIONS PGPASSFILE PGPASSWORD PGUSER PGPORT
dir=$(mktemp -d /tmp/vpslab-pg.XXXXXXXX)
cleanup() {
  pg_ctl -D "$dir/db" -m fast -w stop >/dev/null 2>&1 || :
  rm -rf -- "$dir"
}
trap cleanup EXIT
initdb -U "$(id -un)" --no-locale -E UTF8 --auth-local=peer --auth-host=reject -D "$dir/db" >/dev/null
pg_ctl -D "$dir/db" -l "$dir/pg.log" -o "-h '' -k $dir -p 55432" -w start >/dev/null
psql -Xq -h "$dir" -p 55432 -d postgres -v ON_ERROR_STOP=1 -f internal/postgres/schema.sql
export VPSLAB_TEST_DSN="host=$dir port=55432 dbname=postgres sslmode=disable"
go test -count=1 -race ./internal/postgres "$@"
