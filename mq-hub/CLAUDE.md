# mq-hub/CLAUDE.md

## Overview

Event broker using Redis 8.4 Streams. **Go 1.27.1**, **Connect-RPC**.

> Details: `docs/services/mq-hub.md`

## Commands

```bash
# Test (TDD first)
go test ./...

# Proto generation
cd ../proto && buf generate --template buf.gen.mq-hub.yaml

# Run
go run main.go
```

## Event Types

mq-hub does not interpret `EventType` — it is an opaque, caller-chosen string on a generic
`Publish(stream, event)`. Canonical stream keys are defined in `domain/stream.go` (4 keys:
`alt:events:articles`, `alt:events:tags`, `alt:events:articles:dlq`, `alt:events:tags:dlq`).
`alt:events:summaries` and `alt:events:index` were removed (ADR-001087) and are rejected with
`ErrInvalidStreamKey`. `domain/event.go` still declares `TagsGenerated`, `ArticleSummarized`, and
`IndexArticle` as unused constants; treat them as dead vocabulary, not live events
(`driver/contract/provider_test.go` keeps an `IndexArticle` handler only for `DeployedOrReleased`
Pact compatibility). What actually flows, by stream:

| Event | Producer | Stream | Consumers |
|-------|----------|--------|-----------|
| ArticleCreated / ArticleUpdated | alt-data-hub (`cmd/datahub`): `DataHubService.CreateArticle` (ADR-000954), and `DataHubService.ArchiveArticle` once `fix/article-events-flow` lands (`ArticleCreated` on insert, `ArticleUpdated` on upsert) | `alt:events:articles` | `search-indexer` (`search-indexer-group`) handles both `ArticleCreated` and `ArticleUpdated`; `pre-processor` (`pre-processor-group`) and `tag-generator` (`tag-generator-group`, separate from `tag-generator-tags-group`) handle `ArticleCreated` only |
| SummarizeRequested | alt-backend — client method exists (`shared/driver/mqhub_connect/client.go`) but no caller publishes it | `alt:events:articles` | `pre-processor` (`pre-processor-group`) has a handler, but nothing triggers it today |
| TagGenerationRequested / TagGenerationCompleted | mq-hub / tag-generator | `alt:events:tags` / `alt:replies:tags:<correlation_id>` | synchronous request-reply for `GenerateTagsForArticle`, consumed by tag-generator's dedicated `tag-generator-tags-group`; timeout defaults to 60s (`DefaultTagGenerationTimeoutMs`), caller-supplied values clamp at 120s (`MaxTagGenerationTimeoutMs`) |
| (DLQ entries) | `pre-processor`, `search-indexer`, `tag-generator` (`XADD` directly on `MaxDeliveries` exceeded; not published by mq-hub) | `alt:events:articles:dlq` | none — tracked in `AllStreamKeys()` / `DLQStreamKeys()` for periodic `XTRIM` and `mqhub_dlq_stream_length` |
| (DLQ entries) | `tag-generator` (`tag-generator-tags-group`, `XADD` directly on `MaxDeliveries` exceeded; not published by mq-hub) | `alt:events:tags:dlq` | none — tracked in `AllStreamKeys()` / `DLQStreamKeys()` for periodic `XTRIM` and `mqhub_dlq_stream_length` |

`alt:events:articles`'s payload is thin from the consumer side (ADR-000953 stage 3):
`search-indexer` reads `article_id` only and resolves the body via alt-data-hub. On the producer
side (stage 4), `alt-backend/app/shared/driver/mqhub_connect/client.go` keeps `content`/`tags` as
`omitempty` on `ArticleCreatedPayload`, and `DataHubService.CreateArticle` still embeds `content`
(`DataHubService.ArchiveArticle` publishes without `content` once `fix/article-events-flow` lands).

## TDD Workflow

**IMPORTANT**: Write failing tests BEFORE implementation.

- **Usecase**: Mock StreamPort, test business logic
- **Driver**: Use miniredis for unit tests
- **Contract**: Pact CDC tests under the `contract` build tag (`go test -tags=contract ./...`)

## Critical Rules

1. **Event Validation**: Always validate before publishing
2. **Idempotency**: Design for at-least-once delivery — dedupe key in the same transaction as the business write; absolute upserts, no additive merges
3. **mq-hub itself never calls `XREADGROUP`**: it only publishes (`XAdd`), creates consumer groups (`XGroupCreateMkStream`), runs the periodic `XTrim` backstop, and `XRead`s its own private reply streams for `GenerateTagsForArticle`. The ACK-after-durable-write / XAUTOCLAIM-reclaim-loop rules in `.claude/rules/event-stream-consumer.md` bind the downstream consumers (pre-processor, search-indexer, tag-generator), not this service — read them before touching those services, not as a description of mq-hub's own runtime behavior
4. **Stream retention has two independent backstops**: `STREAM_MAX_LEN` trims on every `XAdd`; `STREAM_HARD_MAX_LEN` + `STREAM_TRIM_INTERVAL_SECONDS` run a periodic `XTRIM` that keeps working even once Redis is at `maxmemory` and `XAdd` (and its trim) is rejected outright
5. **Graceful Shutdown**: stop the HTTP server, then cancel the trim/sweep loops, with a bounded deadline
6. **HTTP server timeouts**: set `ReadHeaderTimeout`/`ReadTimeout`/`WriteTimeout`/`IdleTimeout` explicitly

Full checklist: `docs/best_practices/go.md` §8
