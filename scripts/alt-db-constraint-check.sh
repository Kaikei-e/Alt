#!/usr/bin/env bash
# Names the constraints a restore left out of alt-db. Only reads it. Exit 0: same, 1: different, 2: could not compare.
set -euo pipefail
export LC_ALL=C

cd "$(dirname "${BASH_SOURCE[0]}")/.."
running="${1:-alt-db}"
new="alt-db-constraint-check-$$"

result=2
finish() {
  docker rm -f "$new" >/dev/null 2>&1 || true
  docker network rm "$new" >/dev/null 2>&1 || true
  [ "$result" -ne 2 ] || echo "could not compare" >&2
  exit "$result"
}
trap finish EXIT

query() {
  docker exec -i -e PGOPTIONS="-c default_transaction_read_only=on" "$1" \
    sh -c 'psql -X -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
}

constraints() {
  query "$1" <<'SQL' | sort
SELECT conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid)
FROM pg_constraint
WHERE connamespace = 'public'::regnamespace AND conrelid <> 0
UNION ALL
SELECT pg_get_indexdef(i.indexrelid) || CASE WHEN i.indisvalid THEN '' ELSE ' INVALID' END
FROM pg_index i JOIN pg_class c ON c.oid = i.indrelid
WHERE c.relnamespace = 'public'::regnamespace AND i.indisunique
  AND NOT EXISTS (SELECT 1 FROM pg_constraint k WHERE k.conindid = i.indexrelid AND k.contype IN ('p', 'u', 'x'));
SQL
}

version="$(query "$running" <<<"SELECT max(version) FROM atlas_schema_revisions WHERE version ~ '^[0-9]+\$';")"
if [ -z "$version" ]; then
  echo "$running has no applied migration on record" >&2
  exit 2
fi
actual="$(constraints "$running")"

# The new database gets the image and the security profile of the running one.
image="$(docker inspect --format '{{.Config.Image}}' "$running")"
read -ra security <<<"$(docker inspect --format '{{range .HostConfig.SecurityOpt}}--security-opt={{.}} {{end}}' "$running")"
docker network create "$new" >/dev/null
docker run -d --rm --name "$new" --network "$new" --memory 1g "${security[@]}" \
  -e POSTGRES_USER=alt_db_user -e POSTGRES_DB=alt -e POSTGRES_PASSWORD=throwaway \
  -v "$PWD/e2e/fixtures/alt-backend/db-init/01-create-roles.sql:/docker-entrypoint-initdb.d/roles.sql:ro" \
  "$image" >/dev/null

# Over TCP, because the server that runs the init scripts listens on the socket only.
for _ in $(seq 120); do
  if docker exec "$new" pg_isready -q -h 127.0.0.1; then break; fi
  sleep 1
done

# alt-migrate is the image that compose builds for the migrate service.
if ! log="$(docker run --rm --network "$new" -v "$PWD/migrations-atlas/migrations:/migrations:ro" \
  --entrypoint atlas alt-migrate migrate apply --dir file:///migrations --revisions-schema public \
  --url "postgres://alt_db_user:throwaway@$new:5432/alt?sslmode=disable&search_path=public" \
  --to-version "$version" 2>&1)"; then
  tail -n 20 <<<"$log" >&2
  exit 2
fi
expected="$(constraints "$new")"

if [ "$expected" = "$actual" ]; then
  echo "$running has the $(wc -l <<<"$expected") constraints that migration $version asks for"
  result=0
else
  comm -23 <(echo "$expected") <(echo "$actual") | sed 's/^/missing: /'
  comm -13 <(echo "$expected") <(echo "$actual") | sed 's/^/unexpected: /'
  result=1
fi
