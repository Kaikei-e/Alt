#!/usr/bin/env bash
# Seed the llama-server model volume before news-creator-backend starts (ADR-001067).
#
# news-creator-backend sits only on the internal generation-raw-network, so its
# entrypoint cannot download the GGUFs itself; it only verifies them. This script
# fills the volume from a throwaway container that can reach the network, or copies
# from a volume that already holds verified files, and checks the same sha256 pins
# as news-creator/entrypoint-llamacpp.sh. Files that already match are left alone.
#
# Usage:
#   scripts/seed-llamacpp-models.sh [--project alt] [--from-volume <volume>]
set -euo pipefail

PROJECT="alt"
FROM_VOLUME=""
while [ $# -gt 0 ]; do
  case "$1" in
    --project) PROJECT="${2:?--project needs a value}"; shift 2 ;;
    --from-volume) FROM_VOLUME="${2:?--from-volume needs a value}"; shift 2 ;;
    -h|--help) sed -n '2,12p' "$0"; exit 0 ;;
    *) echo "Error: unknown argument: $1" >&2; exit 2 ;;
  esac
done

readonly COMPOSE_VOLUME="news_creator_llamacpp_models"
readonly VOLUME="${PROJECT}_${COMPOSE_VOLUME}"
readonly IMAGE="alpine:3.21"

# Keep in step with news-creator/entrypoint-llamacpp.sh (scripts/tests/test-compose-prod-env-wiring.py checks it).
readonly GGUF_URL="https://huggingface.co/google/gemma-4-E4B-it-qat-q4_0-gguf/resolve/4b4a2c1d584be7264f87aac328a1bc739ce81b6c/gemma-4-E4B_q4_0-it.gguf"
readonly MTP_GGUF_URL="https://huggingface.co/ggml-org/gemma-4-E4B-it-GGUF/resolve/27cd6836f8e2a6e5e6b57ea0e77fa72490706985/mtp-gemma-4-E4B-it-Q4_0.gguf"
readonly GGUF_SHA256_EXPECTED="676c35070db6dbe52f93e9c864ee0fba4eddea94b9c875d9cb10daff453fbaee"
readonly MTP_SHA256_EXPECTED="d19a11e4fd5019967d9296f77f4d3e139c8903909f70c3a9cf009c9af4b9b88d"

if ! docker volume inspect "$VOLUME" >/dev/null 2>&1; then
  # Compose labels let `docker compose up` adopt the volume without an "external" warning.
  docker volume create \
    --label "com.docker.compose.project=${PROJECT}" \
    --label "com.docker.compose.volume=${COMPOSE_VOLUME}" \
    "$VOLUME" >/dev/null
  echo "created volume ${VOLUME}"
fi

source_mount=()
if [ -n "$FROM_VOLUME" ]; then
  docker volume inspect "$FROM_VOLUME" >/dev/null
  source_mount=(-v "${FROM_VOLUME}:/source:ro")
fi

# shellcheck disable=SC2016 # expanded inside the container
docker run --rm "${source_mount[@]}" -v "${VOLUME}:/models" \
  -e GGUF_URL="$GGUF_URL" -e MTP_GGUF_URL="$MTP_GGUF_URL" \
  -e GGUF_SHA256_EXPECTED="$GGUF_SHA256_EXPECTED" -e MTP_SHA256_EXPECTED="$MTP_SHA256_EXPECTED" \
  "$IMAGE" sh -euc '
seed() {
  name="$1" url="$2" expected="$3"
  dest="/models/${name}"
  if [ -f "$dest" ] && [ "$(sha256sum "$dest" | cut -d" " -f1)" = "$expected" ]; then
    echo "${name}: already present with matching sha256"
    return 0
  fi
  part="${dest}.part"
  rm -f "$part"
  if [ -f "/source/${name}" ]; then
    echo "${name}: copying from the source volume"
    cp "/source/${name}" "$part"
  else
    echo "${name}: downloading"
    wget -q -O "$part" "$url"
  fi
  actual="$(sha256sum "$part" | cut -d" " -f1)"
  if [ "$actual" != "$expected" ]; then
    echo "Error: ${name} sha256 mismatch (expected ${expected}, got ${actual})" >&2
    rm -f "$part"
    return 1
  fi
  mv -f "$part" "$dest"
  echo "${name}: sha256 verified"
}
seed gemma-4-E4B_q4_0-it.gguf "$GGUF_URL" "$GGUF_SHA256_EXPECTED"
seed mtp-gemma-4-E4B-it-Q4_0.gguf "$MTP_GGUF_URL" "$MTP_SHA256_EXPECTED"
'
echo "volume ${VOLUME} is ready for news-creator-backend"
