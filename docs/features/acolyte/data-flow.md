---
title: Data Flow
date: 2026-04-11
tags:
  - acolyte
  - pipeline
  - data-flow
---

# Data Flow

This document traces how data moves through Acolyte: from report creation, through the LangGraph pipeline, to version persistence.

## Pipeline Nodes

The pipeline always runs the full chain: the article-text source (alt-data-hub), the relevance scorer (news-creator `POST /v1/rerank`) and the writer's claim plans are required, and the service refuses to start without them.

`reset_failure_state` → planner → gatherer → curator → relevance_guard → hydrator → hydration_guard → compressor → quote_selector → quote_guard → fact_normalizer → section_planner → writer → critic → finalize_guard → finalizer

| Node | Input | Output | LLM Call | Purpose |
|------|-------|--------|----------|---------|
| **Planner** | brief/scope | sections[] | Yes | Generate search queries for the fixed section skeleton |
| **Gatherer** | scope | evidence[] | No | Retrieve articles from search-indexer inside the request's time window; each item keeps the search snippet |
| **Curator** | evidence[] | curated[] | No | Score title + snippet with the cross-encoder, drop candidates under the floor, pick up to N per section |
| **relevance_guard** | curated[] | failure_code | No | Ends the run when too few articles are relevant |
| **Hydrator** | curated[] | hydrated_evidence | No | Fetch full article text from alt-data-hub for curated items |
| **hydration_guard** | hydrated_evidence | failure_code | No | Ends the run when no article text could be read |
| **Compressor** | hydrated_evidence | compressed_evidence | No | Clean and truncate bodies to fit context window limits |
| **QuoteSelector** | compressed_evidence | selected_quotes[] | Yes* | Extract relevant quotes from each article (heuristic first, LLM when it finds none) |
| **quote_guard** | selected_quotes[] | failure_code | No | Ends the run when no quote survived cleaning |
| **FactNormalizer** | selected_quotes[] | extracted_facts[] | Yes* | Normalize quotes into atomic facts with citations |
| **SectionPlanner** | sections, facts | claim_plans | Yes | Plan claims per section; each claim is an evidence bundle, conclusions synthesise two or more accepted findings |
| **Writer** | claim_plans | sections | Yes | One paragraph per claim; analysis and conclusion paragraphs need a visible `[Sn]` marker; the summary is written last |
| **Critic** | sections | critique | Yes (verdict is record-only) | Drops duplicate claims, sends a paragraph back at most once, applies the content gate |
| **finalize_guard** | state | failure_code | No | Aborts instead of persisting a hollow version |
| **Finalizer** | all | DB write | No | Persist version to PostgreSQL |

*QuoteSelector and FactNormalizer use incremental self-loop when checkpointing is enabled.

## Run failure codes

A run that ends without a version is recorded with a `failure_code` (`GetRunStatus`).

| Code | Meaning | Does a retry help? |
|------|---------|--------------------|
| `no_evidence` | The search failed or found no article, or nothing was curated | Only if the cause is transient (search-indexer); trips the 10-minute circuit breaker |
| `insufficient_evidence` | Fewer than `MIN_RELEVANT_EVIDENCE` articles cleared `RERANK_SCORE_FLOOR`; nothing was read or written | Rarely: the request and the corpus decide it. Trips the circuit breaker; widen the request or the window instead |
| `rerank_failed` | news-creator `/v1/rerank` errored, or checkpointed evidence has no snippets (start a new run) | Yes once news-creator is back; not in the breaker set |
| `evidence_hydrate_failed` | alt-data-hub returned the text of none of the curated articles | Yes once alt-data-hub (or the peer certificate) is fixed; not in the breaker set |
| `no_content` | Quote selection left no usable quote, or the article pipeline produced no groundable content | Rarely: the articles have no usable text. Trips the circuit breaker |
| `quality_gate_failed` | The critic's content gate found an empty section (empty, refusal or malformed output) or an analysis/conclusion without a citation | Yes, the writer is stochastic; not in the breaker set |
| `pipeline_error` | A node recorded an error without a more specific code | Trips the circuit breaker |
| `pipeline_crashed` | An exception escaped the graph | Depends on the log; not in the breaker set |
| `orphaned_after_restart` | The process restarted while the run was in flight | Yes |
| `resume_cancelled` | An operator stopped `scripts/resume_run.py` (Ctrl-C, kill or a closed terminal) before the run finished | Yes: resume it again or start a new run |

`StartReportRun` refuses (`failed_precondition`) a report whose stored `time_range` is not a bounded ISO 8601 duration; `CreateReport` rejects such a value, so this only concerns rows written before the check.

## Section rerun

`RerunSection` writes one section again through the pipeline's own paragraph writer, from the claims and sources of the report's latest successful run. It needs checkpointing (`CHECKPOINT_ENABLED=true`), because the run's final state is read from its checkpoint thread. It is refused with `failed_precondition` when:

- a generation run is in progress for the report
- checkpointing is disabled ("Checkpointing is disabled, so no run state is kept to regenerate a section from")
- the report has no successful run ("has no successful run to regenerate a section from")
- no checkpoint of that run remains ("No checkpoint of run ... is available to regenerate a section from") or the section was not in that run's outline
- the regenerated text fails the content gate: empty, refusal, or no citation marker ("Section '...' was not regenerated: ..."); nothing is persisted

## Report Generation Lifecycle

```mermaid
sequenceDiagram
  participant User
  participant Handler as Connect Handler
  participant UC as StartRunUsecase
  participant JobQ as JobQueue
  participant Worker as Pipeline Worker
  participant Graph as LangGraph
  participant DB as acolyte-db

  User->>Handler: CreateReport(title, scope)
  Handler->>DB: INSERT reports
  Handler-->>User: report_id

  User->>Handler: StartReportRun(report_id)
  Handler->>UC: execute()
  UC->>DB: INSERT report_runs (pending)
  UC->>DB: INSERT report_jobs (pending)
  UC-->>User: run_id

  Note over Worker: Background job loop
  Worker->>JobQ: claim_job() [FOR UPDATE SKIP LOCKED]
  JobQ->>DB: UPDATE job_status = 'claimed'
  Worker->>Graph: invoke(state)

  loop Each node
    Graph->>Graph: Execute node
    Note over Graph: Checkpoint at super-step boundary
  end

  Graph->>DB: Finalizer: INSERT report_versions, section_versions
  Graph->>DB: UPDATE reports.current_version
  Worker->>DB: UPDATE run_status = 'succeeded'
```

## Revision Loop

The Critic node can return `verdict: "revise"` with failure mode analysis. When this happens:

1. The `revision_count` in state is incremented
2. The pipeline loops back to Writer
3. Writer receives `critique` from state and incorporates feedback
4. **Important:** SectionPlanner is NOT re-run; `claim_plans` persist in state

The critic first removes claims whose sentences duplicate another claim's (once dropped they are not written again) and sends a paragraph back to the writer at most once. The revision loop has a maximum of `MAX_REVISIONS` iterations; after that the pipeline accepts what exists, and `finalize_guard` still refuses to persist a version the content gate rejected.

## Checkpoint Mechanics

When `CHECKPOINT_ENABLED=true` and a `PostgresSaver` checkpointer is provided:

### Super-Step Boundaries

LangGraph saves state at each node boundary:

```
planner → [checkpoint] → gatherer → [checkpoint] → curator → [checkpoint] →
relevance_guard → [checkpoint] → hydrator → [checkpoint] → hydration_guard → [checkpoint] →
compressor → [checkpoint] → quote_selector → [checkpoint] → quote_guard → [checkpoint] →
fact_normalizer → [checkpoint] →
section_planner → [checkpoint] → writer → [checkpoint] →
critic → [checkpoint] → finalizer → [checkpoint] → END
```

### Incremental Self-Loop

QuoteSelector and FactNormalizer support incremental processing when checkpointing is enabled:

```
quote_selector(article_1) → [checkpoint] →
quote_selector(article_2) → [checkpoint] →
...
quote_selector(article_N) → [checkpoint] → fact_normalizer
```

This uses state fields:
- `quote_selector_work_items`: list of articles to process
- `quote_selector_cursor`: current position
- `fact_normalizer_work_quotes`: list of quotes to normalize
- `fact_normalizer_cursor`: current position

### Thread ID

Each run is identified by `acolyte-run:{run_id}`. Resuming with the same run_id restores state from the last checkpoint.

### Durability

`durability="sync"` ensures each checkpoint is written to PostgreSQL before proceeding to the next node.

## Evidence Retrieval Flow

```mermaid
sequenceDiagram
  participant Gatherer
  participant SI as search-indexer
  participant MS as Meilisearch
  participant Hydrator
  participant DH as alt-data-hub

  Gatherer->>SI: GET /v1/search?q={query}
  SI->>MS: Search query
  MS-->>SI: Article IDs + metadata
  SI-->>Gatherer: evidence[] (20 articles)

  Note over Gatherer: Pass to Curator

  Note over Gatherer: Search snippets are kept in an in-process store (relevance-scoring input only)

  Note over Curator: Filter to top-N

  alt Full mode with article content
    Hydrator->>DH: GetArticleContentByID (curated articles, acting user)
    DH-->>Hydrator: HTML body, stripped to hydrated_evidence
  end
```

## Node Details

### PlannerNode

**Input:** `brief` or `scope` from state

**Output:** `outline` (list of section definitions)

**Behavior:**
- Generates section outline using structured JSON output
- Falls back to 3 fixed sections if JSON parsing fails
- Uses `num_predict=512` with low temperature

### GathererNode

**Input:** `scope` (topic, date_range)

**Output:** `evidence` (list of article metadata)

**Behavior:**
- Queries search-indexer with multi-facet queries, bounded by the report's time window (`time_range`, else the request wording, else the report type's default span) as `published_after` / `published_before`
- Returns up to 20 articles per query
- Keeps each hit's `published_at` and its cropped search snippet; the snippet feeds relevance scoring only and is never used as article text

### CuratorNode

**Input:** `evidence`

**Output:** `curated`, `curated_by_section`

**Behavior:**
- Calls no LLM. Scores title + snippet of each candidate against the request subject (or the query of the first facet that found it) with news-creator `POST /v1/rerank`
- Drops candidates under `RERANK_SCORE_FLOOR`; selects up to `CURATOR_MAX_EVIDENCE` per section round-robin across facets, honouring the language quota
- A scoring failure sets `failure_code=rerank_failed`; `relevance_guard` then ends the run before any text is read, with `insufficient_evidence` when fewer than `MIN_RELEVANT_EVIDENCE` survive

### HydratorNode

**Input:** `curated`

**Output:** `hydrated_evidence` (article_id → body)

**Behavior:**
- Reads full article text from alt-data-hub (`GetArticleContentByID`, scoped to the acting user), strips HTML, caps each body at a sentence boundary
- An article that cannot be read is removed from the evidence (`article_hydrate_failed`); if none can be read the run fails with `evidence_hydrate_failed`
- Only hydrates curated articles (not all evidence)

### CompressorNode

**Input:** `hydrated_evidence`

**Output:** `compressed_evidence` (article_id → CompressedSpan[])

**Behavior:**
- Truncates article bodies to token budget
- Creates span markers for citation tracking

### QuoteSelectorNode

**Input:** `compressed_evidence`

**Output:** `selected_quotes`

**Behavior:**
- Extracts relevant quotes from each article
- Uses incremental self-loop when checkpointing enabled
- Each quote includes source article reference

### FactNormalizerNode

**Input:** `selected_quotes`

**Output:** `extracted_facts`

**Behavior:**
- Normalizes quotes into atomic facts
- Adds citation metadata
- Uses `reasoning` field first in JSON schema (ADR-632 pattern)

### SectionPlannerNode

**Input:** `outline`, `extracted_facts`

**Output:** `claim_plans` (section_key → PlannedClaim[])

**Behavior:**
- Assigns facts to sections
- Plans claim structure for each section
- NOT re-run on revision (claim_plans persist)

### WriterNode

**Input:** `claim_plans`, optionally `critique`

**Output:** `sections` (section_key → body)

**Behavior:**
- Generates section bodies from claim plans
- On revision, incorporates critic feedback
- Tracks `best_sections` for fallback on errors

### CriticNode

**Input:** `sections`

**Output:** `critique`, `failure_modes`

**Behavior:**
- GroUSE failure mode detection
- Returns `verdict: "accept"` or `verdict: "revise"`
- Identifies specific issues for writer feedback

### FinalizerNode

**Input:** All state

**Output:** `final_version_no`

**Behavior:**
- Computes change items (field fingerprints)
- Inserts `report_versions` and `report_section_versions`
- Updates `reports.current_version`
- Updates `report_runs.run_status = 'succeeded'`

## State Fields Reference

| Field | Type | Set By | Used By |
|-------|------|--------|---------|
| `report_id` | str | Handler | Finalizer |
| `run_id` | str | Handler | Checkpointer |
| `brief` | dict | Handler | Planner, Gatherer |
| `scope` | dict | Handler | Planner, Gatherer (deprecated) |
| `outline` | list[dict] | Planner | SectionPlanner, Writer |
| `evidence` | list[dict] | Gatherer | Curator |
| `curated` | list[dict] | Curator | Hydrator |
| `curated_by_section` | dict | Curator | SectionPlanner |
| `source_map` | dict | Gatherer | All nodes (ID mapping) |
| `hydrated_evidence` | dict | Hydrator | Compressor |
| `compressed_evidence` | dict | Compressor | QuoteSelector |
| `selected_quotes` | list[dict] | QuoteSelector | FactNormalizer |
| `extracted_facts` | list[dict] | FactNormalizer | SectionPlanner |
| `claim_plans` | dict | SectionPlanner | Writer |
| `sections` | dict | Writer | Critic, Finalizer |
| `critique` | dict | Critic | Writer (revision) |
| `failure_modes` | list[dict] | Critic | Writer (revision) |
| `revision_count` | int | Critic | Routing |
| `final_version_no` | int | Finalizer | Response |
| `error` | str | Any | Error handling |
| `failure_code` | str | Guards, Curator | Run failure code |
