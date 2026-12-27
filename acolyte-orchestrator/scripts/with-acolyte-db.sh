#!/usr/bin/env bash
# Runs a command with ACOLYTE_TEST_DB_DSN set to a new, migrated acolyte-db, and removes it after.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
name="acolyte-db-test-$$"
# For a host whose AppArmor stops PostgreSQL: ACOLYTE_TEST_DOCKER_ARGS="--security-opt apparmor=<profile>".
read -r -a docker_args <<<"${ACOLYTE_TEST_DOCKER_ARGS:-}"
[[ $# -gt 0 ]] || { echo "usage: $0 <command> [argument...]" >&2; exit 2; }

image="$(sed -n 's/^ *image: \(postgres:.*\)$/\1/p' "$repo/compose/acolyte.yaml")"
docker build --quiet --tag acolyte-db-migrator-test --file "$repo/acolyte-migration-atlas/docker/Dockerfile" "$repo/acolyte-migration-atlas"

trap 'docker rm --force --volumes "$name" >/dev/null' EXIT
trap 'exit 143' TERM
docker run --detach --name "$name" --memory 1g --cpus 2 --publish 127.0.0.1::5432 \
  --env POSTGRES_USER=acolyte_user --env POSTGRES_PASSWORD=acolytetest --env POSTGRES_DB=acolyte \
  "${docker_args[@]}" "$image"

# The server listens on TCP only after the init scripts are done.
ready=false
for _ in {1..60}; do
  if docker exec "$name" pg_isready --quiet --host 127.0.0.1 --username acolyte_user --dbname acolyte; then
    ready=true
    break
  fi
  sleep 1
done
if [[ $ready == false ]]; then
  docker logs "$name" >&2
  echo "FAIL: acolyte-db did not accept connections within 60 s" >&2
  exit 1
fi

docker run --rm --network "container:$name" \
  --env DATABASE_URL="postgres://acolyte_user:acolytetest@127.0.0.1:5432/acolyte?sslmode=disable&search_path=public" \
  acolyte-db-migrator-test apply

port="$(docker port "$name" 5432/tcp | head -n 1)"
ACOLYTE_TEST_DB_DSN="postgresql://acolyte_user:acolytetest@$port/acolyte" "$@"
