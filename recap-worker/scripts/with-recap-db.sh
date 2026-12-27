#!/usr/bin/env bash
# Runs a command with DATABASE_URL set to a new, migrated recap-db, which ends and removes itself after an hour.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
name="recap-db-test-$$"
# For a host whose AppArmor stops PostgreSQL: RECAP_TEST_DOCKER_ARGS="--security-opt apparmor=<profile>".
read -r -a docker_args <<<"${RECAP_TEST_DOCKER_ARGS:-}"
[[ $# -gt 0 ]] || { echo "usage: $0 <command> [argument...]" >&2; exit 2; }

docker build --quiet --tag recap-db-test --file "$repo/docker/postgres/Dockerfile.recap-db" "$repo/docker/postgres"
docker build --quiet --tag recap-db-migrator-test --file "$repo/recap-migration-atlas/docker/Dockerfile" "$repo/recap-migration-atlas"

# pg_cron, which a migration enables, works only in the database named here.
docker run --rm --detach --name "$name" --memory 1g --cpus 2 --publish 127.0.0.1::5432 \
  --env POSTGRES_USER=recap_user --env POSTGRES_PASSWORD=recaptest --env POSTGRES_DB=recap \
  "${docker_args[@]}" --entrypoint timeout recap-db-test --signal INT 1h \
  docker-entrypoint.sh postgres -c shared_preload_libraries=pg_cron -c cron.database_name=recap

# The server listens on TCP only after the init scripts are done.
ready=false
for _ in {1..60}; do
  if docker exec "$name" pg_isready --quiet --host 127.0.0.1 --username recap_user --dbname recap; then
    ready=true
    break
  fi
  sleep 1
done
if [[ $ready == false ]]; then
  docker logs "$name" >&2
  echo "FAIL: recap-db did not accept connections within 60 s" >&2
  exit 1
fi

docker run --rm --network "container:$name" --env ATLAS_REVISIONS_SCHEMA=public \
  --env DATABASE_URL="postgres://recap_user:recaptest@127.0.0.1:5432/recap?sslmode=disable&search_path=public" \
  recap-db-migrator-test apply

port="$(docker port "$name" 5432/tcp | head -n 1)"
# One test at a time: the queue and outbox tests empty the table they share.
RUST_TEST_THREADS=1 DATABASE_URL="postgres://recap_user:recaptest@$port/recap" "$@"
