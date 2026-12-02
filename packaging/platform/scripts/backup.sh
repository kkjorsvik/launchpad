#!/usr/bin/env bash
# Logical PostgreSQL backup of the Launchpad database to a custom-format dump.
#
#   ./scripts/backup.sh [output-file]
#
# Uses the running "postgres" Compose service; nothing is written inside the
# container. The dump contains all Launchpad data (users, audit records,
# invitations), so treat it as sensitive.
#
# Safety properties:
#   - the file is written to a private temporary name (mode 0600) in the target
#     directory, verified, checksummed, and only then published atomically;
#   - an existing output file is never overwritten;
#   - on any failure the partial file is removed and the exit status is non-zero.
#
# A "<output>.sha256" file is written next to the dump; restore.sh checks it.
# LAUNCHPAD_COMPOSE overrides the compose command prefix, e.g.
#   LAUNCHPAD_COMPOSE="docker compose --env-file /etc/launchpad/production.env"
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
read -r -a compose <<<"${LAUNCHPAD_COMPOSE:-docker compose --env-file production.env}"

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

out="${1:-launchpad-$(date -u +%Y%m%dT%H%M%SZ).dump}"
dir="$(dirname -- "$out")"
name="$(basename -- "$out")"
[[ -d "$dir" && -w "$dir" ]] || { echo "backup directory $dir is not a writable directory" >&2; exit 1; }
[[ ! -e "$out" && ! -e "$out.sha256" ]] || { echo "refusing to overwrite $out" >&2; exit 1; }

"${compose[@]}" exec -T postgres pg_isready -U launchpad -d launchpad -q </dev/null ||
  { echo "the postgres service is not running or not ready" >&2; exit 1; }

tmp="$(mktemp "$dir/.$name.XXXXXX")"
trap 'rm -f "$tmp" "$tmp.sha256"' EXIT

if ! "${compose[@]}" exec -T postgres pg_dump -U launchpad -d launchpad --format=custom </dev/null >"$tmp"; then
  echo "pg_dump failed; no backup written" >&2
  exit 1
fi
[[ -s "$tmp" ]] || { echo "pg_dump produced an empty file; no backup written" >&2; exit 1; }

# A dump that cannot be listed, or that lacks the migration ledger, is not a backup.
listing="$("${compose[@]}" exec -T postgres pg_restore --list <"$tmp")" ||
  { echo "backup failed verification (pg_restore --list)" >&2; exit 1; }
grep -q 'TABLE DATA public schema_migrations' <<<"$listing" ||
  { echo "backup failed verification: no schema_migrations data in the dump" >&2; exit 1; }

(cd "$dir" && sha256 "$(basename -- "$tmp")") | sed "s|  .*|  $name|" >"$tmp.sha256"
chmod 600 "$tmp" "$tmp.sha256"
# ln fails if the destination exists, so a concurrent writer cannot be clobbered.
ln "$tmp" "$out" && ln "$tmp.sha256" "$out.sha256"
echo "backup written and verified: $out ($(wc -c <"$out") bytes, checksum in $out.sha256)"
