#!/usr/bin/env bash
# Replace the Launchpad database with the contents of a dump made by backup.sh,
# without destroying the current database until the replacement is proven.
#
#   ./scripts/restore.sh <dump-file> [--yes] [--skip-pre-backup]
#
# Procedure (the live database is untouched until step 5):
#   1. validate the dump (checksum if a .sha256 sits beside it, listing, ledger);
#   2. restore it into a NEW temporary database and sanity-check it;
#   3. take a verified backup of the current database (pre-restore-*.dump in
#      LAUNCHPAD_BACKUP_DIR, default: next to the dump);
#   4. ask for explicit confirmation (type RESTORE, or pass --yes);
#   5. stop the API and swap names: the current database is RENAMED, not dropped,
#      and the restored one becomes "launchpad";
#   6. start the API. If it does not become healthy, swap back automatically.
#
# On success the previous database remains as launchpad_pre_restore_<stamp> so
# you can recover it; drop it yourself once satisfied (the command is printed).
# --skip-pre-backup is for a current database too damaged to dump; the rename
# in step 5 still preserves it.
#
# LAUNCHPAD_COMPOSE overrides the compose command prefix. LAUNCHPAD_START_TIMEOUT
# is the seconds to wait for the API (default 120).
set -euo pipefail
umask 077
here="$(cd "$(dirname "$0")" && pwd)"
cd "$here/.."
read -r -a compose <<<"${LAUNCHPAD_COMPOSE:-docker compose --env-file production.env}"

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }
die() { echo "restore: $*" >&2; exit 1; }

dump="" yes=false skip_pre=false
for arg in "$@"; do
  case "$arg" in
    --yes) yes=true ;;
    --skip-pre-backup) skip_pre=true ;;
    -*) die "unknown option $arg" ;;
    *) [[ -z "$dump" ]] || die "only one dump file is accepted"; dump="$arg" ;;
  esac
done
[[ -n "$dump" && -f "$dump" ]] || { echo "usage: $0 <dump-file> [--yes] [--skip-pre-backup]" >&2; exit 2; }
timeout="${LAUNCHPAD_START_TIMEOUT:-120}"
# Keep the operator's stdin on fd 3 for the confirmation prompt, and give every
# other command /dev/null so "compose exec -T" cannot swallow the answer.
exec 3<&0 0</dev/null

pgexec() { "${compose[@]}" exec -T postgres "$@"; }
sql() { pgexec psql -U launchpad -d postgres -v ON_ERROR_STOP=1 -qAt -c "$1"; }
disconnect() { sql "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname IN ('$1','$2') AND pid <> pg_backend_pid()" >/dev/null; }

# --- 1. validate before anything is changed --------------------------------
if [[ -f "$dump.sha256" ]]; then
  expected="$(cut -d' ' -f1 "$dump.sha256")"
  actual="$(sha256 "$dump" | cut -d' ' -f1)"
  [[ "$expected" == "$actual" ]] || die "checksum mismatch for $dump; refusing to restore"
else
  echo "warning: no $dump.sha256; integrity beyond readability is unchecked" >&2
fi
listing="$(pgexec pg_restore --list <"$dump")" || die "$dump is not a readable pg_dump custom-format file"
grep -q 'TABLE DATA public schema_migrations' <<<"$listing" || die "$dump contains no Launchpad migration ledger"
pgexec pg_isready -U launchpad -d launchpad -q || die "the postgres service is not running or not ready"

stamp="$(date -u +%Y%m%d%H%M%S)"
staging="launchpad_restore_$stamp"
previous="launchpad_pre_restore_$stamp"
failed="launchpad_failed_restore_$stamp"
swapped=false
cleanup() {
  if [[ "$swapped" == false ]]; then
    sql "DROP DATABASE IF EXISTS $staging WITH (FORCE)" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

# --- 2. restore into a temporary database ----------------------------------
echo "restoring $dump into temporary database $staging"
sql "CREATE DATABASE $staging OWNER launchpad" >/dev/null
pgexec pg_restore -U launchpad -d "$staging" --no-owner --exit-on-error <"$dump" ||
  die "restoring into the temporary database failed; the live database was not touched"
rows="$(pgexec psql -U launchpad -d "$staging" -v ON_ERROR_STOP=1 -qAt -c 'SELECT count(*) FROM schema_migrations')" ||
  die "the restored copy has no readable migration ledger; the live database was not touched"
[[ "$rows" =~ ^[0-9]+$ && "$rows" -gt 0 ]] || die "the restored copy has an empty migration ledger; the live database was not touched"

# --- 3. verified pre-restore backup ----------------------------------------
pre_backup=""
if [[ "$skip_pre" == false ]]; then
  backup_dir="${LAUNCHPAD_BACKUP_DIR:-$(dirname -- "$dump")}"
  pre_backup="$backup_dir/pre-restore-$stamp.dump"
  LAUNCHPAD_COMPOSE="${compose[*]}" "$here/backup.sh" "$pre_backup" ||
    die "could not take a verified pre-restore backup; nothing was changed (use --skip-pre-backup only if the current database cannot be dumped)"
fi

# --- 4. explicit confirmation ----------------------------------------------
if [[ "$yes" != true ]]; then
  echo
  echo "About to REPLACE the live Launchpad database with $dump."
  echo "The API will be stopped. The current database will be renamed to $previous (kept)."
  [[ -z "$pre_backup" ]] || echo "Verified pre-restore backup: $pre_backup"
  printf 'Type RESTORE to continue: ' >&2
  read -r -u 3 answer || answer=""
  [[ "$answer" == "RESTORE" ]] || die "aborted; nothing was changed"
fi

# --- 5. swap -----------------------------------------------------------------
echo "stopping platform"
"${compose[@]}" stop platform >/dev/null
disconnect launchpad "$staging"
sql "ALTER DATABASE launchpad RENAME TO $previous; ALTER DATABASE $staging RENAME TO launchpad" >/dev/null
swapped=true

# --- 6. start; roll back on failure ------------------------------------------
echo "starting platform against the restored database"
if "${compose[@]}" up -d --wait --wait-timeout "$timeout" platform >/dev/null 2>&1; then
  echo "restore complete."
  echo "  previous database kept as: $previous"
  [[ -z "$pre_backup" ]] || echo "  verified pre-restore backup: $pre_backup"
  echo "  when satisfied, free the space with:"
  echo "    ${compose[*]} exec -T postgres psql -U launchpad -d postgres -c 'DROP DATABASE $previous'"
  exit 0
fi

echo "restore: the API did not become healthy with the restored database; rolling back" >&2
"${compose[@]}" stop platform >/dev/null 2>&1 || true
disconnect launchpad "$previous"
sql "ALTER DATABASE launchpad RENAME TO $failed; ALTER DATABASE $previous RENAME TO launchpad" >/dev/null ||
  die "ROLLBACK FAILED. The original data is in database $previous; the restored copy is in launchpad. Fix by hand (see README: Recovery)"
if "${compose[@]}" up -d --wait --wait-timeout "$timeout" platform >/dev/null 2>&1; then
  echo "restore: rolled back; the original database is live again. The rejected copy is kept as $failed." >&2
else
  echo "restore: rolled back, but the API is still unhealthy; inspect 'logs platform'. Original data is in database launchpad." >&2
fi
exit 1
