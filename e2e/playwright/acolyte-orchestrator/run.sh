#!/usr/bin/env bash
# e2e/playwright/acolyte-orchestrator/run.sh
#
# Brings up the acolyte-orchestrator slice of the alt-staging stack (acolyte-db
# Postgres + Atlas migrator + the Starlette/Connect orchestrator, plus the
# Ollama/rerank stub, the Meilisearch/search-indexer pair the gatherer node
# reads evidence from, and acolyte-datahub-stub, which answers the hydrator's
# GetArticleContentByID over mTLS for the same seeded articles), runs the
# Playwright API suite inside the staging network so the
# `acolyte-orchestrator` DNS name resolves, and tears the stack down.
#
# ADR-000766 established the `e2e/<framework>/<svc>/run.sh` dispatch contract.
# Everything generic about the lifecycle lives in `_lib/suite.sh` — see that
# file for the ordering contract and for why the install and the run are two
# separate containers.
#
# Environment overrides beyond the shared ones (see _lib/suite.sh):
#   BASE_URL              orchestrator mTLS URL as seen from the test container
#   PLAINTEXT_URL         orchestrator plaintext :8090 URL (health-only)
#   SEARCH_INDEXER_URL    evidence retrieval backend for the gatherer node
#   MEILI_URL             Meilisearch, seeded by setup/global-setup.ts
#   MEILI_MASTER_KEY_FILE path to the master key (a path, never a value)
#   MEILI_SEED_DOCS       fixture corpus pushed into the `articles` index and
#                         served as article text by acolyte-datahub-stub
#   OLLAMA_STUB_URL       what NEWS_CREATOR_URL and RERANK_URL point at in the slice
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
# shellcheck source=../_lib/suite.sh
source "$ROOT/e2e/playwright/_lib/suite.sh"

suite_init acolyte-orchestrator
# Search uses mTLS for its business listener and outbound introspection client.
# Acolyte queries the business listener on :9443.
suite_pki auth-hub search-indexer acolyte-orchestrator alt-butterfly-facade denied-peer
mint_staging_leaf "$SUITE_PKI_DIR" search-indexer serverAuth,clientAuth
# acolyte-orchestrator serves :9443 (serverAuth) and dials search-indexer/alt-data-hub (clientAuth).
mint_staging_leaf "$SUITE_PKI_DIR" acolyte-orchestrator serverAuth,clientAuth
mint_staging_leaf "$SUITE_PKI_DIR" alt-data-hub serverAuth
chmod 0644 "$SUITE_PKI_DIR"/*.pem

# No `suite_image_tags` on purpose, and this is a behavioural choice rather than
# an omission: acolyte-orchestrator, acolyte-db-migrator, acolyte-datahub-stub
# and news-creator-ollama-stub are all *local build contexts* in
# compose.staging.yaml (no GHCR image to tag), and the only pulled dependency —
# search-indexer — resolves through `${SEARCH_INDEXER_IMAGE_TAG:-main}`. Forcing
# this suite's IMAGE_TAG onto it would pin search-indexer to a tag that the
# dispatch SHA may never have built, turning an unrelated green build into a
# `manifest unknown` on `compose pull`. The retired Hurl run.sh made the same
# call for the same reason.

suite_endpoint BASE_URL                    "https://acolyte-orchestrator:9443"
suite_endpoint PLAINTEXT_URL               "http://acolyte-orchestrator:8090"
suite_endpoint TLS_CLIENT_CERT_FILE        "$SUITE_PKI_DIR/alt-butterfly-facade.pem"
suite_endpoint TLS_CLIENT_KEY_FILE         "$SUITE_PKI_DIR/alt-butterfly-facade-key.pem"
suite_endpoint TLS_DENIED_CERT_FILE        "$SUITE_PKI_DIR/denied-peer.pem"
suite_endpoint TLS_DENIED_KEY_FILE         "$SUITE_PKI_DIR/denied-peer-key.pem"
suite_endpoint SEARCH_INDEXER_URL          "https://search-indexer:9443"
suite_endpoint SEARCH_TLS_CLIENT_CERT_FILE "$SUITE_PKI_DIR/acolyte-orchestrator.pem"
suite_endpoint SEARCH_TLS_CLIENT_KEY_FILE  "$SUITE_PKI_DIR/acolyte-orchestrator-key.pem"
suite_endpoint MEILI_URL            "http://meilisearch:7700"
suite_endpoint OLLAMA_STUB_URL      "http://news-creator-ollama-stub:11435"
# Anchored on the same fixture file compose's `secrets:` block mounts, so
# changing one rotates both. A path, not a value: it must never land in
# `docker inspect` output or a CI environment dump.
suite_endpoint MEILI_MASTER_KEY_FILE "$ROOT/e2e/fixtures/staging-secrets/meili_master_key.txt"
suite_endpoint BACKEND_TOKEN_SIGNING_KEY_FILE "$SUITE_TOKEN_KEY_DIR/backend_token_signing_key.txt"
# This slice's own corpus: Japanese articles whose ids are the ids
# acolyte-datahub-stub serves text for. The `AI infrastructure trends` documents
# of the test user are what the gatherer retrieves for the run-lifecycle
# scenarios; a run needs at least MIN_RELEVANT_EVIDENCE of them, and without any
# the run ends as insufficient_evidence instead of taking the path production does.
suite_endpoint MEILI_SEED_DOCS       "$ROOT/e2e/fixtures/acolyte-orchestrator/seed-docs.json"

# `--build` is required: acolyte-db-migrator, acolyte-orchestrator,
# acolyte-datahub-stub and news-creator-ollama-stub have no GHCR image at all. The migrator's
# restart=no + the orchestrator's `service_completed_successfully` gate is what
# guarantees `atlas migrate apply` finishes before uvicorn binds.
suite_up --build \
  acolyte-db \
  acolyte-db-migrator \
  acolyte-orchestrator \
  news-creator-ollama-stub \
  acolyte-datahub-stub \
  meilisearch \
  stub-backend \
  auth-introspection \
  search-indexer

suite_test
