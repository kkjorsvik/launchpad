#!/usr/bin/env bash
set -euo pipefail

# Owns a disposable database lifecycle. It never reads .env, Compose state,
# LAUNCHPAD_DATABASE_URL, or attaches a persistent volume.
platform_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$platform_dir"

if ! command -v docker >/dev/null 2>&1; then
  echo "Docker-compatible container CLI is required (Docker or Podman)." >&2
  exit 1
fi

token="$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
container_name="launchpad-it-${token}"
database_name="launchpad_it_${token}"
database_user="launchpad_it_${token}"
database_password="${token}$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
container_id=""

cleanup() {
  if [[ -n "$container_id" ]]; then
    docker stop "$container_id" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

container_id="$(docker run --detach --rm \
  --name "$container_name" \
  --publish '127.0.0.1::5432' \
  --tmpfs '/var/lib/postgresql/data:rw,size=256m' \
  --env "POSTGRES_DB=$database_name" \
  --env "POSTGRES_USER=$database_user" \
  --env "POSTGRES_PASSWORD=$database_password" \
  postgres:17-alpine)"

published_port="$(docker port "$container_id" 5432/tcp | sed -n 's/^127\.0\.0\.1://p' | head -n 1)"
if [[ ! "$published_port" =~ ^[0-9]+$ ]]; then
  echo "Could not determine the isolated PostgreSQL port." >&2
  exit 1
fi

ready=0
for _ in $(seq 1 60); do
  if docker exec "$container_id" psql -X -v ON_ERROR_STOP=1 \
    -U "$database_user" -d "$database_name" -c 'SELECT 1' >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 1
done
if [[ "$ready" != 1 ]]; then
  docker logs "$container_id" >&2 || true
  echo "The isolated PostgreSQL 17 container did not become ready." >&2
  exit 1
fi

export LAUNCHPAD_TEST_DATABASE_URL="postgres://${database_user}:${database_password}@127.0.0.1:${published_port}/${database_name}?sslmode=disable"
go test -race -tags=integration ./storage/postgres
