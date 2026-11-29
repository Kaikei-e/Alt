# acolyte-orchestrator/CLAUDE.md

## Overview

Versioned report generation orchestrator. **Python 3.14+**, **Starlette**, **Connect-RPC**, **LangGraph**.

> Details: `docs/services/acolyte-orchestrator.md`

## Commands

```bash
# Test (TDD first)
uv run pytest

# Unit tests only
uv run pytest tests/unit/ -v

# E2E tests only
uv run pytest tests/e2e/ -v

# Contract tests (Pact CDC)
uv run pytest tests/contract/ -v --no-cov

# Coverage
uv run pytest --cov=acolyte

# Type check
uv run pyrefly check .

# Lint
uv run ruff check && uv run ruff format

# Run
uv run uvicorn main:create_app --factory --host 0.0.0.0 --port 8090
```

## TDD Workflow

**IMPORTANT**: Write failing tests BEFORE implementation.

- **E2E**: Full service boot, health check, Connect-RPC round-trip
- **CDC**: Pact consumer tests for acolyte → news-creator, acolyte → search-indexer, acolyte → alt-data-hub
- **Unit**: Per-layer tests with mocked dependencies

## Architecture

```
Connect-RPC (AcolyteConnectService) → Usecase → Port ← Gateway → Driver
```

- `handler/connect_service.py` — Connect-RPC `AcolyteService` implementation
- `usecase/graph/` — LangGraph pipeline (planner → gatherer → curator → relevance_guard → hydrator → hydration_guard → compressor → quote_selector → quote_guard → fact_normalizer → section_planner → writer → critic → finalize_guard → finalizer). Every dependency is required: `build_report_graph` takes the relevance scorer and the article-content source as mandatory arguments
- `port/` — Protocol interfaces (ReportRepository, LLMProvider, EvidenceProvider, ArticleContent, RelevanceScorer, JobQueue)
- `gateway/` — PostgreSQL, news-creator, search-indexer adapters
- `driver/` — DB pool, Connect-RPC client factory

## Critical Rules

1. **No updated_at**: Use integer version_no + change_items for versioning
2. **JSONB for auxiliary only**: Citations, tool traces — NOT core queryable fields
3. **Job queue via FOR UPDATE SKIP LOCKED**: No polling-based race
4. **Evidence hydrate**: Search hits carry metadata and a snippet; full text is read from alt-data-hub for the curated top-N only
5. **news-creator as inference plane**: Route LLM calls through news-creator semaphore

## Proto Code Generation

```bash
cd proto && buf generate --template buf.gen.acolyte.yaml            # AcolyteService (server)
# Freshly-installed protoc-gen-go must precede any older one on PATH
PATH="$(go env GOPATH)/bin:$PATH" \
  buf generate --template buf.gen.datahub-acolyte.yaml              # DataHubService (client)
```

## Relevance gate

The Curator scores candidate articles (title + the search snippet the Gatherer keeps on each evidence item, cut to `RERANK_CANDIDATE_MAX_CHARS`) against the request subject, or, when no subject can be derived, against the query of the first facet that found each one (one query per candidate), through news-creator `POST /v1/rerank` at `RERANK_URL`. The endpoint runs one CPU thread, so requests hold `RERANK_BATCH_SIZE` candidates, run one at a time per process (`RERANK_MAX_CONCURRENCY`), and at most `RERANK_MAX_CANDIDATES` candidates are scored per tranche (chosen round-robin across facets), and a second tranche follows only when the first leaves fewer than `MIN_RELEVANT_EVIDENCE` survivors. Candidates under `RERANK_SCORE_FLOOR` are dropped and up to `CURATOR_MAX_EVIDENCE` per section are selected round-robin across facets. A run with fewer than `MIN_RELEVANT_EVIDENCE` survivors ends with `failure_code=insufficient_evidence` (circuit-breaker set) before anything is read or written; a rerank failure, or evidence checkpointed without snippets (start a new run), ends with `rerank_failed` (not in the breaker set).

The window of a report comes from `time_range` (bounded ISO 8601 duration, months and years included; rejected at CreateReport and refused by StartReportRun when invalid), else the request wording, else the report type's default span, and reaches the search as `published_after` / `published_before`. "Recent" without a number spans `RECENT_WINDOW_DAYS`; a window taken from wording is never shorter than `TIME_WINDOW_MIN_HOURS`; day, week, month and year boundaries use `TIME_WINDOW_UTC_OFFSET_HOURS`.

## Run failure codes

`no_evidence` (search failed or found nothing), `insufficient_evidence` (fewer than `MIN_RELEVANT_EVIDENCE` relevant articles), `rerank_failed`, `evidence_hydrate_failed` (alt-data-hub returned no text), `no_content` (no usable quote or groundable content), `quality_gate_failed` (empty or uncited section), `pipeline_error` / `pipeline_crashed`. A retry can help for `rerank_failed`, `evidence_hydrate_failed`, `quality_gate_failed` and `pipeline_crashed`; `no_evidence`, `insufficient_evidence`, `no_content` and `pipeline_error` trip the 10-minute circuit breaker in `start_run_uc`. Meanings: `docs/features/acolyte/data-flow.md`.

## Section rerun

`RerunSection` runs the pipeline's paragraph writer for one section from the latest successful run's checkpoint state, so it needs `CHECKPOINT_ENABLED=true`; it is refused with `failed_precondition` during an active run, without a successful run or checkpoint, for a section outside that run's outline, and when the new text is empty or has no citation (nothing is persisted).

## alt-data-hub client and Notification Outbox

`DATAHUB_URL` and the `MTLS_CERT_FILE` / `MTLS_KEY_FILE` / `MTLS_CA_FILE` paths are always required: the Hydrator reads each curated article's full text from `DataHubService/GetArticleContentByID`, and the notification relay shares that client. The alt-data-hub client reads the certificate files in the lifespan, after in-process enrollment, and an unreadable file fails startup. This does not make an empty certificate volume bootable: `build_ssl_context()` still loads the leaf at import when `MTLS_ENFORCE=true`.

`complete_run` writes a `notification_outbox` row inside the completion
transaction; a relay task forwards it to `DataHubService/EnqueueNotification`
over mTLS. One switch, fail-fast when half-configured (`DATAHUB_URL` is required regardless of the switch):

```
NOTIFICATIONS_ENABLED=true
DATAHUB_URL=https://alt-data-hub:9443
MTLS_ENFORCE=true                             # alt-data-hub always verifies the client cert
```

The relay adds no HTTP route. :8090 authenticates nobody, so it stays `/health`
plus the Connect mount; every tick logs `notification_relay_tick` carrying
`notification_outbox_oldest_pending_age_seconds` and
`notification_outbox_last_tick_timestamp_seconds`, which is the only place
those two values surface here — Prometheus has no series for this service.
