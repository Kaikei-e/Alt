#!/usr/bin/env bash
# Runs a command with RAG_TEST_DATABASE_URL set to a new, migrated rag-db, and removes it after.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
name="rag-db-test-$$"
# For a host whose AppArmor stops PostgreSQL: RAG_TEST_DOCKER_ARGS="--security-opt apparmor=<profile>".
read -r -a docker_args <<<"${RAG_TEST_DOCKER_ARGS:-}"
[[ $# -gt 0 ]] || { echo "usage: $0 <command> [argument...]" >&2; exit 2; }

docker build --quiet --tag rag-db-test "$repo/rag-db"
docker build --quiet --tag rag-db-migrator-test --file "$repo/rag-migration-atlas/docker/Dockerfile" "$repo/rag-migration-atlas"

trap 'docker rm --force --volumes "$name" >/dev/null' EXIT
trap 'exit 143' TERM
docker run --detach --name "$name" --memory 1g --cpus 2 --publish 127.0.0.1::5432 \
  --env POSTGRES_USER=rag_user --env POSTGRES_PASSWORD=ragtest --env POSTGRES_DB=rag_db \
  "${docker_args[@]}" rag-db-test

# The server listens on TCP only after the init scripts are done.
ready=false
for _ in {1..60}; do
  if docker exec "$name" pg_isready --quiet --host 127.0.0.1 --username rag_user --dbname rag_db; then
    ready=true
    break
  fi
  sleep 1
done
if [[ $ready == false ]]; then
  docker logs "$name" >&2
  echo "FAIL: rag-db did not accept connections within 60 s" >&2
  exit 1
fi

docker run --rm --network "container:$name" \
  --env DATABASE_URL="postgres://rag_user:ragtest@127.0.0.1:5432/rag_db?sslmode=disable&search_path=public" \
  --env ATLAS_REVISIONS_SCHEMA=public \
  rag-db-migrator-test apply

port="$(docker port "$name" 5432/tcp | head -n 1)"
RAG_TEST_DATABASE_URL="postgres://rag_user:ragtest@$port/rag_db?sslmode=disable" "$@"
