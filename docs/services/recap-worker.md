# Recap Worker

_Last reviewed: November 19, 2026_

**Location:** `recap-worker` (Crate: `recap-worker/recap-worker`)

## Role
`recap-worker` is the **orchestrator and pipeline runner** for the Alt recap system. Written in Rust (2024 edition), it manages the end-to-end flow of generating Japanese news recaps on the **3-day** daily window.

It delegates **heavy ML tasks** (embedding generation, coarse classification, clustering) to `recap-subworker`, keeping the worker itself focused on high-throughput data processing, pipeline coordination, and persistence.

**Pipelines:**
1.  **3-Day Recap Pipeline:** Daily quick-catch batch process with a 3-day article window (`RECAP_3DAYS_WINDOW_DAYS`), running on the daily JST batch schedule and via `POST /v1/generate/recaps/3days`.
2.  **Morning Update Pipeline (Morning Letter):** Runs every ~30 minutes, gated by `MORNING_DAEMON_ENABLED`. Enabled in the Compose deployment (`compose/recap.yaml` supplies `MORNING_DAEMON_ENABLED=true`); the binary's own default when the variable is unset is **off**, logged at startup as `morning daemon disabled`. Fetches recent articles, hash-dedups and groups them, folds in the latest 3-day recap context, and asks `news-creator` to compose an editorial "Morning Letter" (overnight groups + recap highlights + a one-sentence through-line). Persisted to `morning_letters` / `morning_letter_sources` / `morning_article_groups` and served via `/v1/morning/letters/*`.
3.  **Theme Pages Pipeline:** Runs daily on a UTC schedule (`RECAP_THEMES_UTC_TIME`, default `19:00`) and via `POST /v1/generate/themes`, gated by `RECAP_THEMES_ENABLED` (requires `RECAP_KNOWLEDGE_EMIT=true` and an owner scope). Fetches a user's read articles from `knowledge-sovereign` and bodies from `alt-data-hub`, embeds and clusters them via `recap-subworker`, continues existing themes by centroid similarity, generates and verifies theme pages via `news-creator` and `recap-subworker`, persists immutable versions and attempt records to `read_theme_runs` / `read_themes` / `read_theme_versions` / `read_theme_version_publications` / `read_theme_generation_attempts`, emits `reading.theme_version_created.v1` events, and serves pages via `GET /v1/themes/{theme_id}`.

## Service Snapshot

| Layer | Responsibilities |
| --- | --- |
| **Control Plane** | Axum router exposing: <br>- **Ops**: `/health/ready`, `/health/live`, `/metrics` (Prometheus) <br>- **Triggers**: `/v1/generate/recaps/3days`, `/v1/generate/themes` <br>- **Fetch**: `/v1/recaps/3days`, `/v1/recaps/search`, `/v1/recaps/genres/indexable`, `/v1/morning/updates` <br>- **Morning Letter**: `/v1/morning/letters/*` (latest, regenerate, by date, sources) <br>- **Themes**: `/v1/themes/{theme_id}` (Theme page and version history) <br>- **Admin**: `/admin/jobs/retry`, `/admin/genre-learning` <br>- **Dashboard**: `/v1/dashboard/*` (Metrics, Overview, Logs, Jobs, recap_jobs, job-progress, job-stats) <br>- **Eval**: `/v1/evaluation/*` (Genre classification stats) |
| **Pipeline Core** | `src/pipeline/`: Modular stages for Fetch, Preprocess, Dedup, Genre, Select, Evidence, Dispatch, Persist; plus `src/pipeline/morning.rs` and `src/pipeline/themes/`. |
| **Clients** | `src/clients/`: Strongly-typed HTTP clients for: <br>- **`recap-subworker`**: Coarse classification (`/v1/classify/coarse`), clustering (`/v1/runs`), story clustering, and claim verification. <br>- **`news-creator`**: LLM summarization (`/v1/summary/generate`, `/v1/summary/generate/batch`) and theme page generation. <br>- **`alt-backend` / `alt-data-hub`**: Article fetching. <br>- **`knowledge-sovereign`**: Reading source listing and event emission. <br>- **`tag-generator`**: Optional tag enrichment. |
| **Classification** | **Remote Coarse**: Calls `recap-subworker` (`/v1/classify/coarse`) for initial genre assignment. <br>**Local Refine**: Optional Graph Label Propagation stage (`src/pipeline/genre_refine/`) using cached graph data. |
| **Store** | `src/store/`: SQLx DAO managing `recap_jobs`, `recap_sections` / `recap_outputs`, `recap_cluster_evidence`, `recap_genre_learning_results`, `read_theme_runs` / `read_themes` / `read_theme_versions` / `read_theme_version_publications` / `read_theme_generation_attempts`, `notification_outbox`, and `tag_label_graph` (cached from DB). |

## API Endpoints

### Ops
| Endpoint | Method | Description |
| --- | --- | --- |
| `/health/ready` | GET | Readiness probe |
| `/health/live` | GET | Liveness probe (used by Docker `healthcheck` subcommand) |
| `/metrics` | GET | Prometheus metrics exporter |

### Triggers
| Endpoint | Method | Description |
| --- | --- | --- |
| `/v1/generate/recaps/3days` | POST | Trigger 3-day recap pipeline |
| `/v1/generate/themes` | POST | Trigger theme-page generation run |

### Fetch
| Endpoint | Method | Description |
| --- | --- | --- |
| `/v1/recaps/3days` | GET | Retrieve latest 3-day recap |
| `/v1/recaps/search` | GET | Search recaps |
| `/v1/recaps/genres/indexable` | GET | List genres eligible for indexing |
| `/v1/morning/updates` | GET | Retrieve morning updates |

### Morning Letter
| Endpoint | Method | Description |
| --- | --- | --- |
| `/v1/morning/letters/latest` | GET | Retrieve the latest Morning Letter |
| `/v1/morning/letters/regenerate` | POST | Regenerate the Morning Letter |
| `/v1/morning/letters/{target_date}` | GET | Retrieve the Morning Letter for a given date |
| `/v1/morning/letters/{letter_id}/sources` | GET | Retrieve source articles cited by a Morning Letter |

### Themes
| Endpoint | Method | Description |
| --- | --- | --- |
| `/v1/themes/{theme_id}` | GET | Retrieve a theme page and version history (`?user_id=<uuid>`, optional `?version=<n>`) |

### Admin
| Endpoint | Method | Description |
| --- | --- | --- |
| `/admin/jobs/retry` | POST | Retry failed jobs |
| `/admin/genre-learning` | POST | Receive genre learning results |

### Evaluation
| Endpoint | Method | Description |
| --- | --- | --- |
| `/v1/evaluation/genres` | POST | Run genre classification evaluation |
| `/v1/evaluation/genres/latest` | GET | Get latest evaluation result |
| `/v1/evaluation/genres/{run_id}` | GET | Get evaluation result by run ID |

### Dashboard
| Endpoint | Method | Description |
| --- | --- | --- |
| `/v1/dashboard/metrics` | GET | Get dashboard metrics |
| `/v1/dashboard/overview` | GET | Get dashboard overview |
| `/v1/dashboard/logs` | GET | Get dashboard logs |
| `/v1/dashboard/jobs` | GET | Get jobs list |
| `/v1/dashboard/recap_jobs` | GET | Get recap job details |
| `/v1/dashboard/job-progress` | GET | Get job progress |
| `/v1/dashboard/job-stats` | GET | Get job statistics |

## Dependency Injection: ComponentRegistry

The application uses a `ComponentRegistry` pattern (`src/app.rs`) for centralised dependency injection. All shared infrastructure is constructed once at startup and wrapped in `Arc` for thread-safe sharing across Axum handlers and background daemons.

```
ComponentRegistry
  +-- config: Arc<Config>
  +-- telemetry: Telemetry
  +-- scheduler: Scheduler
  +-- news_creator_client: Arc<NewsCreatorClient>
  +-- subworker_client: Arc<SubworkerClient>
  +-- recap_dao: Arc<dyn RecapDao>
  +-- recap_pool: sqlx::PgPool
  +-- notification_relay: Option<Arc<NotificationRelay>>  # None only when explicitly disabled
  +-- pki: Option<crate::pki::Handle>                      # None when PKI_ENROLLMENT=disabled
  +-- themes_runner: Option<Arc<dyn ThemesJobRunner>>      # None when RECAP_THEMES_ENABLED=false
  +-- themes_run_in_flight: Arc<Mutex<Option<Uuid>>>
```

`AppState` wraps `Arc<ComponentRegistry>` and is passed as Axum `State` to all route handlers. The `build_router()` function wires `AppState` into the Axum `Router`.

Key construction flow in `ComponentRegistry::build()`:

1. Parse `Config` from environment variables.
2. Initialise `Telemetry` (Prometheus + optional OTLP).
3. Build HTTP clients (`NewsCreatorClient`, `SubworkerClient`).
4. Create `PgPool` for `recap-db` and wrap it in `RecapDaoImpl` (the unified DAO implementation).
5. Initialise `ClassificationJobQueue` (persistent queue with retry).
6. Build `PipelineOrchestrator` with all stage implementations.
7. Build `MorningPipeline`, `Scheduler`, and (when `RECAP_THEMES_ENABLED=true`) `ThemesRunner`.

## Module Architecture

### Core Modules

| Module | Description |
|--------|-------------|
| `queue/` | Classification job queue with persistent storage, retry logic, and worker pool |
| `replay/` | Pipeline replay functionality |
| `classifier/` | Graph-based classification workflow |
| `analysis/` | Analysis module |
| `language_detection/` | Language detection using lingua (English/Japanese) |
| `pipeline/executor.rs` | Resume-capable stage execution |
| `pipeline/embedding.rs` | Embedding service integration |
| `pipeline/minhash.rs` | MinHash-based similarity detection |
| `pipeline/graph_override.rs` | Dynamic graph override settings |
| `pipeline/themes/` | Theme-page pipeline (reading sources, clustering, centroid continuation, generation, verification, versioning, and event publishing) |
| `pipeline/genre_canonical.rs` | Canonical genre name resolution |
| `pipeline/genre_keywords.rs` | Genre keyword definitions and scoring |
| `pipeline/tag_signal.rs` | Tag signal extraction from articles |
| `pipeline/select/` | Sub-modules: clustering, filtering, scoring, thresholds, trimming |
| `pipeline/genre_refine/` | Sub-modules: cache, config, engine, scoring, strategy, tag_profile |

### Evaluation Module (`evaluation/`)

| File | Description |
|------|-------------|
| `genre.rs` | Genre classification evaluation |
| `golden.rs` | Golden dataset management |
| `metrics.rs` | Evaluation metrics calculation |
| `rouge.rs` | ROUGE score computation |

## Pipeline Flow

The 3-Day Recap Pipeline (`src/pipeline.rs`) follows these stages. For detailed stage transitions, payload schemas, and dispatch flowcharts, see [recap-worker/PIPELINE_FLOW.md](../../recap-worker/PIPELINE_FLOW.md).

```mermaid
flowchart TB
    Start([Job Triggered<br/>Scheduler/Manual]) --> Init[Pipeline Initialization]

    Init --> GraphRefresh{Graph Pre-Refresh<br/>Enabled?}
    GraphRefresh -->|Yes| RefreshGraph[Refresh Graph via<br/>recap-subworker]
    GraphRefresh -->|No| LoadConfig
    RefreshGraph --> LoadConfig[Load Graph Override Settings<br/>from recap_worker_config]

    LoadConfig --> Fetch[Fetch Stage<br/>AltBackendFetchStage]

    Fetch --> FetchDetails[Fetch Articles<br/>- Paginated from alt-backend<br/>- Optional tag enrichment<br/>- Backup raw HTML to DB]

    FetchDetails --> Preprocess[Preprocess Stage<br/>TextPreprocessStage]

    Preprocess --> PreprocessDetails["Preprocess Articles<br/>HTML cleaning (ammonia)<br/>Language detection (whatlang)<br/>Tokenization (Lindera)<br/>Tag signal extraction"]

    PreprocessDetails --> Dedup[Dedup Stage<br/>HashDedupStage]

    Dedup --> DedupDetails["Deduplicate Articles<br/>XXH3 hashing<br/>Sentence-level similarity"]

    DedupDetails --> Genre[Genre Stage<br/>TwoStageGenreStage]

    Genre --> RemoteCoarse["Remote Coarse Pass<br/>(Call recap-subworker /v1/classify/coarse)"]

    RemoteCoarse --> RefineCheck{Refine<br/>Needed?}
    RefineCheck -->|Yes| LocalRefine["Local Graph Refine<br/>(Label Propagation)"]
    RefineCheck -->|No| Select
    LocalRefine --> Select

    Select --> SelectDetails["Select Stage<br/>Trim max 20 per genre<br/>Ensure min documents"]

    SelectDetails --> Evidence[Evidence Stage<br/>EvidenceBundle]

    Evidence --> Dispatch[Dispatch Stage<br/>MlLlmDispatchStage]

    Dispatch --> Phase1["Phase 1: Parallel Clustering<br/>(Call recap-subworker /v1/runs)"]

    Phase1 --> Phase2["Phase 2: Batch Summary<br/>(Call news-creator /v1/summary/generate/batch)"]

    Phase2 --> Persist

    Persist --> PersistStage[Persist Stage<br/>FinalSectionPersistStage]

    PersistStage --> End([Pipeline Complete])

    style Start fill:#e1f5ff
    style End fill:#d4edda
    style Genre fill:#fff3cd
    style RemoteCoarse fill:#fff3cd
    style LocalRefine fill:#fff3cd
    style Dispatch fill:#f8d7da
    style Phase1 fill:#f8d7da
    style Phase2 fill:#f8d7da
```

### 1. Fetch (`fetch.rs`)
*   Pulls articles from `alt-backend` / `alt-data-hub` for the configured job window (`3` days for the 3-day recap).
*   Optionally enriches with tags from `tag-generator`.
*   Persists raw HTML/metadata to `recap_job_articles`.

### 2. Preprocess (`preprocess.rs`)
*   Cleans HTML (`ammonia`, `html2text`).
*   Normalizes Unicode (`nfkc`).
*   Tokenizes (Lindera IPADIC) and extracts tag signals.
*   Executed in parallel using `rayon`.

### 3. Dedup (`dedup.rs`)
*   Filters near-duplicates using XXH3 hashing and sentence-level comparison.
*   Identifies a representative article for each duplicate group.

### 4. Genre Assignment (`genre.rs`, `genre_remote.rs`)
The genre classification is a hybrid **Remote + Local** process:

1.  **Remote Coarse (`RemoteGenreStage`)**: Sends article text batches to `recap-subworker` (`/v1/classify/coarse`). The subworker uses a GPU-accelerated embedding model and a Logistic Regression classifier to return genre probabilities.
2.  **Local Refine (Optional)**: If the primary genre's confidence is below `GENRE_CLASSIFIER_THRESHOLD`, the worker runs a local Graph Label Propagation using the cached `tag_label_graph` to rescue the article based on its tags.

### 5. Selection (`select.rs`)
*   Trims articles per genre to meet the target count (default ~20).
*   Ensures minimum document counts per genre.
*   Can use `embedding.rs` (if enabled) for coherence filtering.

### 6. Evidence Assembly (`evidence.rs`)
*   Bundles selected articles into an `EvidenceBundle`.
*   Constructs the payload for clustering.

### 7. Dispatch (`dispatch.rs`)
*   **Clustering** (`dispatch/clustering.rs`): Sends the `EvidenceBundle` to `recap-subworker` (`/v1/runs`). The subworker performs HDBSCAN/K-Means clustering and returns sorted clusters with representatives. Uses idempotency keys for deduplication and supports configurable timeouts (`RECAP_CLUSTERING_GENRE_TIMEOUT_SECS`, `RECAP_CLUSTERING_STUCK_THRESHOLD_SECS`).
*   **Summarization** (`dispatch/summarization.rs`): Sends cluster data to `news-creator` via batch API (`/v1/summary/generate/batch`). Multiple genres are batched into a single HTTP call for efficiency. Falls back to per-genre sequential calls (`/v1/summary/generate`) if needed.

### 8. Persist (`persist.rs`)
*   Saves the final `Recap` and `RecapGenre` results to `recap_db`.
*   Stores cluster evidence in `recap_cluster_evidence` for transparency.

### Theme Pages (`pipeline/themes/`)
The Theme Pages pipeline (`pipeline.rs`, parameters `params.rs` version `themes-v0.1`) builds and versions per-user theme pages from read articles on a daily UTC schedule (`spawn_themes_batch_daemon` in `scheduler/daemon.rs`, with startup catch-up and bounded retries) or on manual trigger (`POST /v1/generate/themes`):

1.  **Pending Publication Retry**: Queries `read_theme_version_publications` for any theme version missing a publication record and emits `reading.theme_version_created.v1` to `knowledge-sovereign`.
2.  **Reading Source & Body Preparation**: Lists the owner's read articles in `(UNIX_EPOCH, run_time]` from `knowledge-sovereign`, fetches article bodies from `alt-data-hub`, cleans HTML, and clips titles (`MAX_TITLE_CHARS=120`) and ledes (`MAX_LEDE_CHARS=400`). Runs with fewer than `min_theme_articles` (`3`) sources or prepared articles complete early.
3.  **Embedding & Clustering**: Resolves `bge-m3` (`1024`-dim) embeddings via `embed_cache` and `recap-subworker`, then clusters stories via `recap-subworker` (`threshold=0.65`, `linkage="average"`, `time_decay_per_day=0.0`, `min_cluster_size=3`).
4.  **Continuation Matching & Selection**: Matches eligible clusters (`>= 3` articles) 1-to-1 against the user's latest theme centroids (`cosine_similarity >= 0.80`), skips unchanged `membership_hash` themes, queries `read_theme_generation_attempts` for prior failed attempt counts per `(theme_id, membership_hash)`, sorts candidates by `(prior_attempts ASC, member_count DESC, theme_id ASC)` so themes with earlier failed attempts for the same membership follow fresh ones, caps at `max_generations_per_run` (`5`, deferring extras), and selects up to `max_items_per_generation` (`8`) articles per theme (prioritizing newly added articles).
5.  **Generation, Verification & Versioning**: Generates structured theme bodies (`key_points`, `timeline`, `what_changed`, `open_questions`) via `news-creator`, verifies claims via `recap-subworker` (`tau_a=0.55`) with one failure-note retry, appends an immutable version to `read_themes` / `read_theme_versions`, and records successful event emission in `read_theme_version_publications`.
6.  **Error Handling**:
    *   **Run-level failures** (finish `read_theme_runs` as `failed` with partial counters and truncated `error_message`; retried by the daemon up to `RECAP_THEMES_MAX_ATTEMPTS`, except `recap-subworker` authentication errors which abort retries): nil owner IDs, `read_theme_*` DB query/insert/update errors, `knowledge-sovereign` source listing errors, `alt-data-hub` batch article fetch errors, embedding or `recap-subworker` clustering errors, `news-creator` `generate_theme` transport/HTTP errors (`Err`), and `recap-subworker` `verify_card` HTTP/auth errors (`Err`).
    *   **Per-theme skips** (record an insert-only row in `read_theme_generation_attempts`, increment the run counter, and continue): `news-creator` generation rejection (`ThemeGenerateOutcome::Rejected`, logged as `generation_rejected`) on either initial generation or regeneration, and all `key_points` failing sentence verification (logged as `verification_dropped`). Event-publication failures to `knowledge-sovereign` increment `publish_failures` and leave the persisted version unpublished for retry on the next run.
7.  **Completion Log**: On completion, `ThemesRunner::run_themes` logs `themes_run_finished` with `run_id`, `user_id`, `source_count`, `articles_with_body`, `missing_bodies`, `empty_bodies`, `clusters_eligible`, `themes_unchanged`, `versions_created`, `versions_deferred`, `generation_rejected`, `verification_dropped`, `publish_failures`, `embed_cache_hits`, and `embed_cache_misses`.

## Pipeline Resume Support

The pipeline supports resume capability for fault tolerance:

*   **Stage State Persistence**: Stage execution state is persisted to the `recap_stage_state` table.
*   **Lightweight Checkpoints**: The fetch stage uses lightweight checkpoints to track progress.
*   **Automatic Resume**: On restart, the pipeline automatically resumes from the last successful stage.
*   **Missed or Failed 3-Day Recap**: `spawn_jst_batch_daemon` runs at 02:00 JST on the same `run_daily_batch_daemon` as Topic Cards and Theme Pages. Once an interrupted job has been resumed, and if `GET /v1/recaps/3days` still has nothing newer than the latest 02:00 JST, it waits 15 minutes and runs the recap. A failed run is tried up to 3 times, 15 minutes apart. An authentication error and a window without articles are not tried again.

## Data Flow Overview

```mermaid
flowchart LR
    AltBackend[alt-backend<br/>Articles] --> Fetch[Fetch]
    TagGen[tag-generator<br/>Optional] --> Fetch

    Fetch --> Preprocess[Preprocess]
    Preprocess --> Dedup[Dedup]
    Dedup --> Genre[Genre]

    Genre --> Select[Select]
    Select --> Evidence[Evidence]

    Evidence --> SubCluster[recap-subworker<br/>/v1/runs<br/>Clustering]

    Genre -- /v1/classify/coarse --> SubClassify[recap-subworker<br/>Classification]

    SubCluster -- Cluster Results --> Dispatch[Dispatch]
    Dispatch --> NewsCreator[news-creator<br/>/v1/summary/generate/batch]

    NewsCreator --> Persist[Persist]

    Persist --> RecapDB[(recap-db<br/>PostgreSQL)]

    GraphCache[tag_label_graph<br/>Cache] --> Genre
    Config[recap_worker_config<br/>Overrides] --> Genre

    style AltBackend fill:#e1f5ff
    style TagGen fill:#e1f5ff
    style SubCluster fill:#f8d7da
    style SubClassify fill:#f8d7da
    style NewsCreator fill:#f8d7da
    style RecapDB fill:#d4edda
    style GraphCache fill:#fff3cd
    style Config fill:#fff3cd
```

## Configuration & Tuning

Configuration is handled via `src/config.rs` (env vars) and dynamic DB overrides.

### Key Environment Variables

#### Core Settings
*   `RECAP_3DAYS_WINDOW_DAYS`: Number of days to include in the 3-day recap (default 3). Also used by `BatchDaemon` as the window for the automated 3-day pipeline run.
*   `RECAP_GENRES`: Comma-separated list of genre slugs to process (default: 30 genres including `ai_data`, `climate_environment`, `consumer_products`, `consumer_tech`, `culture_arts`, `cybersecurity`, `diplomacy_security`, `economics_macro`, `education`, `energy_transition`, `film_tv`, `food_cuisine`, `games_esports`, `health_medicine`, `home_living`, `industry_logistics`, `internet_platforms`, `labor_workplace`, `law_crime`, `life_science`, `markets_finance`, `mobility_automotive`, `music_audio`, `politics_government`, `society_demographics`, `software_dev`, `space_astronomy`, `sports`, `startups_innovation`, `travel_places`). If empty at startup, the batch daemon is skipped.
*   `RECAP_GENRE_MODEL_THRESHOLD`: Confidence threshold for local genre classification (default: 0.5 via config, 0.75 in classifier).
*   `RECAP_GENRE_REFINE_ENABLED`: Enable/disable local graph refinement (default: false).
*   `RECAP_GENRE_REFINE_REQUIRE_TAGS`: Require tag data for refinement (default: true).
*   `RECAP_GENRE_REFINE_ROLLOUT_PERCENT`: Gradual rollout control for refinement (default: 100).
*   `RECAP_MIN_DOCUMENTS_PER_GENRE`: Minimum articles required to cluster a genre (default: 3). With fewer, or when clustering finds only noise, the worker sends the opening sentences of the articles as one cluster and stores that cluster itself.

#### Database & Connection Pool
*   `RECAP_DB_DSN`: PostgreSQL connection string. Compose passes it by name when `.env` sets it; otherwise it is built from `RECAP_DB_HOST`, `RECAP_DB_PORT`, `RECAP_DB_USER`, `RECAP_DB_PASSWORD_FILE`, `RECAP_DB_NAME`.
*   `RECAP_DB_MAX_CONNECTIONS`: Max connections in pool (default 50; sized for multi-worker scaling within DB limit).
*   `RECAP_DB_MIN_CONNECTIONS`: Min idle connections in pool (default 5).
*   `RECAP_DB_ACQUIRE_TIMEOUT_SECS`: Connection acquire timeout (default 60s).
*   `RECAP_DB_IDLE_TIMEOUT_SECS`: Max connection idle time before recycling (default 600s).
*   `RECAP_DB_MAX_LIFETIME_SECS`: Max connection lifetime before recycling (default 1800s).

#### External Services & Client Timeouts
*   `NEWS_CREATOR_BASE_URL`: Base URL for news-creator LLM summarizer (`https://news-creator:9443` in Compose via mTLS).
*   `SUBWORKER_BASE_URL`: Base URL for recap-subworker clustering service (`https://recap-subworker:9443` in Compose via mTLS).
*   `ALT_BACKEND_MTLS_URL`: Base URL for article reads (`https://alt-data-hub:9443` in Compose; reads moved to `alt-data-hub` via ADR-000954).
*   `TAG_GENERATOR_MTLS_URL`: Base URL for tag generator (`https://tag-generator:9443` in Compose).
*   `ALT_BACKEND_BASE_URL`: Base URL for plaintext fallback / legacy endpoint.
*   `ALT_BACKEND_CONNECT_TIMEOUT_MS`: Connection timeout for alt-backend / datahub calls (default: 3000ms).
*   `ALT_BACKEND_READ_TIMEOUT_MS`: Read timeout for article fetch calls (default: 20000ms).
*   `ALT_BACKEND_TOTAL_TIMEOUT_MS`: Total timeout for article fetch calls (default: 30000ms).
*   `TAG_GENERATOR_BASE_URL`: Base URL for tag-generator service (`http://tag-generator:9400`).
*   `TAG_GENERATOR_CONNECT_TIMEOUT_MS`: Connect timeout for tag-generator (default: 3000ms).
*   `TAG_GENERATOR_TOTAL_TIMEOUT_MS`: Total timeout for tag-generator (default: 30000ms).
*   `TAG_GENERATOR_ENABLED`: Enable/disable tag-generator calls (default: true).
*   `RECAP_SUBWORKER_COARSE_CLASSIFY_TIMEOUT_SECS`: Per-call timeout for `POST /v1/classify/coarse` (default: 30s; bounds single slow calls before per-article fallback).

#### LLM Configuration
*   `LLM_MAX_CONCURRENCY`: Max concurrent clustering jobs (default: 1; summary generation is sequential).
*   `LLM_PROMPT_VERSION`: Prompt blueprint version sent to news-creator (default: `recap-ja-v2`).
*   `LLM_SUMMARY_TIMEOUT_SECS`: Timeout for a single genre's summary generation (default: 900s in Compose `compose/recap.yaml`, 600s in code `config.rs`; increased for hierarchical Map-Reduce).
*   `RECAP_BATCH_SUMMARY_CHUNK_SIZE`: Number of summary requests per batch call (default: 3; reduced from 25→10→3 to avoid batch HTTP timeouts).
*   `RECAP_EVIDENCE_MAX_ARTICLES_PER_GENRE`: Most articles of one genre that feed its summary (default: 10; `0` is rejected at startup; `other` never takes more than 5).
*   `RECAP_MAX_DEGRADED_GENRE_RATIO`: Maximum tolerated ratio of failed genres before marking the job `failed` instead of `completed` (default: 0.5).

#### HTTP Retry & Backpressure
*   `HTTP_MAX_RETRIES`: Max retry attempts for HTTP client calls (default: 3).
*   `HTTP_BACKOFF_BASE_MS`: Initial exponential backoff delay in ms (default: 250ms).
*   `HTTP_BACKOFF_CAP_MS`: Upper bound on backoff delay in ms (default: 10000ms).

#### Knowledge Sovereign Event Emit
*   `RECAP_KNOWLEDGE_EMIT`: Emits `recap.topic_snapshotted.v1` into `knowledge-sovereign` upon reaching the persist stage (default: enabled in Compose). Emits under **warn-and-continue** semantics ([[000905]]) so failure to notify does not fail the recap job.
*   `RECAP_KNOWLEDGE_SOVEREIGN_URL`: Endpoint for event emission (`https://knowledge-sovereign:9443`, mTLS peer identity; no caller Bearer token).
*   `RECAP_KNOWLEDGE_OWNER_USER_ID` / `RECAP_KNOWLEDGE_OWNER_TENANT_ID`: User/tenant identification for event owner.

#### Classification Queue
*   `CLASSIFICATION_QUEUE_CONCURRENCY`: Number of concurrent classification workers (default: 8).
*   `CLASSIFICATION_QUEUE_CHUNK_SIZE`: Chunk size for classification batches.
*   `CLASSIFICATION_QUEUE_MAX_RETRIES`: Maximum retry attempts (default: 3).
*   `CLASSIFICATION_QUEUE_RETRY_DELAY_MS`: Delay between retries in milliseconds (default: 5000).

#### Job Management
*   `RECAP_JOB_RETENTION_DAYS`: Number of days to retain job data (default: 14).

#### Notification Outbox Relay
*   `RECAP_NOTIFICATION_RELAY_ENABLED`: Enables the relay that forwards `notification_outbox` rows to `alt-data-hub` over mTLS (default: enabled — the relay runs unless this is explicitly set to a false-like value; an unparseable value fails startup rather than silently defaulting). When off, startup logs `notification_outbox_relay_disabled` and the outbox accumulates unforwarded rows. Exposes `notification_outbox_oldest_pending_age_seconds` and `notification_outbox_last_tick_timestamp_seconds` (stamped only after a successful tick) Prometheus gauges to distinguish a disabled relay from a wedged one.

#### Classification Evaluation
*   `RECAP_CLASSIFICATION_EVAL_ENABLED`: Enable classification evaluation (default: true).
*   `RECAP_CLASSIFICATION_EVAL_USE_BOOTSTRAP`: Use bootstrap sampling for evaluation (default: true).
*   `RECAP_CLASSIFICATION_EVAL_N_BOOTSTRAP`: Number of bootstrap iterations (default: 200).
*   `RECAP_CLASSIFICATION_EVAL_USE_CV`: Use cross-validation (default: false).

#### Clustering Timeouts
*   `RECAP_CLUSTERING_GENRE_TIMEOUT_SECS`: Timeout per genre clustering (default: 1500).
*   `RECAP_CLUSTERING_JOB_TIMEOUT_SECS`: Total job timeout (default: 1800).
*   `RECAP_CLUSTERING_MIN_SUCCESS_GENRES`: Minimum genres required for success (default: 1).
*   `RECAP_CLUSTERING_STUCK_THRESHOLD_SECS`: Threshold to detect stuck jobs (default: 600).

#### Language-specific Model Weights
*   `RECAP_GENRE_MODEL_WEIGHTS_JA`: Path to Japanese genre model weights.
*   `RECAP_GENRE_MODEL_WEIGHTS_EN`: Path to English genre model weights.

#### Language Detection
*   `RECAP_LANG_DETECT_MIN_CHARS`: Minimum characters for detection (default: 50).
*   `RECAP_LANG_DETECT_MIN_CONFIDENCE`: Minimum confidence threshold (default: 0.65).

#### Theme Pages
*   `RECAP_THEMES_ENABLED`: Required strict boolean (`true` or `false`; defaults to `true` in `compose/recap.yaml`). When `true`, requires `RECAP_KNOWLEDGE_EMIT=true` with valid `RECAP_KNOWLEDGE_OWNER_USER_ID`, `RECAP_KNOWLEDGE_OWNER_TENANT_ID`, and `RECAP_KNOWLEDGE_SOVEREIGN_URL`.
*   `RECAP_THEMES_UTC_TIME`: Daily UTC schedule time in `HH:MM` format (default: `19:00`).
*   `RECAP_THEMES_RETRY_DELAY_MINUTES`: Delay in minutes between failed run retries and for the startup catch-up grace period (`1..=180`, default: `15`).
*   `RECAP_THEMES_MAX_ATTEMPTS`: Maximum attempts per scheduled or catch-up theme run (`1..=5`, default: `3`).
*   `RECAP_THEMES_CATCHUP`: Startup catch-up mode (`enabled` or `disabled`, default: `enabled`); runs a catch-up pass after the grace delay when `read_theme_runs` has no completed run since the latest scheduled UTC slot.

### Graph & Learning
*   **Tag Label Graph**: Cached locally for `TAG_LABEL_GRAPH_TTL_SECONDS`. Loaded from `tag_label_graph` table.
*   **Graph Overrides**: Dynamic thresholds and weights can be loaded from `recap_worker_config` table at runtime.
*   **Refresh**: The pipeline can trigger a graph refresh on `recap-subworker` before execution (`RECAP_PRE_REFRESH_GRAPH_ENABLED`).

## DAO Architecture

The store layer uses a modular trait-based DAO architecture:

### Traits
| Trait | Description |
|-------|-------------|
| `ArticleDao` | Article storage and retrieval |
| `ConfigDao` | Configuration management |
| `EvaluationDao` | Evaluation data access |
| `GenreLearningDao` | Genre learning results |
| `JobDao` | Job management |
| `JobStatusDao` | Job status tracking |
| `MetricsDao` | Metrics persistence |
| `MorningDao` | Morning pipeline data |
| `OutputDao` | Output storage |
| `StageDao` | Stage state persistence |
| `SubworkerDao` | Subworker communication |
| `ThemesPipelineDao` (`ThemesDaoOps`) | Theme-page runs, append-only versions, publication ledger, and generation attempt counts (`read_theme_*` tables) |

### Implementation
*   **`UnifiedDao`** (`RecapDaoImpl`): Unified implementation of all DAO traits, backed by a single `PgPool`.
*   **Backward Compatibility**: `RecapDao` super-trait remains available via compat module (`store/dao/compat.rs`) for code that needs access to all DAO capabilities through a single trait object.
*   **Mock**: `MockRecapDao` (`store/dao/mock.rs`) implements all traits for unit testing without a database.

## Development & Testing

### Commands
```bash
# Run Unit Tests
cargo -C recap-worker test

# Check Health
curl http://localhost:9005/health/ready
```

### Replay Tools
*   **`replay_genre_pipeline`**: A binary (`src/bin/replay_genre_pipeline.rs`) allowed to re-run the genre assignment stage using local datasets or DB data.
    ```bash
    cargo run --bin replay_genre_pipeline -- --dataset path/to/dataset.json --dsn $RECAP_DB_DSN
    ```

## Database Interaction
`recap-worker` relies on `recap-db` (Postgres).
*   **Migrations**: Managed in `recap-migration-atlas`.
*   **Key Tables**:
    *   `recap_jobs`: Job status and metadata.
    *   `recap_job_articles`: Raw article backup.
    *   `recap_outputs` / `recap_sections`: Final recap content and the per-genre LLM response-id pointer.
    *   `recap_cluster_evidence`: Articles used for each cluster.
    *   `recap_worker_config`: Dynamic configuration store.
    *   `recap_stage_state`: Pipeline stage state for resume support.
    *   `classification_job_queue`: Persistent classification chunk queue with retry/reclaim, backing `ClassificationJobQueue`.
    *   `read_theme_runs` / `read_themes` / `read_theme_versions` / `read_theme_version_publications` / `read_theme_generation_attempts`: Theme-page run ledger, theme identities, append-only versioned pages, event-publication ledger, and failed generation/verification attempts.
    *   `morning_letters` / `morning_letter_sources` / `morning_article_groups`: Morning Letter generations, their cited sources, and overnight article dedup groups.
    *   `notification_outbox`: Transactional outbox for push notifications, relayed to `alt-data-hub` (see Configuration below).

## Known failure patterns

- Cascading OOM across recap-worker / recap-db / recap-subworker halted 3-day generation for ~2h → undersized `mem_limit` plus glibc malloc fragmentation around libtorch; jemalloc as global allocator is mandatory and limits must be sized from measured peaks → PM-2026-001, [[000547]].
- Empty recap persisted as a successful job → `Ok(_)` treated as success without inspecting the result payload; job outcome must check `PersistResult` contents (e.g. `genres_stored`) via the `JobOutcome` enum → [[000149]], [[000547]].
- Genres collapsed into 2 buckets for 2 days while jobs stayed `completed` → rust-bert model cache was moved to an unpopulated host bind mount and embedder init failure degraded silently to keyword-only; `RECAP_WORKER_EMBEDDING_REQUIRED=true` now bails at startup, cache is populated via alt-deploy → PM-2026-038, [[runbooks/3days-recap-artefact-recovery]].
- `CertificateExpired` on outbound mTLS after cert rotation → reqwest baked the client cert in memory at startup; certs must be re-resolved per connection (certReloader semantics) → PM-2026-032.
- `classification returned 0 results` accumulating for ~5 days → `https_only(true)` refused the plain-HTTP recap-subworker before sending; outbound `MTLS_ENFORCE` and callee server-side TLS must change as a symmetric pair — assert URL schemes at startup → PM-2026-033.
- 3-day recap 404 for 4 consecutive days → mTLS listener :9443 served Connect-RPC only and the REST route was never registered after cutover; the root cause sat in `recap_job_status_history.reason` the whole time — start investigations from DB state tables, not logs → PM-2026-031.
- Retryable upstream errors (429) never retried → `anyhow::bail!` stringified errors so `downcast_ref`-based retry classification lost the status code; propagate typed errors (thiserror) that preserve it → [[000390]].
- Dashboard showed a permanent recap backlog → morning-update leaked ~48 `pending` rows/day into `recap_jobs`; high-frequency background jobs need their own terminal status (`morning_completed`) → [[000897]].
- Embedding init failure invisible for 3 days → `EmbeddingService::new().ok()` swallowed the error, leaving only a one-line "unavailable"; never `.ok()` infrastructure init, and log successful init at INFO too → PM-2026-014, [[000611]].
- **Citation grounding failures**: citations dropped or hallucinatory URLs produced → citation reconciler guards against raw text matches, enforces UUID validation, and allows joined/concurrent UUID + host resolution; paired with news-creator sanitizer UUID enforcement and subworker bge-m3 embed timeout 120s with exponential backoff retries → [[000899]].

## Dependencies

Key dependencies (Rust Edition 2024):

| Crate | Version | Purpose |
|-------|---------|---------|
| `axum` | 0.8 | HTTP control plane |
| `rust-bert` | 0.23.0 | Sentence embeddings (`SentenceEmbeddingsBuilder::local` only, all-MiniLM-L12-v2 weights baked into the image; `::remote` is deliberately unused) |
| `lingua` | 1.8 | Language detection (English/Japanese) |
| `lindera` | 0.21 | Japanese tokenization |
| `ndarray` | 0.17 | Numerical arrays |
| `petgraph` | 0.8 | Graph data structures |
| `sprs` | 0.11 | Sparse matrices |
| `sqlx` | 0.9 | Async PostgreSQL access |
| `reqwest` | 0.13 | HTTP client (JSON, gzip, HTTP/2, rustls) |
| `tokenizers` | 0.23 | Tokenizer for token counting |
| `tikv-jemallocator` | 0.7 | Global allocator (mandatory — avoids glibc malloc fragmentation around libtorch, PM-2026-001) |
