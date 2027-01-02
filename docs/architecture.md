---
title: How Alt is built
date: 2027-01-02
tags:
  - architecture
  - overview
---

# How Alt is built

The services behind Alt, what happens to an article, how a question is answered, and which directory holds what. Ports, health endpoints and the full dependency graph are in [MICROSERVICES.md](services/MICROSERVICES.md).

## The services

Alt is a set of small services on one machine, started by Docker Compose. A request enters at the edge, passes through the web app and its backend-for-frontend, and reaches the core platform. Everything slow, such as summarizing, tagging, indexing and report writing, happens in the background and reports back through events.

```mermaid
flowchart TB
    you(["You<br/>browser or installed PWA"])
    edge["<b>Edge and identity</b><br/>plecto-proxy · Ory Kratos<br/>auth-hub"]
    surface["<b>Product surface</b><br/>alt-frontend-sv<br/>alt-butterfly-facade"]
    core["<b>Core platform</b><br/>alt-backend · alt-data-hub<br/>knowledge-sovereign<br/>mq-hub · alt-harvester<br/>alt-notifier"]
    intel["<b>Intelligence</b><br/>rag-orchestrator<br/>recap-worker<br/>acolyte-orchestrator"]
    enrich["<b>Ingestion and enrichment</b><br/>pre-processor<br/>tag-generator<br/>search-indexer"]
    infer["<b>Local inference</b><br/>news-creator · Ollama<br/>knowledge-embedder<br/>rerank-server"]
    data[("<b>Data</b><br/>PostgreSQL per domain<br/>Redis Streams<br/>Meilisearch · ClickHouse")]
    obs["<b>Observability</b><br/>rask-log-forwarder<br/>rask-log-aggregator<br/>Prometheus · Grafana"]

    you -->|"HTTPS"| edge --> surface
    surface -->|"Connect-RPC"| core
    core -->|"Connect-RPC over mTLS"| intel
    core -->|"events on Redis Streams"| enrich
    intel -->|"prompts and embeddings"| infer
    enrich --> infer
    core & intel & enrich --> data
    obs -.->|"logs and metrics<br/>from every service"| data
```

The map leaves out connection poolers, the internal certificate authority, database migrators and per-service log forwarders. Four ideas hold it together:

- **Local-first inference.** Summaries, embeddings, reranking and search run on your hardware through `news-creator` and Ollama.
- **Append-first knowledge.** What happens is appended to an event log in `knowledge-sovereign`. The Today queue, your takeaways and the list of Themes are read models that can be dropped and rebuilt from that log, and each theme page is kept as a new version instead of being rewritten.
- **Typed contracts.** Services follow Clean Architecture (`Handler → Usecase → Port → Gateway → Driver`) and talk over Connect-RPC and Protobuf, checked by Pact contract tests.
- **Isolated by default.** Services authenticate each other with mutual TLS, each domain keeps its own database, and the article database is reached only through `alt-data-hub`.

## Life of an article

```mermaid
flowchart LR
    s1["<b>1 Collect</b><br/>alt-harvester polls<br/>your feeds every hour"]
    s2["<b>2 Keep</b><br/>you open, queue or save it<br/>alt-data-hub stores it"]
    s3["<b>3 Announce</b><br/>mq-hub publishes<br/>ArticleCreated<br/>on Redis Streams"]
    s4a["<b>4 Summarize</b><br/>pre-processor asks<br/>news-creator"]
    s4b["<b>4 Tag</b><br/>tag-generator"]
    s4c["<b>4 Index</b><br/>search-indexer<br/>into Meilisearch"]
    s4d["<b>4 Embed</b><br/>rag-orchestrator<br/>into pgvector"]
    s5["<b>5 Record</b><br/>alt-data-hub saves it,<br/>then appends an event<br/>to knowledge-sovereign"]
    s6["<b>6 Read</b><br/>you finish it and keep<br/>a takeaway; alt-backend<br/>appends reading events"]
    s7["<b>7 Weave</b><br/>recap-worker writes a new<br/>version of a theme page<br/>from what you have read"]
    s8["<b>8 Project</b><br/>projectors fold the event log<br/>into disposable read models"]
    s9(["Today · Themes<br/>Takeaways"])
    s10(["Search<br/>Ask Augur"])
    s1 --> s2 --> s3
    s3 --> s4a & s4b & s4c
    s2 --> s4d
    s2 --> s6 --> s7
    s4a & s4b --> s5
    s5 & s6 & s7 --> s8 --> s9
    s4c & s4d --> s10
```

## Asking a question

```mermaid
sequenceDiagram
    autonumber
    actor You
    participant UI as alt-frontend-sv
    participant API as alt-backend
    participant RAG as rag-orchestrator
    participant Stores as pgvector + Meilisearch
    participant Models as Local models
    You->>UI: ask a question
    UI->>API: StreamChat through alt-butterfly-facade
    API->>RAG: forward with your identity over mTLS
    RAG->>Models: expand and embed the query
    RAG->>Stores: vector and keyword search over your articles
    RAG->>Models: rerank the candidates
    RAG->>Models: write an answer from the top passages
    RAG-->>You: streamed answer with citations
```

## Repository map

Each top-level directory is one service or tool. **Stack** is the `altctl` stack that runs it.

**Edge and product surface**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`plecto/`](../plecto) | `core` | Rust, WASM | Routing manifest and WASM filter for the `plecto-proxy` edge |
| [`auth-hub/`](../auth-hub) | `auth` | Go | Turns an Ory Kratos session into a signed internal token |
| [`alt-frontend-sv/`](../alt-frontend-sv) | `core` | SvelteKit 3, Svelte 5, Tailwind v4, Bun | The web app and installable PWA |
| [`alt-butterfly-facade/`](../alt-butterfly-facade) | `bff` | Go | Backend for frontend: one Connect-RPC entry for the web app |

**Core platform**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`alt-backend/`](../alt-backend) | `core` | Go, Connect-RPC | One Go module, four binaries: `alt-backend` (API), `alt-harvester` (scheduled jobs), `alt-notifier` (Web Push), `alt-data-hub` (article database owner) |
| [`knowledge-sovereign/`](../knowledge-sovereign) | `sovereign` | Go | Append-only event log and the Knowledge Home, Trail and Reading projectors |
| [`mq-hub/`](../mq-hub) | `mq` | Go, Redis Streams | Event broker that publishes to Redis Streams |

**Ingestion and enrichment**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`pre-processor/`](../pre-processor) | `ai` | Go | Queues articles for summarization and checks summary quality |
| [`tag-generator/`](../tag-generator) | `workers` | Python, FastAPI | Extracts tags from articles with ML models |
| [`search-indexer/`](../search-indexer) | `workers` | Go | Indexes articles and recaps into Meilisearch and serves search |
| [`pre-processor-sidecar/`](../pre-processor-sidecar) | `workers` | Go | Optional Inoreader sync scheduler, disabled by default |
| [`auth-token-manager/`](../auth-token-manager) | `workers` | Deno | Refreshes the OAuth token used by the optional Inoreader sync |

**Intelligence**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`rag-orchestrator/`](../rag-orchestrator) | `rag` | Go, pgvector | Retrieval and answer pipeline behind Ask Augur |
| [`recap-worker/`](../recap-worker) | `recap` | Rust, Tokio | Builds the 3-Day Recap, Topic Cards, Morning Letter and Themes |
| [`recap-subworker/`](../recap-subworker) | `recap` | Python, FastAPI | Clustering, classification and evidence checks for `recap-worker` |
| [`recap-evaluator/`](../recap-evaluator) | `recap` | Python, FastAPI | Scores recap quality on a schedule |
| [`dashboard/`](../dashboard) | `recap` | Python, Streamlit | Operator dashboard for recap evaluation |
| [`acolyte-orchestrator/`](../acolyte-orchestrator) | `acolyte` | Python, LangGraph | Plans, gathers, writes and revises Acolyte reports |

**Local inference**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`news-creator/`](../news-creator) | `ai` | Python, FastAPI, Ollama | Priority-queued LLM gateway in front of a local Ollama runtime |
| [`knowledge-embedder/`](../knowledge-embedder) | `rag` | Ollama | Embedding runtime serving `bge-m3` |
| [`rerank-server/`](../rerank-server) | `rag` | Python, ONNX | Cross-encoder reranker for retrieval results |
| [`knowledge-augur/`](../knowledge-augur) | separate | Ollama | Standalone Ollama runtime with RAG Modelfiles, run from `compose.augur.yaml` |
| [`tts-speaker/`](../tts-speaker) | `tts` | Python, Connect-RPC | Streaming text-to-speech gateway |
| [`irodori-tts/`](../irodori-tts) | `tts` | Python, CUDA | Japanese text-to-speech inference container |

**Observability**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`rask-log-forwarder/`](../rask-log-forwarder) | `logging` | Rust | Tails container logs and forwards them in batches |
| [`rask-log-aggregator/`](../rask-log-aggregator) | `logging` | Rust, Axum | Receives logs and OpenTelemetry data and writes them to ClickHouse |

**Tooling**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`altctl/`](../altctl) | CLI | Go | Starts, stops, inspects and backs up the Compose stacks |
| [`pki-agent/`](../pki-agent) | CLI | Go | Provisioning helpers for the internal certificate authority |
| [`alt-perf/`](../alt-perf) | `perf` | Deno, k6 | Core Web Vitals measurement and load tests |
| [`metrics/`](../metrics) | CLI | Python | Health reports generated from the ClickHouse logs |
| [`monitors/`](../monitors) | CLI | Python | Live resource monitor for recap jobs |

Shared material lives in [`compose/`](../compose) (stack definitions), [`proto/`](../proto) (Protobuf contracts), [`pacts/`](../pacts) (consumer contracts), [`docs/`](.), and the `*-migration-atlas/` and [`migrations-atlas/`](../migrations-atlas) directories (database migrations). [`feed-validator/`](../feed-validator), [`news-pulser/`](../news-pulser), [`news-vigil/`](../news-vigil) and [`x-prototype/`](../x-prototype) are experiments and are not part of the running system.
