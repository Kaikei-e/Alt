#!/usr/bin/env bash
# Seeds bge-m3 for knowledge-embedder-local, whose internal network cannot reach the Ollama registry.
set -euo pipefail

PROJECT="alt"
while [ $# -gt 0 ]; do
  case "$1" in
    --project) PROJECT="${2:?--project needs a value}"; shift 2 ;;
    *) echo "Error: unknown argument: $1" >&2; exit 2 ;;
  esac
done

readonly COMPOSE_VOLUME="knowledge_embedder_local_models"
readonly VOLUME="${PROJECT}_${COMPOSE_VOLUME}"
readonly REGISTRY="https://registry.ollama.ai/v2/library/bge-m3"
# The registry's own manifest (model id 790764642607); it pins every file below by sha256.
readonly MANIFEST='{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json","config":{"mediaType":"application/vnd.docker.container.image.v1+json","digest":"sha256:0c4c9c2a325fb1cdafec606e6809cb745f1cb26a6d919994400d27372303e276","size":337},"layers":[{"mediaType":"application/vnd.ollama.image.model","digest":"sha256:daec91ffb5dd0c27411bd71f29932917c49cf529a641d0168496c3a501e3062c","size":1157671200},{"mediaType":"application/vnd.ollama.image.license","digest":"sha256:a406579cd136771c705c521db86ca7d60a6f3de7c9b5460e6193a2df27861bde","size":1068}]}'

if ! docker volume inspect "$VOLUME" >/dev/null 2>&1; then
  # Compose labels let `docker compose up` adopt the volume without an "external" warning.
  docker volume create \
    --label "com.docker.compose.project=${PROJECT}" \
    --label "com.docker.compose.volume=${COMPOSE_VOLUME}" \
    "$VOLUME" >/dev/null
fi

files=()
while read -r sha256; do
  files+=("sha256-${sha256}" "${REGISTRY}/blobs/sha256:${sha256}" "$sha256")
done < <(grep -oE '[0-9a-f]{64}' <<<"$MANIFEST")

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC2016 # expands inside the container
BEFORE='manifest="${MODELS_DIR%/blobs}/manifests/registry.ollama.ai/library/bge-m3/latest"
if [ -f "$manifest" ]; then echo "bge-m3: already present"; exit 0; fi
mkdir -p "$MODELS_DIR" "${manifest%/*}"'
# Written last: Ollama lists the model as soon as this file exists.
# shellcheck disable=SC2016 # expands inside the container
AFTER='printf "%s" "$MANIFEST" > "$manifest"'

docker run --rm -v "${VOLUME}:/models" -e MODELS_DIR=/models/blobs -e MANIFEST="$MANIFEST" \
  alpine:3.21 sh -euc "${BEFORE}
$(<"${SCRIPT_DIR}/seed-llamacpp-models-inner.sh")
${AFTER}" sh "${files[@]}"
echo "volume ${VOLUME} is ready for knowledge-embedder-local"
