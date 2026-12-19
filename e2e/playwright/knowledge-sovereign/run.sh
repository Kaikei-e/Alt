#!/usr/bin/env bash
# e2e/playwright/knowledge-sovereign/run.sh
#
# Brings up the knowledge-sovereign slice of the alt-staging stack (Postgres +
# Atlas migrator + the sovereign service), runs the Playwright API suite inside
# the staging network so the `knowledge-sovereign` DNS name resolves, and tears
# the stack down.
#
# ADR-000766 established the `e2e/<framework>/<svc>/run.sh` dispatch contract;
# alt-deploy's release-deploy.yaml probes this path. Everything generic about
# the lifecycle lives in `_lib/suite.sh` — see that file for the ordering
# contract and for why the install and the run are two separate containers.
#
# Two things the retired Hurl run.sh did are deliberately NOT carried over:
#
#   * The UUID minting (`tenant_id`, `user_id`, `lens_id`, `lens_version_id`,
#     `signal_id`, `event_id`) and the `--variable` plumbing that threaded one
#     identity set through all twenty scenarios. Identities are now per-test
#     (src/fixtures.ts), which is what removes the `--jobs 1` requirement.
#   * `TODAY` / `OCCURRED_AT`. Deriving both from one shell `date` call was the
#     right instinct — they must agree across the UTC midnight boundary — and
#     `instant()` in src/fixtures.ts keeps it, per test rather than per run.
#
# Environment overrides beyond the shared ones (see _lib/suite.sh):
#   BASE_URL / PLAINTEXT_URL  mTLS Connect-RPC (:9443) / plaintext health-only (:9500).
#   METRICS_URL  operator listener (METRICS_ADDR): /health, /metrics, /admin/*.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
# shellcheck source=../_lib/suite.sh
source "$ROOT/e2e/playwright/_lib/suite.sh"

suite_init knowledge-sovereign

suite_image_tags KNOWLEDGE_SOVEREIGN_IMAGE_TAG
suite_pki knowledge-sovereign alt-backend denied-peer

suite_endpoint BASE_URL             "https://knowledge-sovereign:9443"
suite_endpoint PLAINTEXT_URL        "http://knowledge-sovereign:9500"
suite_endpoint METRICS_URL          "http://knowledge-sovereign:9501"
suite_endpoint TLS_CLIENT_CERT_FILE "$SUITE_PKI_DIR/alt-backend.pem"
suite_endpoint TLS_CLIENT_KEY_FILE  "$SUITE_PKI_DIR/alt-backend-key.pem"
suite_endpoint TLS_DENIED_CERT_FILE "$SUITE_PKI_DIR/denied-peer.pem"
suite_endpoint TLS_DENIED_KEY_FILE  "$SUITE_PKI_DIR/denied-peer-key.pem"

# The migrator is named explicitly rather than left to `depends_on`: it is a
# run-to-completion container, and `up --wait` only waits for a service it was
# asked to bring up. Without it the suite can start against a database whose
# `knowledge_projection_versions` seed row does not exist yet — which
# setup/global-setup.ts would then poll for until it timed out, reporting a
# readiness failure instead of a migration one.
suite_up \
  knowledge-sovereign-db \
  knowledge-sovereign-db-migrator \
  knowledge-sovereign

suite_test
