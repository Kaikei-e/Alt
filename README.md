<h1 align="center">Alt</h1>

<p align="center"><em>Learn from you, serve for you.</em></p>

<p align="center">
A self-hosted RSS reader that turns what you read into searchable, summarized,<br />
rediscoverable knowledge, using models that run on your own machine.
</p>

<p align="center">
  <a href="https://github.com/Kaikei-e/Alt/actions/workflows/e2e-playwright.yml"><img src="https://github.com/Kaikei-e/Alt/actions/workflows/e2e-playwright.yml/badge.svg" alt="End-to-end tests" /></a>
  <a href="https://github.com/Kaikei-e/Alt/actions/workflows/proto-contract.yaml"><img src="https://github.com/Kaikei-e/Alt/actions/workflows/proto-contract.yaml/badge.svg" alt="Contract tests" /></a>
  <a href="https://github.com/Kaikei-e/Alt/actions/workflows/backend-go.yaml"><img src="https://github.com/Kaikei-e/Alt/actions/workflows/backend-go.yaml/badge.svg" alt="Backend tests" /></a>
  <a href="https://github.com/Kaikei-e/Alt/actions/workflows/alt-frontend-sv.yml"><img src="https://github.com/Kaikei-e/Alt/actions/workflows/alt-frontend-sv.yml/badge.svg?branch=main" alt="Frontend tests" /></a>
  <a href="https://github.com/Kaikei-e/Alt/actions/workflows/docker-build.yaml"><img src="https://github.com/Kaikei-e/Alt/actions/workflows/docker-build.yaml/badge.svg" alt="Image builds" /></a>
  <br />
  <sub><a href="https://github.com/Kaikei-e/Alt/actions">All workflows</a></sub>
</p>

<p align="center">
  <img src="docs/images/readme/hero.webp" alt="Alt: a Themes page on desktop and the Today queue on a phone" width="100%" />
</p>

<p align="center">
  <a href="#what-alt-does">What Alt does</a> ·
  <a href="#screens">Screens</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#repository-map">Repository map</a> ·
  <a href="#development">Development</a> ·
  <a href="#documentation">Documentation</a>
</p>

## What Alt does

Most RSS readers stop at the article list. Alt keeps going: it summarizes and tags what arrives, lets you search and question your own reading history, and brings back the things worth a second look.

Storage, search and the language models all run on your machine under Docker Compose, so no cloud LLM key is needed. Optional integrations (Inoreader sync, alert push) are off by default.

| Stage | What you get | Where in the app |
| :--- | :--- | :--- |
| **Collect** | Subscribe by RSS link or OPML import. Feeds are polled every hour, with daily inflow caps. | Manage Feed Links |
| **Read** | A short Today queue, swipe triage on your phone, a Gallery of covers and one quiet reader with a summary at hand. Favorites and history keep what you finished. | Today · Swipe · Gallery · Reader · Favorites · Read History |
| **Digest** | A summary and tags for each article, a 3-Day Recap by genre, cross-source Topic Cards and a daily Morning Letter. | 3-Day Recap · Topic Cards · Morning Letter |
| **Ask** | Search across articles, recaps and tags. **Ask Augur** answers questions from your own articles, with citations; ask from a theme and the answer can be saved back to it. **Acolyte** writes long, versioned reports with sources. | Search · Ask Augur · Acolyte Reports |
| **Keep** | Save a **takeaway** as you finish an article: a surprise, a question, a counterpoint or an insight. **Themes** turn the articles you have read into versioned pages where every key point links to its sources, next to your own questions and notes. Today brings takeaways back when they are worth a second look. **Tag Verse** maps your tags in 3D. | Reader · Themes · Takeaways · Today · Tag Trail · Tag Verse |
| **Operate** | Web Push notifications, statistics, recap job status, and admin consoles for projections and system health. | Notifications · Dashboard · Statistics · Job Status · Admin |

## Screens

On a phone the main tabs are **Today**, **Swipe**, **Gallery** and **Themes**; on a desktop the sidebar leads with Today, Themes, Gallery and Search. Everything else, from Ask Augur to the Morning Letter, sits one level down in the menu.

<table>
  <tr>
    <td width="50%" align="center"><img src="docs/images/readme/today-desktop.webp" alt="Today: a Read today queue and a list of takeaways to revisit" /><br /><sub><b>Today</b> · what to read now, and what to think about again</sub></td>
    <td width="50%" align="center"><img src="docs/images/readme/reader-desktop.webp" alt="Reader: an article with an AI summary in the side rail and saved takeaways below the text" /><br /><sub><b>Reader</b> · one reader, with a takeaway kept at the end</sub></td>
  </tr>
  <tr>
    <td width="50%" align="center"><img src="docs/images/readme/gallery-desktop.webp" alt="Gallery: a grid of article cards with cover images" /><br /><sub><b>Gallery</b> · browse what arrived by its cover</sub></td>
    <td width="50%" align="center"><img src="docs/images/readme/augur-desktop.webp" alt="Ask Augur: an answer with numbered citations and a rail of cited articles" /><br /><sub><b>Ask Augur</b> · answers from your own articles, with citations</sub></td>
  </tr>
  <tr>
    <td width="50%" align="center"><img src="docs/images/readme/morning-letter-desktop.webp" alt="Morning Letter: a daily briefing document with a follow-up question pane" /><br /><sub><b>Morning Letter</b> · a daily briefing you can question</sub></td>
    <td width="50%" align="center"><img src="docs/images/readme/acolyte-desktop.webp" alt="Acolyte: a long-form report with sections and sources" /><br /><sub><b>Acolyte</b> · long-form reports, versioned and sourced</sub></td>
  </tr>
</table>

<table>
  <tr>
    <td width="33%" align="center"><img src="docs/images/readme/today-phone.webp" alt="Today on a phone: a short reading queue above the bottom navigation" /><br /><sub><b>Today</b> · a short queue, not a backlog</sub></td>
    <td width="33%" align="center"><img src="docs/images/readme/swipe-phone.webp" alt="Swipe on a phone: one article card with Pass and Read today actions" /><br /><sub><b>Swipe</b> · triage one card at a time</sub></td>
    <td width="33%" align="center"><img src="docs/images/readme/themes-phone.webp" alt="Themes on a phone: a list of themes with article counts and update dates" /><br /><sub><b>Themes</b> · one page per subject you keep reading about</sub></td>
  </tr>
</table>

Every screenshot is the real UI rendered with synthetic fixtures and composed into browser and phone frames. Regenerate them with `bun run capture:readme` in [`alt-frontend-sv/`](alt-frontend-sv); the export step needs `cwebp` on your PATH.

## Quick start

You need:

- An x86-64 Linux machine (the log relay image is built for that architecture only)
- Docker with Compose v5.6.1 or newer
- A GPU: an NVIDIA GPU with the NVIDIA Container Toolkit (`--gpu cuda`) or a Vulkan-capable GPU with `/dev/dri` (`--gpu vulkan`)
- On Linux hosts with AppArmor: load the `alt-docker-postgres` profile once before the first start with `sudo ./scripts/install-apparmor-profile.sh` (see [docs/runbooks/postgres-apparmor.md](docs/runbooks/postgres-apparmor.md))

```bash
git clone https://github.com/Kaikei-e/Alt.git && cd Alt
./quickstart.sh --gpu vulkan   # or --gpu cuda
```

The script is idempotent and safe to re-run after any failure. It:

- Checks Docker, Compose, GPU readiness and AppArmor confinement.
- Builds `./bin/altctl` inside a container (no host Go toolchain or `sudo` needed).
- Initializes `.env`, `secrets/` and `.alt-data/` via `./bin/altctl init --gpu <gpu> --open-registration --sync-env` (enables local registration in `.env`; defaults stay closed).
- Starts the internal PKI (`step-ca`) and provisions per-service mTLS credentials.
- Starts Redis Streams and creates the `search-indexer` consumer group.
- Starts the databases and registers the search-only Meilisearch key.
- Seeds the local LLM, embedding and reranker models into their Docker volumes.
- Starts the `core`, `workers`, `bff` and `ai` stacks.

Open <http://localhost/> and create an account, then add your first feed at <http://localhost/settings/feeds>. This setup only works at `http://localhost` on the same machine: from another device, sign-in needs HTTPS and matching `KRATOS_*` URLs in `.env`.

To check the stack from a terminal:

```bash
./bin/altctl status
curl -fsS "http://localhost:${PLECTO_ADMIN_HOST_PORT:-8080}/readyz"  # plecto-proxy (edge)
curl -fsS http://localhost:9000/v1/health                            # alt-backend
curl -fsS http://localhost:9250/health                               # alt-butterfly-facade
curl -fsS http://localhost:7700/health                               # Meilisearch
```

If port 8080 is already in use, `altctl init` selects another free port for `PLECTO_ADMIN_HOST_PORT` and writes it to `.env`.

The quick start already runs `ai`. Add more capabilities one stack at a time with `./bin/altctl up <stack>`. The menu leaves out Ask Augur, Acolyte and the recap pages until you add their stack:

| Stack | Adds | GPU |
| :--- | :--- | :--- |
| `ai` | Article summaries: `pre-processor`, `news-creator` and a local llama-server runtime | NVIDIA or Vulkan |
| `rag` | Ask Augur: `rag-orchestrator`, pgvector, a local embedder and reranker | NVIDIA; the CPU after `--gpu vulkan` |
| `recap` | Morning Letter; Topic Cards, Themes and 3-Day Recap [need extra preparation](#prepare-the-recap-stack) | No |
| `acolyte` | Acolyte reports (uses the `ai` stack for generation) | No |
| `logging` | Structured logs from every container into ClickHouse | No |
| `observability` | Prometheus, Alertmanager, Grafana and cAdvisor. Needs `secrets/deadman_ping_url.txt` first: one line with the ping URL of an off-host heartbeat monitor | No |
| `tts` | Japanese text-to-speech for listening to articles. Needs model and voice files first: see `irodori-models` and `irodori-voices` in [deploy/host-prereqs.yaml](deploy/host-prereqs.yaml) | NVIDIA only |

Ask Augur answers from articles saved while `rag` is running. To add the ones you saved earlier, run the backfill in [Repairing the index](docs/services/rag-orchestrator.md#repairing-the-index).

Article search matches keywords until the `rag` stack runs. To add semantic matching, set `MEILI_HYBRID_EMBEDDER=bge-m3` in `.env` once `rag` is up, then run `./bin/altctl up workers`.

### Prepare the recap stack

`./bin/altctl up recap` starts with the values in `.env.example`, and the Morning Letter works from there. The other three features stay off until you prepare them:

| Feature | What it needs |
| :--- | :--- |
| Topic Cards | The `ai` and `rag` stacks, `RECAP_CARDS_JOB=enabled` and your account id in `RECAP_CARDS_USER_ID` |
| Themes | The `ai` and `rag` stacks, `RECAP_THEMES_ENABLED=true`, `RECAP_KNOWLEDGE_EMIT=true` and your account id in both `RECAP_KNOWLEDGE_OWNER_USER_ID` and `RECAP_KNOWLEDGE_OWNER_TENANT_ID` |
| 3-Day Recap | Trained genre classifier files in `.alt-data/recap-subworker-data`. They are not part of this repository, and without them each 3-Day Recap run fails at the genre step |

Set the values in `.env`, then run `./bin/altctl up recap` again. This prints the account ids:

```bash
./bin/altctl exec kratos-db -- psql -U kratos_user -d kratos -Atc "SELECT id, traits->>'email' FROM identities"
```

Prompt lengths are counted in characters until `secrets/hugging_face_token.txt` holds a token that may read [google/gemma-3-4b-it](https://huggingface.co/google/gemma-3-4b-it).

`./bin/altctl list` shows every stack, `./bin/altctl down` stops them, and `./bin/altctl down --volumes` also deletes the data. After `--volumes`, run `./quickstart.sh` again instead of `altctl up`: the certificates and models are gone too. The full CLI is described in [altctl/README.md](altctl/README.md).

## How it works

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

### Life of an article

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

### Asking a question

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

Ports, health endpoints and the full dependency graph are in [docs/services/MICROSERVICES.md](docs/services/MICROSERVICES.md).

## Repository map

Each top-level directory is one service or tool. **Stack** is the `altctl` stack that runs it.

**Edge and product surface**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`plecto/`](plecto) | `core` | Rust, WASM | Routing manifest and WASM filter for the `plecto-proxy` edge |
| [`auth-hub/`](auth-hub) | `auth` | Go | Turns an Ory Kratos session into a signed internal token |
| [`alt-frontend-sv/`](alt-frontend-sv) | `core` | SvelteKit 3, Svelte 5, Tailwind v4, Bun | The web app and installable PWA |
| [`alt-butterfly-facade/`](alt-butterfly-facade) | `bff` | Go | Backend for frontend: one Connect-RPC entry for the web app |

**Core platform**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`alt-backend/`](alt-backend) | `core` | Go, Connect-RPC | One Go module, four binaries: `alt-backend` (API), `alt-harvester` (scheduled jobs), `alt-notifier` (Web Push), `alt-data-hub` (article database owner) |
| [`knowledge-sovereign/`](knowledge-sovereign) | `sovereign` | Go | Append-only event log and the Knowledge Home, Trail and Reading projectors |
| [`mq-hub/`](mq-hub) | `mq` | Go, Redis Streams | Event broker that publishes to Redis Streams |

**Ingestion and enrichment**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`pre-processor/`](pre-processor) | `ai` | Go | Queues articles for summarization and checks summary quality |
| [`tag-generator/`](tag-generator) | `workers` | Python, FastAPI | Extracts tags from articles with ML models |
| [`search-indexer/`](search-indexer) | `workers` | Go | Indexes articles and recaps into Meilisearch and serves search |
| [`pre-processor-sidecar/`](pre-processor-sidecar) | `workers` | Go | Optional Inoreader sync scheduler, disabled by default |
| [`auth-token-manager/`](auth-token-manager) | `workers` | Deno | Refreshes the OAuth token used by the optional Inoreader sync |

**Intelligence**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`rag-orchestrator/`](rag-orchestrator) | `rag` | Go, pgvector | Retrieval and answer pipeline behind Ask Augur |
| [`recap-worker/`](recap-worker) | `recap` | Rust, Tokio | Builds the 3-Day Recap, Topic Cards, Morning Letter and Themes |
| [`recap-subworker/`](recap-subworker) | `recap` | Python, FastAPI | Clustering, classification and evidence checks for `recap-worker` |
| [`recap-evaluator/`](recap-evaluator) | `recap` | Python, FastAPI | Scores recap quality on a schedule |
| [`dashboard/`](dashboard) | `recap` | Python, Streamlit | Operator dashboard for recap evaluation |
| [`acolyte-orchestrator/`](acolyte-orchestrator) | `acolyte` | Python, LangGraph | Plans, gathers, writes and revises Acolyte reports |

**Local inference**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`news-creator/`](news-creator) | `ai` | Python, FastAPI, Ollama | Priority-queued LLM gateway in front of a local Ollama runtime |
| [`knowledge-embedder/`](knowledge-embedder) | `rag` | Ollama | Embedding runtime serving `bge-m3` |
| [`rerank-server/`](rerank-server) | `rag` | Python, ONNX | Cross-encoder reranker for retrieval results |
| [`knowledge-augur/`](knowledge-augur) | separate | Ollama | Standalone Ollama runtime with RAG Modelfiles, run from `compose.augur.yaml` |
| [`tts-speaker/`](tts-speaker) | `tts` | Python, Connect-RPC | Streaming text-to-speech gateway |
| [`irodori-tts/`](irodori-tts) | `tts` | Python, CUDA | Japanese text-to-speech inference container |

**Observability**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`rask-log-forwarder/`](rask-log-forwarder) | `logging` | Rust | Tails container logs and forwards them in batches |
| [`rask-log-aggregator/`](rask-log-aggregator) | `logging` | Rust, Axum | Receives logs and OpenTelemetry data and writes them to ClickHouse |

**Tooling**

| Directory | Stack | Tech | Role |
| :--- | :--- | :--- | :--- |
| [`altctl/`](altctl) | CLI | Go | Starts, stops, inspects and backs up the Compose stacks |
| [`pki-agent/`](pki-agent) | CLI | Go | Provisioning helpers for the internal certificate authority |
| [`alt-perf/`](alt-perf) | `perf` | Deno, k6 | Core Web Vitals measurement and load tests |
| [`metrics/`](metrics) | CLI | Python | Health reports generated from the ClickHouse logs |
| [`monitors/`](monitors) | CLI | Python | Live resource monitor for recap jobs |

Shared material lives in [`compose/`](compose) (stack definitions), [`proto/`](proto) (Protobuf contracts), [`pacts/`](pacts) (consumer contracts), [`docs/`](docs), and the `*-migration-atlas/` and [`migrations-atlas/`](migrations-atlas) directories (database migrations). [`feed-validator/`](feed-validator), [`news-pulser/`](news-pulser), [`news-vigil/`](news-vigil) and [`x-prototype/`](x-prototype) are experiments and are not part of the running system.

## Development

Four rules apply everywhere:

1. **Test first.** Write the failing test, make it pass, then refactor.
2. **Be polite to the outside world.** Leave at least 5 seconds between calls to an external API.
3. **Rebuild compiled services.** After changing Go, Rust or TypeScript, run `altctl rebuild <service>` or `docker compose up --build`.
4. **No secrets in code.** Use `.env` and Docker secrets.

| Language | Version | Test | Lint and types |
| :--- | :--- | :--- | :--- |
| Go | 1.27 | `go test ./...` | `gofmt -l .` and `go vet ./...` |
| Python | 3.14 | `uv run pytest` | `uv run ruff check` and `uv run pyrefly check` |
| Rust | 1.99, 2024 edition | `cargo test` | `cargo fmt --check` and `cargo clippy` |
| TypeScript | SvelteKit 3 on Bun | `bun run test` | `bun run lint` and `bun run check` |
| Deno | 2 | `deno test` | `deno lint` and `deno check` |

Each service has its own `CLAUDE.md` with service-specific commands and rules. Read it before changing that service.

## Documentation

| If you want to… | Read |
| :--- | :--- |
| Look up a service, its ports and its dependencies | [docs/services/MICROSERVICES.md](docs/services/MICROSERVICES.md) |
| Learn the project vocabulary | [docs/glossary/ubiquitous-language.md](docs/glossary/ubiquitous-language.md) |
| Understand a feature in depth | [Acolyte](docs/features/acolyte/README.md) · [Knowledge projections](docs/features/knowledge-home/README.md) |
| Know why something was built this way | [docs/ADR/](docs/ADR) |
| Operate or recover a running system | [docs/runbooks/README.md](docs/runbooks/README.md) |
| Use the CLI | [altctl/README.md](altctl/README.md) |
| Write tests the way the project does | [docs/testing-strategy.md](docs/testing-strategy.md) |
| Learn from past incidents and design shifts | [Postmortems](docs/postmortems/README.md) · [Case studies](docs/case-studies/README.md) |
| Contribute code, by hand or with an agent | [CLAUDE.md](CLAUDE.md) |

## Acknowledgments

Alt is built on the work of other open-source projects. A few of them shape it so deeply that they are named here, with thanks to the people who maintain them.

Alt keeps its articles and its knowledge event log in [PostgreSQL](https://www.postgresql.org/). [pgvector](https://github.com/pgvector/pgvector) lets Ask Augur search your reading by meaning, and [Meilisearch](https://www.meilisearch.com/) powers search across articles, recaps and tags. Events travel between services on [Redis](https://redis.io/) Streams, and logs are kept in [ClickHouse](https://clickhouse.com/).

Alt needs no cloud LLM key because [Ollama](https://ollama.com/), and [llama.cpp](https://github.com/ggml-org/llama.cpp) underneath it, run the models on your own machine. The models are the work of others too. [Gemma 4](https://huggingface.co/google/gemma-4-E4B-it-qat-q4_0-gguf) from Google writes the summaries and answers. [BGE-M3](https://huggingface.co/BAAI/bge-m3) from BAAI produces the embeddings. The [Ruri v3 reranker](https://huggingface.co/cl-nagoya/ruri-v3-reranker-310m) from Nagoya University orders what retrieval finds. [Irodori-TTS](https://github.com/Aratako/Irodori-TTS) by Aratako reads articles aloud in Japanese.

Japanese text has no spaces between words. To split it, Alt relies on [MeCab](https://taku910.github.io/mecab/) through [fugashi](https://github.com/polm/fugashi) with the [UniDic](https://clrd.ninjal.ac.jp/unidic/) dictionary from NINJAL, on [Kagome](https://github.com/ikawaha/kagome) and on [Lindera](https://github.com/lindera/lindera).

Sign-in is handled by [Ory Kratos](https://github.com/ory/kratos). The internal certificate authority that lets services trust each other is [step-ca](https://github.com/smallstep/certificates) from Smallstep. Services talk over [Connect](https://connectrpc.com/), and [Pact](https://pact.io/) checks that their contracts still hold.

Alt is also starting to adopt [Tauto](https://github.com/Hihaheho/tauto) from Hihaheho, a minimal language for AI to build and prove correct software.

Beyond these, Alt depends on many libraries from the Go, Rust, Python and Svelte ecosystems. They are listed in each service's `go.mod`, `Cargo.toml`, `pyproject.toml` or `package.json`. Every project and model is distributed under its own license. If Alt uses your work and credits it wrongly or not at all, please open an issue.

## License

Alt is licensed under the [Apache License 2.0](LICENSE).
