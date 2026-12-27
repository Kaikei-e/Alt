#!/bin/sh
# Runs inside the meilisearch container and registers the search-only API key
# whose value `altctl init` wrote to secrets/meili_search_key.txt.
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
