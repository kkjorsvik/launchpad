#!/usr/bin/env bash
# DESTRUCTIVE: replace the Launchpad database with the contents of a dump made
# by backup.sh.
#
#   ./scripts/restore.sh <dump-file> [--yes]
#
# Stops the API, drops and recreates the "launchpad" database, restores the
# dump, then starts the API again (which re-checks migration checksums). Take a
# fresh backup first if the current data matters. Without --yes you must type
# RESTORE to continue.
set -euo pipefail
cd "$(dirname "$0")/.."
read -r -a compose <<<"${LAUNCHPAD_COMPOSE:-docker compose --env-file production.env}"

dump="${1:-}"
[[ -n "$dump" && -f "$dump" ]] || { echo "usage: $0 <dump-file> [--yes]" >&2; exit 2; }
if [[ "${2:-}" != "--yes" ]]; then
  read -r -p "This DELETES the current Launchpad database. Type RESTORE to continue: " answer
  [[ "$answer" == "RESTORE" ]] || { echo "aborted" >&2; exit 1; }
fi

"${compose[@]}" exec -T postgres pg_restore --list <"$dump" >/dev/null ||
  { echo "$dump is not a readable pg_dump custom-format file" >&2; exit 1; }

echo "stopping platform and edge"
"${compose[@]}" stop platform edge

psql=("${compose[@]}" exec -T postgres psql -U launchpad -d postgres -v ON_ERROR_STOP=1 -q)
"${psql[@]}" -c "DROP DATABASE IF EXISTS launchpad WITH (FORCE)"
"${psql[@]}" -c "CREATE DATABASE launchpad OWNER launchpad"
"${compose[@]}" exec -T postgres pg_restore -U launchpad -d launchpad --no-owner --exit-on-error <"$dump"

echo "starting platform"
"${compose[@]}" up -d --wait edge platform
echo "restore complete"
