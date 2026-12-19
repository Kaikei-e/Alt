#!/usr/bin/env bash
# e2e/playwright/recap-worker/run.sh
#
# Brings up the recap-worker slice of the alt-staging stack (recap-db + Atlas
# migrator + the multi-aliased recap-pipeline-stub + recap-worker), runs the
# Playwright API suite inside the staging network so the `recap-worker` DNS
# name resolves, and tears the stack down.
#
# ADR-000766 established the `e2e/<framework>/<svc>/run.sh` dispatch contract;
# alt-deploy's release-deploy.yaml probes this path. Everything generic about
# the lifecycle — slice rendering, network-pool reclaim, retrying `up`, the
# failure log dump, secret redaction, teardown ordering — lives in
# `_lib/suite.sh`; see that file for the ordering contract and for why the
# dependency install and the test run are two separate containers.
#
# The alt-staging network is `internal: true`, which silently ignores host port
# publishes, so running the suite inside the network is the only portable way
# to reach the service under test. That constraint is inherited unchanged from
# the Hurl suite this replaces.
#
# Why the stub is one container with four names
# ---------------------------------------------
# The recap pipeline calls four upstreams — recap-subworker, news-creator,
# alt-data-hub and tag-generator. The first two are GPU-bound and impractical
# in CI, so `recap-pipeline-stub` joins the network under four aliases
# (`rw-stub-subworker`, `rw-stub-news-creator`, `rw-stub-alt-backend`,
# `rw-stub-tag-generator`) and serves schema-valid canned responses for every
# RPC the worker issues. The `rw-stub-` prefix keeps those names disjoint from
# the real service names other profiles use, so several profiles can share
# alt-staging at once.
#
# That stub also answers 200 to *every* unmatched path, which is why
# tests/topology.spec.ts asserts `GET /health` is a 404 on BASE_URL: it is the
# one request recap-worker and the stub answer differently.
#
# Before running: the images must exist, or you are testing the previous build
# (CLAUDE.md rule 3, moved into the E2E harness).
#
#   python3 e2e/playwright/_lib/build-images.py recap-worker
#
# recap-worker additionally needs the rust-bert model cache warmed on the
# *host* before the stack starts — compose bind-mounts /opt/rustbert-cache
# read-only and the staging network has no egress, so the container cannot
# reach HuggingFace from inside:
#
#   sudo mkdir -p /opt/rustbert-cache && sudo chown -R 999:999 /opt/rustbert-cache
#   docker run --rm -v /opt/rustbert-cache:/opt/rustbert-cache \
#     ghcr.io/kaikei-e/alt-recap-worker:ci warmup
#
# Environment overrides beyond the shared ones (see _lib/suite.sh):
#   BASE_URL              recap-worker's mTLS axum listener (:9443)
#   PLAINTEXT_URL         recap-worker's plaintext health/metrics listener (:9005)
#   TLS_CLIENT_CERT_FILE  client leaf for an allowlisted peer (CN=alt-backend)
#   TLS_CLIENT_KEY_FILE   private key for TLS_CLIENT_CERT_FILE
#   TLS_DENIED_CERT_FILE  client leaf for an unlisted peer (CN=denied-peer)
#   TLS_DENIED_KEY_FILE   private key for TLS_DENIED_CERT_FILE
#   DEFAULT_GENRE         RECAP_GENRES as the slice sets it
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
# shellcheck source=../_lib/suite.sh
source "$ROOT/e2e/playwright/_lib/suite.sh"

suite_init recap-worker

# recap-pipeline-stub is a test fixture built in-tree at the same rhythm as
# recap-worker, so it rides the same IMAGE_TAG. Forwarding both is what stops
# a CI job that built `:ci` from running the stack against `:main`.
suite_image_tags RECAP_WORKER_IMAGE_TAG RECAP_PIPELINE_STUB_IMAGE_TAG

# Mint throwaway CA + leaves for the ADR-001075 mTLS boundary:
# - recap-worker needs both serverAuth (inbound :9443) and clientAuth (outbound
#   calls to recap-pipeline-stub under MTLS_ENFORCE=true).
# - alt-backend is on staging MTLS_ALLOWED_PEERS; denied-peer is not.
# - recap-pipeline-stub gets a multi-SAN server leaf covering all four
#   rw-stub-* aliases plus recap-pipeline-stub for its own healthcheck.
suite_pki recap-worker alt-backend denied-peer
mint_staging_leaf "$SUITE_PKI_DIR" recap-worker serverAuth,clientAuth
cp "$SUITE_PKI_DIR/recap-worker.pem" "$SUITE_PKI_DIR/svc-cert.pem"
cp "$SUITE_PKI_DIR/recap-worker-key.pem" "$SUITE_PKI_DIR/svc-key.pem"
openssl req -newkey rsa:2048 -nodes \
  -subj "/CN=recap-pipeline-stub" \
  -keyout "$SUITE_PKI_DIR/recap-pipeline-stub-key.pem" \
  -out "$SUITE_PKI_DIR/recap-pipeline-stub.csr" >/dev/null 2>&1
openssl x509 -req -days 1 -sha256 \
  -in "$SUITE_PKI_DIR/recap-pipeline-stub.csr" \
  -CA "$SUITE_PKI_DIR/ca.pem" -CAkey "$SUITE_PKI_DIR/ca-key.pem" -CAcreateserial \
  -extfile <(printf 'subjectAltName=DNS:recap-pipeline-stub,DNS:rw-stub-subworker,DNS:rw-stub-news-creator,DNS:rw-stub-alt-backend,DNS:rw-stub-tag-generator\nextendedKeyUsage=serverAuth\nbasicConstraints=CA:FALSE\nsubjectKeyIdentifier=hash\nauthorityKeyIdentifier=keyid\n') \
  -out "$SUITE_PKI_DIR/recap-pipeline-stub.pem" >/dev/null 2>&1
rm -f "$SUITE_PKI_DIR/recap-pipeline-stub.csr"
chmod 0644 "$SUITE_PKI_DIR"/*.pem

# Business (/v1/*) and /admin/* routes live on mTLS :9443 behind
# MTLS_ALLOWED_PEERS. Plaintext :9005 serves /health/* and /metrics only.
suite_endpoint BASE_URL             "https://recap-worker:9443"
suite_endpoint PLAINTEXT_URL        "http://recap-worker:9005"
suite_endpoint TLS_CLIENT_CERT_FILE "$SUITE_PKI_DIR/alt-backend.pem"
suite_endpoint TLS_CLIENT_KEY_FILE  "$SUITE_PKI_DIR/alt-backend-key.pem"
suite_endpoint TLS_DENIED_CERT_FILE "$SUITE_PKI_DIR/denied-peer.pem"
suite_endpoint TLS_DENIED_KEY_FILE  "$SUITE_PKI_DIR/denied-peer-key.pem"

# Kept in step with compose.staging.yaml's RECAP_GENRES for the recap-worker
# service. `trigger_recap` echoes the configured defaults back when the request
# body omits `genres`, and tests/pipeline.spec.ts asserts that echo; reading the
# value from here makes the compose setting and the expectation one fact.
suite_endpoint DEFAULT_GENRE "ai"

# recap-db-migrator is deliberately absent from this list. It is a one-shot job
# (`restart: "no"`) that exits when done, so `compose up --wait` would poll it
# forever; recap-worker's `depends_on: service_completed_successfully` gate is
# what orders it. setup/global-setup.ts probes a DB-backed endpoint so a
# migration that failed surfaces once, by name, rather than as a 500 on
# whichever spec ran first.
suite_up \
  recap-db \
  recap-pipeline-stub \
  recap-worker

suite_test
