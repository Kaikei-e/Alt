# Alt

*Learn from you, serve for you.*

**An RSS reader for the few articles worth finishing.** Alt keeps up to seven in front of you, saves what struck you in each, and builds topic pages and answers that point back to what you read.

It runs on your own machine, AI models included, so there is no cloud account and no API key. You need Docker and a GPU. The screens are in English; what the AI writes is in Japanese, even when the article is in English.

[Quick start](#quick-start) · [How it works](#how-it-works) · [Work on it](#work-on-it) · [Documentation](#documentation)

## One article, start to finish

### 1. Pick it

<img align="right" width="380" src="docs/images/readme/step-pick.webp" alt="Swipe on a phone: a card for the article What we learned replaying two years of events, with the buttons Pass and Read today" />

Alt checks your feeds every hour. Go through what arrived one card at a time: left to pass, right to read today.

**Today** holds seven articles, each for 48 hours. When it is full, you finish one or let one go. An article you never got to goes back to unread.

<br clear="both" />

### 2. Keep what struck you

<img align="right" width="380" src="docs/images/readme/step-keep.webp" alt="The end of the same article, with a saved insight: Projectors trust the event, never the current row" />

Read it in a plain reader, with a summary if you want one. At the end, save a **takeaway** in your own words: a surprise, a question, a counterpoint or an insight.

Today brings your takeaways back later, when they are worth a second look.

<br clear="both" />

### 3. Watch it add up

<img align="right" width="380" src="docs/images/readme/step-collect.webp" alt="A theme page named Rebuilding read models from event logs, whose first key point cites source 4" />

Once you have read a few articles on one subject, Alt writes a page about it. **Themes** uses only articles you have read, and every key point carries the numbers of its sources.

When you read more, the page gets a new version that says what changed. Your own questions and notes stay beside it.

<br clear="both" />

### 4. Ask about it

<img align="right" width="380" src="docs/images/readme/step-ask.webp" alt="Ask Augur: a question, an answer with numbered sources, and the same article listed as source 1" />

**Ask Augur** answers from the articles you have opened, queued or saved, and lists the ones it used. Open a source to check it, or ask a follow-up.

<br clear="both" />

### On a desktop

<img src="docs/images/readme/hero.webp" alt="The theme page on a desktop, with open questions and takeaways beside the key points, and Today on a phone" width="100%" />

To catch up on the news as a whole, there are a **3-Day Recap**, **Topic Cards** and a **Morning Letter**. **Acolyte** writes long reports with sources. **Gallery**, **Library** and **Search** cover everything that arrived.

<details>
<summary><b>More screens</b></summary>

<br />

**Today** on a desktop

<img src="docs/images/readme/today-desktop.webp" alt="Today: one article to read now, the rest of the queue beside it, and takeaways to revisit below" width="100%" />

**Reader**, with the summary open and takeaways beside the text

<img src="docs/images/readme/reader-desktop.webp" alt="Reader: an article with its summary above the text and saved takeaways beside it" width="100%" />

**Ask Augur**, with the sources beside the answer

<img src="docs/images/readme/augur-desktop.webp" alt="Ask Augur: an answer with numbered citations and its sources listed beside it" width="100%" />

**Gallery**, for browsing by cover

<img src="docs/images/readme/gallery-desktop.webp" alt="Gallery: a grid of cover images, each with its title, source and date" width="100%" />

**Morning Letter**, a daily briefing

<img src="docs/images/readme/morning-letter-desktop.webp" alt="Morning Letter: a daily briefing that opens with the top stories" width="100%" />

**Acolyte**, a long report

<img src="docs/images/readme/acolyte-desktop.webp" alt="Acolyte: a long-form report with its sections, numbered citations and sources" width="100%" />

</details>

The screenshots show the real app with sample data. The AI text in them is in English so that you can read it here.

## Quick start

You need:

- Docker with Compose 5.4 or newer
- A GPU: NVIDIA with the [Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), or one that supports Vulkan and shows up as `/dev/dri`
- On Linux with AppArmor, one setup command inside the clone: `sudo ./scripts/install-apparmor-profile.sh` ([why](docs/runbooks/postgres-apparmor.md))

```bash
git clone https://github.com/Kaikei-e/Alt.git
cd Alt
./quickstart.sh --gpu vulkan
```

With an NVIDIA GPU, write `--gpu cuda` instead.

The first run fetches or builds every service and downloads the models, so give it time. If a step fails, the script says what to fix, and you can run it again.

When it says `Alt is ready`, open <http://localhost/>, create an account, and add your first feed under **Settings → Feeds** (on a phone, **Menu → Feeds**).

<details>
<summary><b>Check it from a terminal</b></summary>

<br />

```bash
./bin/altctl status
curl -fsS "http://localhost:${PLECTO_ADMIN_HOST_PORT:-8080}/readyz"  # edge
curl -fsS http://localhost:9000/v1/health  # backend
curl -fsS http://localhost:9250/health     # backend for the web app
curl -fsS http://localhost:7700/health     # search
```

If port 8080 was taken, `altctl init` chose another one. It is `PLECTO_ADMIN_HOST_PORT` in `.env`.

</details>

### Turn on the rest

You now have steps 1 and 2, with summaries, Gallery, Library and Search. Start the rest when you want it:

| To get | Run |
| :--- | :--- |
| Ask Augur | `./bin/altctl up rag` |
| 3-Day Recap, Topic Cards, Morning Letter and Themes | `./bin/altctl up recap`, after you [set your account](#set-your-account-for-recap) |
| Acolyte reports | `./bin/altctl up acolyte` |
| Summaries read aloud in Japanese | `./bin/altctl up tts` |

`./bin/altctl status` shows what is running. `./bin/altctl down` stops everything and keeps your data. Logs, metrics and backups are in the [altctl guide](altctl/README.md).

#### Set your account for recap

Recap writes for one account, and it does not start until you say which. While signed in, open <http://localhost/ory/sessions/whoami> and copy the `id` inside `identity`. Then set these lines in `.env`, with that ID in the first three:

```bash
RECAP_CARDS_USER_ID=<your id>
RECAP_KNOWLEDGE_OWNER_USER_ID=<your id>
RECAP_KNOWLEDGE_OWNER_TENANT_ID=<your id>
RECAP_KNOWLEDGE_EMIT=true
RECAP_THEMES_ENABLED=true
```

Themes are written once a day, and a subject needs at least three articles you have read.

## How it works

- **The models run on your hardware.** Summaries, search by meaning and answers use local models through Ollama and llama.cpp.
- **What you do is never overwritten.** Reading and keeping are added to an event log. Today, Takeaways and the list of Themes can be rebuilt from it.
- **It is a set of small services.** Go, Python, Rust and TypeScript, started together by Docker Compose, each with its own job.

[How Alt is built](docs/architecture.md) has the full picture: the services, the path of an article, how a question is answered, and what each directory holds.

## Work on it

Read the `CLAUDE.md` in the directory you are changing; it has the commands and rules for that service. Four rules apply everywhere:

1. **Test first.** Write the failing test, make it pass, then refactor.
2. **Be polite to other sites.** Leave at least 5 seconds between calls to an external API.
3. **Rebuild compiled services.** After changing Go, Rust or TypeScript, run `./bin/altctl rebuild <service>`.
4. **Keep secrets out of the code.** Use `.env` and Docker secrets.

`./scripts/lint/run.sh <directory>` runs the same checks as CI.

<details>
<summary><b>Test and lint commands by language</b></summary>

<br />

| Language | Version | Test | Lint and types |
| :--- | :--- | :--- | :--- |
| Go | 1.27 | `go test ./...` | `gofmt -l .` and `go vet ./...` |
| Python | 3.14 | `uv run pytest` | `uv run ruff check` and `uv run pyrefly check` |
| Rust | 1.99, 2024 edition | `cargo test` | `cargo fmt --check` and `cargo clippy` |
| TypeScript | SvelteKit 3 on Bun | `bun run test` | `bun run lint` and `bun run check` |
| Deno | 2 | `deno test` | `deno lint` and `deno check` |

To retake the screenshots on this page, run `bun run capture:readme` in `alt-frontend-sv/`. It needs `cwebp`.

</details>

[![End-to-end tests](https://github.com/Kaikei-e/Alt/actions/workflows/e2e-playwright.yml/badge.svg)](https://github.com/Kaikei-e/Alt/actions/workflows/e2e-playwright.yml)
[![Contract tests](https://github.com/Kaikei-e/Alt/actions/workflows/proto-contract.yaml/badge.svg)](https://github.com/Kaikei-e/Alt/actions/workflows/proto-contract.yaml)
[![Backend tests](https://github.com/Kaikei-e/Alt/actions/workflows/backend-go.yaml/badge.svg)](https://github.com/Kaikei-e/Alt/actions/workflows/backend-go.yaml)
[![Frontend tests](https://github.com/Kaikei-e/Alt/actions/workflows/alt-frontend-sv.yml/badge.svg?branch=main)](https://github.com/Kaikei-e/Alt/actions/workflows/alt-frontend-sv.yml)
[![Image builds](https://github.com/Kaikei-e/Alt/actions/workflows/docker-build.yaml/badge.svg)](https://github.com/Kaikei-e/Alt/actions/workflows/docker-build.yaml)

## Documentation

- **Running it:** [altctl guide](altctl/README.md) · [Runbooks](docs/runbooks/README.md)
- **Understanding it:** [How Alt is built](docs/architecture.md) · [Services, ports and dependencies](docs/services/MICROSERVICES.md) · [Vocabulary](docs/glossary/ubiquitous-language.md) · [Acolyte](docs/features/acolyte/README.md) · [Knowledge projections](docs/features/knowledge-home/README.md)
- **Changing it:** [Testing strategy](docs/testing-strategy.md) · [Design language](alt-frontend-sv/docs/DESIGN_LANGUAGE.md) · [Decisions (ADR)](docs/ADR)
- **Learning from it:** [Postmortems](docs/postmortems/README.md) · [Case studies](docs/case-studies/README.md)

Many of these pages are in Japanese.

## Thanks

Alt would not exist without the people behind these projects.

- **Models:** [Gemma 4](https://huggingface.co/google/gemma-4-E4B-it-qat-q4_0-gguf) from Google writes the summaries and answers, [BGE-M3](https://huggingface.co/BAAI/bge-m3) from BAAI makes the embeddings, the [Ruri v3 reranker](https://huggingface.co/cl-nagoya/ruri-v3-reranker-310m) from Nagoya University orders what search finds, and [Irodori-TTS](https://github.com/Aratako/Irodori-TTS) by Aratako reads aloud. [Ollama](https://ollama.com/) and [llama.cpp](https://github.com/ggml-org/llama.cpp) run them.
- **Data:** [PostgreSQL](https://www.postgresql.org/), [pgvector](https://github.com/pgvector/pgvector), [Meilisearch](https://www.meilisearch.com/), [Redis](https://redis.io/) and [ClickHouse](https://clickhouse.com/).
- **Japanese text:** [MeCab](https://taku910.github.io/mecab/), [fugashi](https://github.com/polm/fugashi), [UniDic](https://clrd.ninjal.ac.jp/unidic/) from NINJAL, [Kagome](https://github.com/ikawaha/kagome) and [Lindera](https://github.com/lindera/lindera) find the words in text that has no spaces.
- **Identity and contracts:** [Ory Kratos](https://github.com/ory/kratos), [step-ca](https://github.com/smallstep/certificates) from Smallstep, [Connect](https://connectrpc.com/) and [Pact](https://pact.io/).
- **Proofs:** Alt is starting to adopt [Tauto](https://github.com/Hihaheho/tauto) from Hihaheho, a minimal language for AI to build and prove correct software.

Each service lists its other dependencies in its `go.mod`, `Cargo.toml`, `pyproject.toml` or `package.json`. Every project and model has its own license. If Alt uses your work and credits it wrongly or not at all, please open an issue.

## License

[Apache License 2.0](LICENSE)
