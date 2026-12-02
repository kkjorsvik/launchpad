#!/usr/bin/env bash
# Logical PostgreSQL backup of the Launchpad database to a custom-format dump.
#
#   ./scripts/backup.sh [output-file]
#
# Run from anywhere. Uses the running "postgres" Compose service; nothing is
# written inside the container. The dump contains all Launchpad data (users,
# audit records, invitations), so treat it as sensitive: it is created with
# mode 0600 and refuses to overwrite an existing file.
#
# LAUNCHPAD_COMPOSE overrides the compose command prefix, e.g.
#   LAUNCHPAD_COMPOSE="docker compose --env-file /etc/launchpad/production.env"
set -euo pipefail
cd "$(dirname "$0")/.."
read -r -a compose <<<"${LAUNCHPAD_COMPOSE:-docker compose --env-file production.env}"

out="${1:-launchpad-$(date -u +%Y%m%dT%H%M%SZ).dump}"
[[ ! -e "$out" ]] || { echo "refusing to overwrite $out" >&2; exit 1; }

umask 077
if ! "${compose[@]}" exec -T postgres pg_dump -U launchpad -d launchpad --format=custom >"$out"; then
  rm -f "$out"
  echo "pg_dump failed; no backup written" >&2
  exit 1
fi
# A dump that cannot be listed is not a backup.
if ! "${compose[@]}" exec -T postgres pg_restore --list <"$out" >/dev/null; then
  echo "backup $out failed verification; keep it out of rotation" >&2
  exit 1
fi
echo "backup written and verified: $out ($(wc -c <"$out") bytes)"
