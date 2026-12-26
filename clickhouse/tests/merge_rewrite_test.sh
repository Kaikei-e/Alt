#!/usr/bin/env bash
# Asserts that small inserts do not rewrite the big part, and that a burst of big ones is still merged (needs Docker).
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
IMAGE="${CLICKHOUSE_IMAGE:-clickhouse/clickhouse-server:25.9}"
NAME="${CLICKHOUSE_TEST_NAME:-alt-clickhouse-merge-rewrite-$$}"
SMALL_INSERTS=80
SMALL_ROWS=5
MIN_FAN_IN=10
# growing: under the merge size cap, may be rewritten once per MIN_FAN_IN inserts; grown: over it, never.
declare -A BIG_ROWS=([growing]=10000 [grown]=60000)
declare -A DAY=([growing]="$(date -u -d '+1 day' +%F)" [grown]="$(date -u -d '+2 day' +%F)")
TABLES=(logs otel_logs otel_traces)
# Each of these inserts is over a sixteenth of the size cap, so sixteen of them never fit under it.
BURST_INSERTS=32
BURST_ROWS=4000
BURST_FORCE_AGE=20
DAY[burst]="$(date -u -d '+3 day' +%F)"

PW_DIR="$(mktemp -d)"
cleanup() {
  docker rm -fv "$NAME" >/dev/null 2>&1 || true
  rm -rf "$PW_DIR"
}
trap cleanup EXIT
head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n' >"$PW_DIR/pw"
chmod 0644 "$PW_DIR/pw"

docker run -d --name "$NAME" --memory 1500m --cpus 2 --ulimit nofile=262144:262144 \
  --entrypoint /entrypoint-wrapper.sh \
  -e CLICKHOUSE_DB=rask_logs -e CLICKHOUSE_USER=lab \
  -e CLICKHOUSE_PASSWORD_FILE=/run/secrets/clickhouse_password \
  -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 \
  -v "$PW_DIR/pw:/run/secrets/clickhouse_password:ro" \
  -v "$REPO_ROOT/clickhouse/entrypoint-wrapper.sh:/entrypoint-wrapper.sh:ro" \
  -v "$REPO_ROOT/clickhouse/migrations:/migrations:ro" \
  -v "$REPO_ROOT/clickhouse/config/system_tables.xml:/etc/clickhouse-server/config.d/system_tables.xml:ro" \
  "$IMAGE" >/dev/null

# A fresh data directory gets its `logs` table rebuilt after the migrations.
ready=0
for _ in $(seq 1 120); do
  if docker logs "$NAME" 2>&1 | grep "'logs' table rebuilt" >/dev/null; then
    ready=1
    break
  fi
  sleep 0.5
done
if [ "$ready" -ne 1 ]; then
  echo "FAIL  schema was not applied"
  docker logs "$NAME" 2>&1 | tail -20
  exit 1
fi

# Runs the statements on stdin.
ch() {
  docker exec -i "$NAME" clickhouse-client -u lab --password "$(cat "$PW_DIR/pw")" \
    -d rask_logs --multiquery
}

columns() {
  case "$1" in
  logs) echo "service_type, message, timestamp, service_name" ;;
  otel_logs) echo "Timestamp, ObservedTimestamp, Body, ResourceAttributes" ;;
  otel_traces) echo "Timestamp, SpanName, SpanAttributes, ServiceName" ;;
  esac
}

# $1 = table, $2 = growing | grown | burst
values() {
  local ts="toDateTime64('${DAY[$2]} 12:00:00', 3, 'UTC')"
  case "$1" in
  logs) echo "'svc', randomPrintableASCII(40), $ts, 'svc'" ;;
  otel_logs) echo "$ts, $ts, randomPrintableASCII(40), map('service.name', 'svc')" ;;
  otel_traces) echo "$ts, 'span', map('k', randomPrintableASCII(40)), 'svc'" ;;
  esac
}

statements() {
  local t state
  for t in "${TABLES[@]}"; do
    for state in growing grown; do
      echo "INSERT INTO $t ($(columns "$t")) SELECT $(values "$t" "$state") FROM numbers(${BIG_ROWS[$state]}) SETTINGS max_block_size = 100000;"
    done
  done
  for _ in $(seq 1 "$SMALL_INSERTS"); do
    for t in "${TABLES[@]}"; do
      for state in growing grown; do
        echo "INSERT INTO $t ($(columns "$t")) SELECT $(values "$t" "$state") FROM numbers($SMALL_ROWS);"
      done
    done
    echo "SELECT sleep(0.1) FORMAT Null;"
  done
}
statements | ch

# The selector relaxes its rules for parts older than 10 s; give it the chance.
sleep 15
echo "SYSTEM FLUSH LOGS;" | ch

fail=0
for t in "${TABLES[@]}"; do
  for state in growing grown; do
    big="${BIG_ROWS[$state]}"
    where="database = 'rask_logs' AND table = '$t' AND partition = '${DAY[$state]}'"
    merges="$(echo "SELECT count() FROM system.part_log WHERE event_type = 'MergeParts' AND $where" | ch)"
    rewritten="$(echo "SELECT sum(rows) FROM system.part_log WHERE event_type = 'MergeParts' AND $where" | ch)"
    stored="$(echo "SELECT sum(rows) FROM system.parts WHERE active AND $where" | ch)"
    if [ "$state" = grown ]; then limit="$big"; else limit=$((big * SMALL_INSERTS / MIN_FAN_IN)); fi
    detail="$t ($state, $big rows): $merges merges for $SMALL_INSERTS small inserts rewrote $rewritten rows, limit $limit"
    if [ "$stored" -ne $((big + SMALL_INSERTS * SMALL_ROWS)) ]; then
      echo "FAIL  $t ($state) holds $stored rows"
      fail=1
    elif [ "$merges" -eq 0 ]; then
      echo "FAIL  $detail (the small parts were never merged)"
      fail=1
    elif [ "$rewritten" -ge "$limit" ]; then
      echo "FAIL  $detail"
      fail=1
    else
      echo "PASS  $detail"
    fi
  done
done

for t in "${TABLES[@]}"; do
  for _ in $(seq 1 "$BURST_INSERTS"); do
    echo "INSERT INTO $t ($(columns "$t")) SELECT $(values "$t" burst) FROM numbers($BURST_ROWS);"
  done
done | ch
for t in "${TABLES[@]}"; do
  force_age="$(echo "SELECT extract(engine_full, 'min_age_to_force_merge_seconds = (\\d+)') FROM system.tables WHERE database = 'rask_logs' AND name = '$t'" | ch)"
  if [ "${force_age:-0}" -eq 0 ]; then
    echo "FAIL  $t (burst): the table never merges parts by age"
    fail=1
  else
    # The real age is too long to wait for; the mechanism is the same.
    echo "ALTER TABLE $t MODIFY SETTING min_age_to_force_merge_seconds = $BURST_FORCE_AGE;" | ch
  fi
done
sleep $((BURST_FORCE_AGE + 60))
for t in "${TABLES[@]}"; do
  parts="$(echo "SELECT count() FROM system.parts WHERE active AND database = 'rask_logs' AND table = '$t' AND partition = '${DAY[burst]}'" | ch)"
  detail="$t (burst): $BURST_INSERTS inserts of $BURST_ROWS rows left $parts parts"
  if [ "$parts" -ge $((BURST_INSERTS / 2)) ]; then
    echo "FAIL  $detail"
    fail=1
  else
    echo "PASS  $detail"
  fi
done

if [ "$fail" -ne 0 ]; then
  echo "MERGE REWRITE: VIOLATIONS FOUND"
  exit 1
fi
echo "MERGE REWRITE: OK"
