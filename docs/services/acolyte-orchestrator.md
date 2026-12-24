# Acolyte Orchestrator

_Last reviewed: September 5, 2026_

**Location:** `acolyte-orchestrator/`
**Port:** 8090 (in-container plaintext REST `/health` only, not published to the host; Connect RPCs on `:8090` return `401`) — inbound mTLS on `:9443` is the Connect-RPC listener; the client's verified certificate CN is the caller identity (`alt-butterfly-facade`), never a header

## Role

- **Versioned Report Generation**: LangGraph-based pipeline for generating AI research reports with version control
- **Evidence Retrieval**: Hybrid search (vector + BM25) via search-indexer with RRF fusion
- **Claim-Based Writing**: Structured paragraph generation with citation tracking
- **Critic Loop**: Quality assurance via revision feedback (max 3 iterations)

## Design Invariants & Product Constraints

- **Settings-driven configuration**: 設定値はハードコードせず環境変数・Pydantic settings 経由で注入可能にする。
- **Checkpoint resume self-check**: LangGraph チェックポイントからの復帰可能性を常に設計上意識し、冪等性を担保する ([[runbooks/acolyte-checkpoint-resume]])。
- **一覧画面に再生ボタンを置かない**: レポート一覧画面に再生（再生成）ボタンを配置しない（Acolyte プロダクト制約）。意図しない大量再生成やリソース枯渇を防ぐ。
- **2本線 UI**: Acolyte 固有の視覚要素として保持。

## Architecture Overview

```mermaid
flowchart TB
    subgraph Client
        BFF[alt-butterfly-facade]
    end

    subgraph acolyte-orchestrator
        Connect[Connect-RPC<br/>AcolyteService]
        Usecase[Usecases]
        Graph[LangGraph Pipeline]
    end

    subgraph Pipeline["LangGraph Nodes"]
        direction LR
        Planner --> Gatherer --> Curator --> RelevanceGuard --> Hydrator
        Hydrator --> HydrationGuard --> Compressor --> QuoteSelector --> QuoteGuard --> FactNormalizer
        FactNormalizer --> SectionPlanner --> Writer --> Critic
        Critic -->|revise| Writer
        Critic -->|accept| FinalizeGuard --> Finalizer
    end

    subgraph External
        NewsCreator[news-creator<br/>:11434]
        SearchIndexer[search-indexer<br/>:9300]
        AcolyteDB[(acolyte-db<br/>:5439)]
    end

    BFF -->|Connect-RPC| Connect
    Connect --> Usecase --> Graph
    Graph --> NewsCreator
    Graph --> SearchIndexer
    Graph --> AcolyteDB
```

## Directory Structure

```
acolyte-orchestrator/
├── Dockerfile
├── CLAUDE.md
├── main.py                         # Application factory (Starlette + DI wiring)
├── pyproject.toml
├── uv.lock
├── acolyte/
│   ├── config/
│   │   └── settings.py             # Pydantic settings from env vars
│   ├── domain/
│   │   ├── report.py               # Report, ReportVersion entities
│   │   ├── brief.py                # ReportBrief (input specification)
│   │   ├── claim.py                # Claim-based writing model
│   │   ├── fact.py                 # Extracted facts with source tracking
│   │   ├── paragraph.py            # Paragraph with citations
│   │   ├── section_contract.py     # Section structure contract
│   │   ├── query_facet.py          # Multi-facet query expansion
│   │   ├── query_variant.py        # Query variants for hybrid search
│   │   ├── fusion.py               # RRF/CC fusion strategies
│   │   ├── source_map.py           # Evidence source tracking
│   │   ├── quote_selection.py      # Quote extraction model
│   │   ├── compressed_evidence.py  # Compressed evidence chunks
│   │   ├── executive_summary.py    # ES generation model
│   │   ├── critic_taxonomy.py      # Critic feedback taxonomy
│   │   ├── eval.py                 # Evaluation models
│   │   └── run.py                  # ReportRun entity
│   ├── port/
│   │   ├── report_repository.py    # ReportRepositoryPort
│   │   ├── llm_provider.py         # LLMProviderPort
│   │   ├── evidence_provider.py    # EvidenceProviderPort
│   │   ├── job_queue.py            # JobQueuePort
│   │   ├── article_content.py      # ArticleContentPort (full text from alt-data-hub)
│   │   ├── relevance_scorer.py     # RelevanceScorerPort (cross-encoder scores)
│   │   ├── hyde_generator.py       # HyDEGeneratorPort
│   │   ├── notification_outbox.py  # NotificationOutboxPort
│   │   └── report_evaluator.py     # ReportEvaluatorPort
│   ├── gateway/
│   │   ├── postgres_report_gw.py   # PostgreSQL report repository
│   │   ├── postgres_job_gw.py      # PostgreSQL job queue (FOR UPDATE SKIP LOCKED)
│   │   ├── postgres_notification_outbox_gw.py # notification_outbox writer (report completion)
│   │   ├── datahub_notification_gw.py # relay client: DataHubService/EnqueueNotification (mTLS)
│   │   ├── ollama_gw.py            # LLM client for the local news-creator proxy
│   │   ├── vllm_gw.py              # vLLM client (LLM_PROVIDER=vllm, remote)
│   │   ├── news_creator_hyde_gw.py # HyDE passage generation via news-creator
│   │   ├── search_indexer_gw.py    # search-indexer gateway
│   │   ├── datahub_article_content_gw.py # DataHubService/GetArticleContentByID (mTLS)
│   │   ├── news_creator_rerank_gw.py # news-creator POST /v1/rerank
│   │   ├── checkpoint_factory.py   # LangGraph checkpoint factory
│   │   ├── memory_report_gw.py     # In-memory report repo (testing)
│   │   └── memory_job_gw.py        # In-memory job queue (testing)
│   ├── handler/
│   │   └── connect_service.py      # AcolyteConnectService implementation
│   ├── usecase/
│   │   ├── create_report_uc.py
│   │   ├── get_report_uc.py
│   │   ├── list_reports_uc.py
│   │   ├── start_run_uc.py
│   │   ├── rerun_section_uc.py
│   │   ├── reconcile_orphaned_runs_uc.py # fails unfinished runs at boot (no auto-resume)
│   │   ├── relay_notifications_uc.py     # notification_outbox -> DataHubService relay loop
│   │   ├── graph/
│   │   │   ├── report_graph.py     # LangGraph pipeline builder
│   │   │   ├── state.py            # ReportGenerationState
│   │   │   ├── xml_parse.py        # XML response parsing
│   │   │   ├── llm_parse.py        # LLM output parsing
│   │   │   └── nodes/
│   │   │       ├── planner_node.py         # Query expansion, facet extraction
│   │   │       ├── gatherer_node.py        # Hybrid search (vector + BM25)
│   │   │       ├── curator_node.py         # Rerank-based curation (no LLM)
│   │   │       ├── hydrator_node.py        # Full body fetch (top-N)
│   │   │       ├── compressor_node.py      # Evidence compression
│   │   │       ├── quote_selector_node.py  # Quote extraction
│   │   │       ├── fact_normalizer_node.py # Fact normalization
│   │   │       ├── section_planner_node.py # Section structure planning
│   │   │       ├── writer_node.py          # Claim-based paragraph generation
│   │   │       ├── critic_node.py          # Quality feedback + revision loop
│   │   │       ├── finalizer_node.py       # DB persistence
│   │   │       └── extractor_node.py       # (legacy)
│   │   └── eval/
│   │       ├── eval_runner.py
│   │       ├── checklist_evaluator.py
│   │       └── rubric_evaluator.py
│   ├── gen/proto/                  # Generated protobuf + Connect-RPC stubs
│   │   └── alt/acolyte/v1/
│   ├── infra/
│   │   ├── logging.py              # structlog configuration
│   │   ├── inbound_tls.py          # Wave 4 in-process mTLS listener (:9443)
│   │   ├── mtls_client.py          # outbound mTLS SSLContext for httpx callers
│   │   ├── peer_identity.py        # peer-CN auth middleware + allowlist
│   │   └── pki/                    # step-ca enrollment/renewal
│   └── driver/
│       └── datahub_client.py       # DataHubService Connect-RPC client factory
└── tests/
    ├── unit/                       # Per-node unit tests
    ├── e2e/                        # Service boot + Connect-RPC round-trip
    └── contract/                   # Pact CDC tests (news-creator, search-indexer)
```

## Configuration

### Environment Variables

#### Service

| Variable | Default | Description |
|----------|---------|-------------|
| `HOST` | `0.0.0.0` | Server bind host |
| `PORT` | `8090` | Server port |
| `LOG_LEVEL` | `info` | Log level (debug/info/warning/error) |

#### Database

| Variable | Default | Description |
|----------|---------|-------------|
| `ACOLYTE_DB_DSN` | `postgresql://postgres:password@localhost:5432/alt_db` | PostgreSQL connection string |
| `ACOLYTE_DB_PASSWORD_FILE` | - | Secret file path (Docker secrets) |
| `DB_POOL_MIN_SIZE` | `2` | Minimum pool connections |
| `DB_POOL_MAX_SIZE` | `10` | Maximum pool connections |

#### External Services

| Variable | Default | Description |
|----------|---------|-------------|
| `NEWS_CREATOR_URL` | `http://news-creator:11434` | Ollama LLM endpoint |
| `SEARCH_INDEXER_URL` | `http://search-indexer:9300` | search-indexer endpoint |

#### Auth (mTLS peer identity)

There is no shared service-secret token. Inbound identity comes from the verified
client certificate on the mTLS listener (`:9443`); `PEER_IDENTITY_STRICT=true` in
`compose/acolyte.yaml` rejects plaintext `:8090` Connect RPCs without a verified
peer CN (`401`), exempting only `GET /health` for the in-container healthcheck.
The code default and the deployed (`compose/acolyte.yaml`) value differ for several
of these — both are listed below so this table works as a reference for either.

| Variable | Code default | `compose/acolyte.yaml` | Description |
|----------|---------|---------|-------------|
| `PEER_IDENTITY_STRICT` | `false` | `true` | Reject non-`/health` requests with a missing/unknown peer CN |
| `MTLS_ALLOWED_PEERS` | (empty — any alt-CA-signed cert accepted) | `alt-butterfly-facade` | Allowed inbound peer CNs |
| `PEER_IDENTITY_TRUSTED` | `off` | `off` | Governs only whether a loopback sidecar-injected `X-Alt-Peer-Identity` header is honoured as a fallback when there is no verified TLS peer |
| `INBOUND_TLS_ENABLED` | `false` | `true` | Bind the in-process mTLS listener (`INBOUND_TLS_HOST:INBOUND_TLS_PORT`, default `0.0.0.0:9443`) |
| `MTLS_ENFORCE` | `false` | `true` | Present a client certificate on outbound calls (required for the notification relay) |
| `MTLS_CERT_FILE` / `MTLS_KEY_FILE` / `MTLS_CA_FILE` | - | `/certs/svc-cert.pem` / `/certs/svc-key.pem` / `/trust/ca-bundle.pem` | Outbound client cert material |

#### LLM Provider

| Variable | Default | Description |
|----------|---------|-------------|
| `LLM_PROVIDER` | `ollama` | `ollama` routes through the local news-creator proxy; `vllm` routes to a remote vLLM server (serves Qwen3.5-27B via an OpenAI-compatible API) |
| `VLLM_API_KEY` | - | vLLM API key (if using vllm) |

#### HyDE (cross-lingual query expansion)

| Variable | Default | Description |
|----------|---------|-------------|
| `HYDE_ENABLED` | `true` | Gatherer asks the LLM for a short target-language passage per topic and injects it as an extra query variant |
| `HYDE_TIMEOUT_S` | `8.0` | Timeout for the HyDE generation call (compose overrides to 30s — Gemma4 Q4 generation typically takes 10-20s) |
| `HYDE_MAX_CHARS` | `600` | Max characters of the generated passage |
| `HYDE_NUM_PREDICT` | `400` | Max tokens for the HyDE generation call |

#### Notification Outbox Relay

One switch drives both halves: `complete_run` writes a `notification_outbox` row
(acolyte-db) inside the completion transaction, and a relay task forwards it to
`DataHubService/EnqueueNotification` over mTLS. Fail-fast when half-configured —
see `acolyte-orchestrator/CLAUDE.md`. Each notification is addressed to the
owner recorded on the completed report; reports without an owner are skipped.

| Variable | Default | Description |
|----------|---------|-------------|
| `NOTIFICATIONS_ENABLED` | `false` | Enable the outbox producer + relay |
| `DATAHUB_URL` | - | `alt-data-hub` mTLS endpoint (e.g. `https://alt-data-hub:9443`); always required: the Hydrator reads full article text from it, and the notification relay shares the client |
| `DATAHUB_TIMEOUT_MS` | `30000` | Per-call timeout of the alt-data-hub client |

#### Relevance Gate and Evidence

The Curator calls news-creator `POST /v1/rerank` (no LLM). The endpoint runs one CPU thread, so requests are small and sequential.

| Variable | Default | Description |
|----------|---------|-------------|
| `RERANK_URL` | `https://news-creator:9443` | news-creator base URL (http or https); a malformed value fails startup |
| `RERANK_SCORE_FLOOR` | `0.05` | Candidates scoring under this are dropped |
| `MIN_RELEVANT_EVIDENCE` | `3` | Fewer survivors end the run as `insufficient_evidence` |
| `CURATOR_MAX_EVIDENCE` | `10` | Articles selected per section |
| `RERANK_BATCH_SIZE` | `8` | Candidates per request (1-16) |
| `RERANK_MAX_CANDIDATES` | `60` | Candidates scored per tranche; a second tranche follows only when the first leaves too few survivors |
| `RERANK_MAX_CONCURRENCY` | `1` | Concurrent rerank requests per process |
| `RERANK_TIMEOUT_S` | `60.0` | Per-request timeout, started once the request holds its slot |
| `RERANK_CANDIDATE_MAX_CHARS` | `300` | Title + snippet characters scored per candidate |
| `RERANK_QUERY_MAX_CHARS` | `4096` | Query characters sent |

| Variable | Default | Description |
|----------|---------|-------------|
| `ARTICLE_BODY_MAX_CHARS` | `12000` | Article text kept per curated article |
| `ARTICLE_FETCH_CONCURRENCY` | `4` | Concurrent alt-data-hub reads |
| `QUOTE_MAX_CHARS` | `300` | Longest quotable sentence |
| `QUOTE_MAX_SYMBOL_RATIO` | `0.2` | Highest share of symbols in a quotable sentence |
| `QUOTE_PREAMBLE_MAX_CHARS` | `40` | A shorter lead-in with no number or name is not quotable |
| `QUOTE_MIN_CHARS` / `QUOTE_FALLBACK_MIN_CHARS` | `8` / `20` | Shortest quote, and shortest sentence chosen by position alone |
| `SECTION_MIN_LENGTH_RATIO` | `0.5` | Critic: shortest acceptable section as a share of its claims' lower length targets |
| `RECENT_WINDOW_DAYS` | `30` | Span of "recent" without a number |
| `TIME_WINDOW_UTC_OFFSET_HOURS` | `9` | Where a day, week, month or year starts |
| `TIME_WINDOW_MIN_HOURS` | `24` | Shortest window taken from request wording |

The window of a report comes from `time_range` (bounded ISO 8601 duration; invalid values are rejected at `CreateReport` and refused by `StartReportRun`), else the request wording, else the report type's default span.

#### Legacy Report Ownership Backfill & Startup Gate

When upgrading from the pre-ownership schema, legacy reports carry `user_id = NULL`.
The automated startup gate runs before the API serves: if unowned reports exist and neither
variable is configured (or if a mapping is incomplete), startup fails fast with
`UnmappedLegacyReportsError`. Fresh/empty databases pass cleanly without configuration.

| Variable | Default | Description |
|----------|---------|-------------|
| `ACOLYTE_LEGACY_REPORT_OWNER_ID` | - | Single-tenant owner UUID; assigns all unowned legacy reports to this owner |
| `ACOLYTE_LEGACY_REPORT_MAPPING_FILE` | - | In-container path to JSON file mapping `{"<report_id>": "<user_id>"}` for multi-tenant migration (mount host JSON file into container, e.g. `- ./mapping.json:/etc/acolyte/legacy_mapping.json:ro`) |


#### LLM Defaults

| Variable | Default | Description |
|----------|---------|-------------|
| `DEFAULT_MODEL` | `gemma4-e4b-12k` | Default LLM model |
| `DEFAULT_NUM_PREDICT` | `2000` | Default max tokens |
| `LLM_NUM_CTX` | `12288` | Context window size |
| `LLM_STOP_TOKENS` | - | Comma-separated stop tokens |

#### LLM Mode Tuning

| Variable | Default | Description |
|----------|---------|-------------|
| `STRUCTURED_TEMPERATURE` | `0.0` | Temperature for structured output |
| `STRUCTURED_NUM_PREDICT` | `1024` | Max tokens for structured output |
| `LONGFORM_TEMPERATURE` | `0.7` | Temperature for longform generation |
| `LONGFORM_NUM_PREDICT` | `4000` | Max tokens for longform |
| `LONGFORM_THINK` | `false` | Enable thinking mode for longform |

#### Paragraph Generation

| Variable | Default | Description |
|----------|---------|-------------|
| `PARAGRAPH_NUM_PREDICT` | `1000` | Default paragraph tokens |
| `PARAGRAPH_NUM_PREDICT_ANALYSIS` | `1200` | Analysis section tokens |
| `PARAGRAPH_NUM_PREDICT_CONCLUSION` | `1500` | Conclusion section tokens |
| `PARAGRAPH_NUM_PREDICT_ES` | `600` | Executive summary tokens |

#### Fact Normalization

| Variable | Default | Description |
|----------|---------|-------------|
| `FACT_NUM_PREDICT` | `512` | Fact extraction tokens |
| `MAX_FACTS_TOTAL` | `20` | Maximum facts per report |

#### Job Worker

| Variable | Default | Description |
|----------|---------|-------------|
| `JOB_POLL_INTERVAL_SECONDS` | `5.0` | Job queue poll interval |
| `WORKER_ID` | `acolyte-1` | Worker identifier |

#### Checkpointing

| Variable | Default | Description |
|----------|---------|-------------|
| `CHECKPOINT_ENABLED` | `false` | Enable LangGraph checkpointing; `RerunSection` needs it, because it reads the latest successful run's state from the checkpoint |

## API Endpoints

### REST

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/health` | Health check |

### Connect-RPC (AcolyteService)

| RPC | Description |
|-----|-------------|
| `CreateReport` | Create a new report with optional brief |
| `GetReport` | Get report with current sections |
| `ListReports` | Paginated report list |
| `GetReportVersion` | Get specific version snapshot |
| `ListReportVersions` | List version history with change items |
| `DiffReportVersions` | Diff between two versions |
| `StartReportRun` | Start generation pipeline |
| `GetRunStatus` | Get run status and jobs |
| `StreamRunProgress` | Stream run progress events (server-streaming) |
| `RerunSection` | Regenerate a section through the paragraph writer from the latest successful run's checkpoint; needs `CHECKPOINT_ENABLED=true`, refused (`failed_precondition`) while a run is active, without a successful run or checkpoint, or when the new text has no citation |
| `DeleteReport` | Delete a report (rejected with `FAILED_PRECONDITION` while a run is active) |
| `HealthCheck` | Health check |

## LangGraph Pipeline

The report generation pipeline consists of 11 nodes and 4 guards (`relevance_guard`, `hydration_guard`, `quote_guard`, `finalize_guard`) that end a run with a failure code instead of spending inference on nothing. The run failure codes (`no_evidence`, `insufficient_evidence`, `rerank_failed`, `evidence_hydrate_failed`, `no_content`, `quality_gate_failed`, `pipeline_error`, `pipeline_crashed`) are described in `docs/features/acolyte/data-flow.md`.

| Node | Role |
|------|------|
| **Planner** | Query expansion, facet extraction from brief |
| **Gatherer** | Hybrid search (vector + BM25) with RRF fusion |
| **Curator** | Cross-encoder relevance scoring of title + snippet; no LLM |
| **Hydrator** | Read full article text from alt-data-hub (curated articles only) |
| **Compressor** | Compress evidence to fit context window |
| **QuoteSelector** | Extract key quotes with source tracking |
| **FactNormalizer** | Normalize facts across sources |
| **SectionPlanner** | Plan section structure with claim contracts |
| **Writer** | Claim-based paragraph generation with citations |
| **Critic** | Drops duplicate claims, one rewrite per paragraph, content gate; triggers revision loop (max 3) |
| **Finalizer** | Persist to database, bump version |

### Pipeline Checkpointing

When `CHECKPOINT_ENABLED=true`:
- Uses a PostgreSQL-backed LangGraph checkpointer (`AsyncPostgresSaver`), thread-keyed by `acolyte-run:{run_id}`
- `durability="sync"` ensures every super-step is persisted before the graph proceeds
- Critical for long-running pipelines (70+ minutes)

**Resume is manual, not automatic.** On startup, `ReconcileOrphanedRunsUsecase` fails
every run still `pending`/`running` from a crashed or restarted process
(`failure_code=orphaned_after_restart`) — there is no poller and no
checkpoint-driven auto-resume, because whether a crashed run's in-flight side
effects (news-creator calls already issued, evidence already gathered) are safe
to replay is a per-pipeline judgment call, not a safe default to guess at boot.
An operator resumes a specific run with `scripts/resume_run.py --run-id <uuid>`,
which reuses the deterministic thread_id so the checkpointer picks up from the
last successful super-step. Resume always replays the current node from its
start (checkpoints are saved only at node boundaries). Article text is read
from alt-data-hub when the hydrator runs, so a resumed process needs
`DATAHUB_URL` and the mTLS material, like the service. A checkpoint written
before the Curator kept search snippets cannot be scored again and ends as
`rerank_failed`: start a new run.

## Health Check

```yaml
healthcheck:
  test: ["CMD", "curl", "-f", "http://localhost:8090/health"]
  interval: 30s
  timeout: 5s
  retries: 3
  start_period: 15s
```

### Manual Verification

```bash
# In-container REST health (plaintext :8090 is health-only and not published on the host)
docker compose -f compose/compose.yaml -p alt exec acolyte-orchestrator \
  curl -fsS http://localhost:8090/health

# Connect-RPC health via BFF (alt-butterfly-facade dials :9443 over mTLS)
curl -fsS http://localhost:9250/alt.acolyte.v1.AcolyteService/HealthCheck \
  -H "Content-Type: application/json" \
  -H "X-Alt-Backend-Token: $BACKEND_TOKEN" \
  -d '{}'
```

## Related Services

| Service | Relationship |
|---------|-------------|
| `acolyte-db` | PostgreSQL storage for reports, versions, and the notification outbox |
| `news-creator` | Default LLM inference plane (local Ollama proxy); `LLM_PROVIDER=vllm` routes to a remote vLLM server instead |
| `search-indexer` | Evidence retrieval (hybrid search) |
| `alt-butterfly-facade` | BFF routing to Acolyte API (only allowed mTLS peer by default) |
| `alt-data-hub` | Full article text for the Hydrator (`GetArticleContentByID`, mTLS, always); notification relay target (`EnqueueNotification`) when `NOTIFICATIONS_ENABLED=true` |

## Development

### Running Locally

```bash
cd acolyte-orchestrator

# Install dependencies
uv sync

# Run tests (TDD first!)
uv run pytest

# Type check
uv run pyrefly check .

# Lint
uv run ruff check && uv run ruff format

# Run server
uv run uvicorn main:create_app --factory --host 0.0.0.0 --port 8090
```

### Docker

```bash
# Build and run
docker compose -f compose/acolyte.yaml up --build acolyte-orchestrator -d

# Logs
docker compose -f compose/acolyte.yaml logs -f acolyte-orchestrator
```

### Proto Code Generation

```bash
cd proto && buf generate --template buf.gen.acolyte.yaml
```

## Troubleshooting

| Symptom | Cause | Resolution |
|---------|-------|------------|
| Pipeline stuck | Checkpoint corruption | Clear checkpoints, restart run |
| LLM timeout | Model overloaded | Read timeout is a fixed 600s in the outbound HTTP client (not env-configurable); check news-creator queue depth/capacity |
| Empty sections | No evidence found | Check search-indexer connectivity, verify article indexing |
| Revision loop exhausted | Quality threshold unmet | Review critic feedback, adjust prompts |
| Connection refused | Service not ready | Wait for health check; verify `alt-butterfly-facade` → `acolyte-orchestrator:9443` mTLS connectivity |

## Known failure patterns

Cross-cutting incident knowledge lives in [[runbooks/crystallized-knowledge]]; symptom-first entry points are in the [[runbooks/README|runbooks index]].

- **Empty report sections while every layer returns HTTP 200** → search-indexer started requiring `X-Service-Token` and the gateway swallowed the 401 as a warning, so reports were generated from zero evidence for 24h → PM-2026-025. Auth-boundary changes must ship consumer-side token injection in the same deploy; treat 401 as fail-fast, never as a silent degrade.
- **Resume after crash re-runs a long node from its start** → the LangGraph checkpointer persists only at super-step (node) boundaries; resume is a replay from the node head, never mid-loop. Split multi-item loops into per-item self-loop super-steps, use `durability="sync"`, and keep node side effects idempotent → [[000673]], [[000679]], [[000690]], [[acolyte-checkpoint-resume]].
- **Crashed run turns zombie or is resumed by the wrong pipeline** → in-flight job rows from a dead process are orphans by definition. The current fix (superseding the `trigger_source`-discriminator/age-window design from [[000708]], [[000709]]) is simpler: `ReconcileOrphanedRunsUsecase` unconditionally fails every `pending`/`running` run at boot (`orphaned_after_restart`) and there is no automatic resume at all — an operator resumes a specific run explicitly via `scripts/resume_run.py --run-id <uuid>` → PM-2026-024, [[acolyte-pipeline-recovery]].
- **Truncated or invalid JSON from structured LLM calls** → three known Gemma4/Ollama bugs: thinking tokens consume `num_predict`, `think=false` + `format` ignores the format, and `/api/generate` ignores `think`. Design around them with a deterministic main path (LLM as secondary), micro-generation, and tiny schemas → [[000665]], [[000671]], [[000675]], [[acolyte-llm-timeout]].
- **mTLS handshake failures although certs on disk are fresh** → inbound TLS now terminates in the parent; a leftover nginx / pki-agent sidecar is a dual writer or a stale historical fact (PM-2026-029). Recreate **`acolyte-orchestrator`**, then verify the **served** cert on the parent (`INBOUND_MTLS` / `:9443`), not only the files on disk → [[runbooks/pki-agent-recovery]] / [[000978]].
- **Degraded mode and manual recovery**:
  - LLM timeout / latency spike: [[runbooks/acolyte-llm-timeout]]
  - Pipeline recovery & stuck job cleanup: [[runbooks/acolyte-pipeline-recovery]]
  - Checkpoint resume operations: [[runbooks/acolyte-checkpoint-resume]]
  - Degraded mode operation: [[runbooks/acolyte-degraded-mode]]
  - Manual report regeneration: [[runbooks/acolyte-manual-regeneration]]
