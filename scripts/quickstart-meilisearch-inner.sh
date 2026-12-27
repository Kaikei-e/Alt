#!/bin/sh
# Runs inside the meilisearch container and registers the search-only API key
# whose value `altctl init` wrote to secrets/meili_search_key.txt.
#
# $1 is MEILI_HYBRID_EMBEDDER. When it is empty, an embedder left on the
# articles index is removed: nothing serves it, and Meilisearch waits about nine
# minutes for it before failing each batch of articles.
set -eu

# Meilisearch derives a key's value from the master key and this uid; keep it
# equal to meiliSearchKeyUID in altctl/internal/setup/secrets.go.
SEARCH_KEY_UID="b7f1c3a2-5d64-4e0b-9a57-2c8e6d1f0a43"
MEILI_URL="${MEILI_URL:-http://127.0.0.1:7700}"
MASTER_KEY="$(cat "${MEILI_MASTER_KEY_FILE:-/run/secrets/meili_master_key}")"

# Prints the response body followed by the HTTP status on its own line. The key
# goes through stdin so it never appears in the process list.
call() {
  method="$1"
  path="$2"
  shift 2
  printf 'Authorization: Bearer %s\n' "$MASTER_KEY" |
    curl -sS --max-time 30 -X "$method" -H @- -w '\n%{http_code}' "$@" "${MEILI_URL}${path}"
}

response="$(call POST /keys -H 'Content-Type: application/json' --data "{\"uid\":\"${SEARCH_KEY_UID}\",\"name\":\"alt-search\",\"actions\":[\"search\"],\"indexes\":[\"*\"],\"expiresAt\":null}")"
case "$response" in
  *'
201') echo "Meilisearch search key registered" ;;
  *'"api_key_already_exists"'*) echo "Meilisearch search key already registered" ;;
  *)
    printf 'Error: Meilisearch refused to register the search key: %s\n' "$response" >&2
    exit 1
    ;;
esac

[ -z "${1:-}" ] || exit 0

EMBEDDERS_PATH="/indexes/articles/settings/embedders"
response="$(call GET "$EMBEDDERS_PATH")"
case "$response" in
  '{}
200' | *'"index_not_found"'*) exit 0 ;;
  *'
200') ;;
  *)
    printf 'Error: cannot read the articles embedder settings: %s\n' "$response" >&2
    exit 1
    ;;
esac

echo "Removing the hybrid-search embedder no service answers for (up to 15 minutes while Meilisearch gives up on queued articles)"
# search-indexer indexes every article again when it starts, so queued additions can go.
call POST '/tasks/cancel?indexUids=articles&statuses=enqueued,processing' >/dev/null
response="$(call DELETE "$EMBEDDERS_PATH")"
task="$(printf '%s' "$response" | sed -n 's/.*"taskUid":\([0-9][0-9]*\).*/\1/p')"
polls=0
while [ -n "$task" ] && [ "$polls" -lt 180 ]; do
  response="$(call GET "/tasks/${task}")"
  case "$response" in
    *'"status":"succeeded"'*) exit 0 ;;
    *'"status":"failed"'* | *'"status":"canceled"'*) break ;;
  esac
  polls=$((polls + 1))
  sleep "${MEILI_POLL_SECS:-5}"
done
printf 'Error: Meilisearch did not remove the embedder: %s\n' "$response" >&2
exit 1
