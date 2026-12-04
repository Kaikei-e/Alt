#!/usr/bin/env bash
# Seed the Hugging Face cache volume with the news-creator reranker model (ADR-001070).
#
# news-creator warms BAAI/bge-reranker-v2-m3 during lifespan startup. Seeding the
# named volume before `docker compose up` avoids a multi-GB Hugging Face download
# during cold start. Running the download inside the news-creator image guarantees
# the cache format matches the app's installed sentence-transformers/huggingface_hub
# versions. Re-running is idempotent: huggingface_hub reuses cached snapshots.
#
# Usage:
#   scripts/seed-reranker-model.sh --image <news-creator-image-ref> [--project alt]
set -euo pipefail

PROJECT="alt"
IMAGE=""
while [ $# -gt 0 ]; do
  case "$1" in
    --project) PROJECT="${2:?--project needs a value}"; shift 2 ;;
    --image) IMAGE="${2:?--image needs a value}"; shift 2 ;;
    -h|--help) sed -n '2,11p' "$0"; exit 0 ;;
    *) echo "Error: unknown argument: $1" >&2; exit 2 ;;
  esac
done

if [ -z "$IMAGE" ]; then
  echo "Error: --image is required (e.g. --image ghcr.io/kaikei-e/alt-news-creator:main)" >&2
  exit 2
fi

readonly COMPOSE_VOLUME="news_creator_hf_cache"
readonly VOLUME="${PROJECT}_${COMPOSE_VOLUME}"
readonly CACHE_MOUNT="/home/appuser/.cache/huggingface"
# Keep in step with RerankUsecase.DEFAULT_MODEL (scripts/tests/test-seed-reranker-model.py checks it).
readonly RERANKER_MODEL="BAAI/bge-reranker-v2-m3"

if ! docker volume inspect "$VOLUME" >/dev/null 2>&1; then
  # Compose labels let `docker compose up` adopt the volume without an "external" warning.
  docker volume create \
    --label "com.docker.compose.project=${PROJECT}" \
    --label "com.docker.compose.volume=${COMPOSE_VOLUME}" \
    "$VOLUME" >/dev/null
  echo "created volume ${VOLUME}"
fi

docker run --rm --user 1000:1000 \
  -v "${VOLUME}:${CACHE_MOUNT}" \
  "$IMAGE" \
  python -c "from sentence_transformers import CrossEncoder; CrossEncoder('${RERANKER_MODEL}', device='cpu')"

echo "volume ${VOLUME} is ready for news-creator"
