---
title: Redis Streams デッドレターキュー (DLQ) 滞留・増加・観測欠落のトリアージ — Runbook
date: 2026-12-19
tags:
  - runbook
  - incident
  - queue
  - redis
  - mq-hub
  - observability
---

# Redis Streams デッドレターキュー (DLQ) 滞留・増加・観測欠落のトリアージ

`alt:events:articles:dlq` または `alt:events:tags:dlq` にポイズンメッセージが滞留・増加したとき、あるいは `mq-hub` の DLQ 長メトリクス自体が欠落したときの調査・対処手順。関連: [[001087]], [[001132]], [[001133]], [[000083]], [[000326]], [[observability-config-reload]]

> **前提**: `alt:events:*:dlq` を読む自動 consumer は存在しない。各 consumer（`pre-processor` / `search-indexer` / `tag-generator`）は `XAUTOCLAIM` による再配信回数が上限（`MaxDeliveries`）を超えたエントリを DLQ へ `XADD` し、元ストリームを `XACK` する。DLQ を放置すると `MAXLEN` 上限で古いエントリから黙って切り捨てられる。
>
> `pre-processor` と `search-indexer` は、壊れたメッセージを 5 回で、下流の失敗を 72 時間ぶん試してから移す。下流が止まっている間のイベントは DLQ ではなく未処理のまま残る。

## TL;DR

```bash
# 1. 現在の DLQ 長と mq-hub の観測エラーを確認
curl -s http://127.0.0.1:9090/api/v1/query \
  --data-urlencode 'query=mqhub_dlq_stream_length{job="mq-hub"}'
curl -s http://127.0.0.1:9090/api/v1/query \
  --data-urlencode 'query=increase(mqhub_errors_total{operation="observe_dlq"}[15m])'

# 2. mq-hub と各 consumer の直近ログから DLQ 退避理由とエラーを確認
docker compose -f compose/compose.yaml -p alt logs --since 30m mq-hub pre-processor search-indexer tag-generator \
  | grep -E 'dlq|DLQ|observe_dlq|poison|max_deliveries'

# 3. 稼働ストリームと consumer group の pending 状況を確認 (streams_producer 権限)
PRODUCER_PASS=$(cat secrets/redis_streams_producer_password.txt)
docker compose -f compose/compose.yaml -p alt exec -T redis-streams \
  redis-cli --user streams_producer --pass "$PRODUCER_PASS" --no-auth-warning \
  XINFO STREAM alt:events:articles:dlq
docker compose -f compose/compose.yaml -p alt exec -T redis-streams \
  redis-cli --user streams_producer --pass "$PRODUCER_PASS" --no-auth-warning \
  XINFO GROUPS alt:events:articles
```

---

## 1. トリガー条件

すべてのアラートは `observability/prometheus/rules/stream-dlq-alerts.yml` で `severity: warning` として定義され、Alertmanager 経由で `pushover-ticket` へ配送される。

| アラート | 条件 (`for`) | 意味 |
|---|---|---|
| `StreamDLQMessagesPresent` | `mqhub_dlq_stream_length{job="mq-hub"} > 0` (`5m`) | `alt:events:articles:dlq` または `alt:events:tags:dlq` に 1 件以上ポイズンメッセージが残存している |
| `StreamDLQGrowing` | `delta(mqhub_dlq_stream_length{job="mq-hub"}[15m]) >= 5` (`5m`) | 15 分間で 5 件以上のペースで継続的に DLQ が増えている（下流障害・スキーマ不整合の進行中） |
| `StreamConsumerGroupStuck` | `mqhub_consumer_group_pending{job="mq-hub"} > 0` (`1h`) | ある consumer group の未処理が 1 時間 0 に戻らない（下流の停止が続いている。イベントはまだ失われていない） |
| `ArticleEventsNotPublished` | 直近 6 時間に outbox から出た保存があるのに、`mqhub_stream_last_publish_timestamp_seconds{stream="alt:events:articles"}` が 6 時間以上前 (`1h`) | 記事は保存されているがイベントが出ていない。要約・タグ・検索索引は 5 分おきの巡回だけで進み、始まりが遅れる |
| `StreamDLQMetricsAbsent` | `up{job="mq-hub"} == 1` なのに 2 系列のいずれかが欠落 (`15m`) | `mq-hub` は稼働中だが DLQ 観測ループの未配線・停止・Redis 読み取り失敗で盲点化している |

---

## 2. ストリームと Consumer の対応

| DLQ ストリーム | 元ストリーム | 書き込む Consumer (Group) | 主な付与フィールド |
|---|---|---|---|
| `alt:events:articles:dlq` | `alt:events:articles` | `pre-processor` (`pre-processor-group`), `search-indexer` (`search-indexer-group`), `tag-generator` (`tag-generator-group`) | Go consumer: `dlq_reason`, `dlq_delivery_count`, `dlq_original_id`, `dlq_reaped_at`<br>Python consumer: `original_message_id`, `delivery_count` |
| `alt:events:tags:dlq` | `alt:events:tags` | `tag-generator` (`tag-generator-tags-group`) | `original_message_id`, `delivery_count` |

---

## 3. 調査ツリー

### ケース A: `StreamDLQMetricsAbsent` が発火した

`mq-hub` 起動時に `startDLQObserverLoop` が両 DLQ ストリームを同期観測してゲージを初期化するため、稼働中に系列が欠落するのは異常である。

1. `mq-hub` の `/metrics` に `mqhub_dlq_stream_length` が出力されているか確認する:
   ```bash
   docker compose -f compose/compose.yaml -p alt exec -T mq-hub \
     wget -qO- http://localhost:9500/metrics | grep -E 'mqhub_(dlq_stream_length|errors_total)'
   ```
2. `mq-hub` のログで `dlq_observer_enabled` / `dlq_observe_failed` を確認する:
   ```bash
   docker compose -f compose/compose.yaml -p alt logs --since 1h mq-hub \
     | grep -E 'dlq_observer|dlq_observe_failed'
   ```
3. `dlq_observe_failed` が出ている場合:
   - `NOPERM`: `docker/redis/entrypoint.sh` の `streams_producer` ACL に `+xinfo|stream` と `~alt:events:*` が含まれているか確認する。
   - `connection refused` / `i/o timeout`: `redis-streams` コンテナの死活・メモリ（`maxmemory`）・ネットワークを確認する。
4. `dlq_observer_enabled` 自体が出ていない場合:
   - 旧イメージの `mq-hub` が起動したままになっている。CI デプロイ状況を確認し、ADR [[001087]] 対応済みイメージが展開されているか検証する。

### ケース B: `StreamDLQMessagesPresent` / `StreamDLQGrowing` が発火した

#### Step 1. どの consumer が原因かを特定する

`alt:events:articles:dlq` は 3 consumer が共有するため、まず consumer ログと `XINFO GROUPS` の `pending` / `lag` で発生源を絞る。

```bash
# 各 consumer の DLQ 退避ログと直前の処理エラーを確認
docker compose -f compose/compose.yaml -p alt logs --since 1h pre-processor \
  | grep -E 'dlq|DLQ|failed|error' | tail -n 50
docker compose -f compose/compose.yaml -p alt logs --since 1h search-indexer \
  | grep -E 'dlq|DLQ|failed|error' | tail -n 50
docker compose -f compose/compose.yaml -p alt logs --since 1h tag-generator \
  | grep -E 'dlq|DLQ|failed|error' | tail -n 50
```

#### Step 2. DLQ エントリの中身を確認する

> **ACL 注意**: `streams_producer` には `+xinfo|stream` / `+xinfo|groups` / `+xtrim` は許可されているが、`XRANGE` や `XDEL` は許可されていない（`docker/redis/entrypoint.sh`）。エントリ本文の調査・手動削除は Redis コンテナ内の管理経路または `XINFO STREAM` の `first-entry` / `last-entry` を参照する。

まず既存の `streams_producer` 権限で `first-entry` / `last-entry` と件数を確認する（`XINFO STREAM` は先頭と末尾のエントリを返す）:

```bash
PRODUCER_PASS=$(cat secrets/redis_streams_producer_password.txt)
docker compose -f compose/compose.yaml -p alt exec -T redis-streams \
  redis-cli --user streams_producer --pass "$PRODUCER_PASS" --no-auth-warning \
  XINFO STREAM alt:events:articles:dlq
```

件数・詳細フィールドから以下を判別する:
- **`dlq_reason=max_deliveries_exceeded`** (Go: `pre-processor` / `search-indexer`):
  - `event_type` と `payload.article_id` を控え、該当 consumer のエラーログと突合する。
  - `dlq_delivery_count` が 6 なら壊れたメッセージ（payload が読めない、`article_id` が空、`origin` が不正）。producer 側を直す。
  - 数千回（既定で `pre-processor` 8,641、`search-indexer` 4,321）なら、下流の失敗が 72 時間続いた。止まっていたサービスを直してから再同期する（4.1）。
- **`original_message_id` / `delivery_count`** (Python: `tag-generator`):
  - `alt:events:tags:dlq` なら `tag-generator` の `tag-generator-tags-group` によるモデル推論エラー・ペイロード不備・reply 書き込み失敗を確認する。

#### Step 3. 根本原因を修復する

- **下流障害・ネットワーク・認証エラー（`StreamDLQGrowing` 進行中）**:
  - 障害中の下流サービス（Meilisearch / `news-creator` / `alt-data-hub` 等）を先に復旧させる。
  - 下流が復旧すれば新規メッセージの DLQ 流入は止まり、`StreamDLQGrowing` は自然解消する。`pre-processor` と `search-indexer` の未処理イベントは、復旧後に自動で処理される。
- **スキーマ不整合・コードバグ**:
  - 原因 consumer のハンドラまたは producer 側ペイロードを修正し、CI 経由でロールアウトする。

### ケース C: `StreamConsumerGroupStuck` が発火した

イベントは元のストリームに残っており、下流が戻れば次の引き取り（30〜60 秒後）で処理される。DLQ へ移るのは失敗が 72 時間続いた後なので、それまでに下流を直す。

1. アラートの `group` ラベルのサービスのログで、失敗の理由を確認する:
   ```bash
   docker compose -f compose/compose.yaml -p alt logs --since 10m pre-processor search-indexer tag-generator \
     | grep -E 'failed to process event|batch indexing failed|error' | tail -n 50
   ```
2. 失敗している下流（`alt-data-hub` / Meilisearch / `pre-processor-db` など）を復旧させる。イベントの再投入は要らない。
3. 復旧後、`mqhub_consumer_group_pending` が 0 に戻ることを確認する。1〜数件だけが残る場合は、特定の記事を下流が拒んでいる。その `article_id` をログで特定して調べる。

### ケース D: `ArticleEventsNotPublished` が発火した

記事は失われていない。巡回が処理を続けているので、急いで止めるものはない。

1. `alt-data-hub` が発行を試みて失敗していないかを見る:
   ```bash
   curl -s http://127.0.0.1:9090/api/v1/query \
     --data-urlencode 'query=increase(alt_datahub_article_publish_failed_total[6h])'
   docker compose -f compose/compose.yaml -p alt logs --since 6h alt-data-hub \
     | grep -E 'event_publisher|mqhub|failed to publish' | tail -n 50
   ```
2. ログの内容で分ける:
   - `datahub.event_publisher_disabled`: `MQHUB_ENABLED` が false になっている。意図した停止でなければ戻す。
   - `failed to publish saved article`: mq-hub に届いていない。mq-hub の稼働と、`MTLS_ALLOWED_PEERS` に `alt-data-hub` があることを確認する。
   - どちらもない: 保存が `ArchiveArticle` を通らなくなった疑いがある。記事を保存する経路の変更を調べる。
3. 直したら記事を 1 本開き、`mqhub_stream_last_publish_timestamp_seconds{stream="alt:events:articles"}` が今の時刻に進むことを確認する。取りこぼした記事の再投入は要らない。

---

## 4. 復旧後の手動対処（再処理・クリア）

DLQ からの自動リプレイは未実装である（[[001087]]）。根本原因の修復が完了した後にのみ、影響範囲に応じて対処する。

### 4.1 データの再同期が必要な場合

- **`search-indexer` が落とした `ArticleCreated` / `ArticleUpdated`**:
  - `search-indexer` は定期インクリメンタル／バックフィルループも持つため、対象記事が再インデックス済みか Meilisearch 上で確認する。未反映なら該当 `article_id` の再インデックス経路を利用する。
- **`pre-processor` が落とした要約対象**:
  - DB 上で要約未生成の記事として次周期バッチまたは再要約リクエストで回収可能か確認する。
- **`tag-generator` が落としたタグ生成**:
  - `alt:events:tags` は同期 RPC（`GenerateTagsForArticle`）のタイムアウト付き要求のため、既に呼び出し元へタイムアウト応答済みである。必要なら対象記事のタグ再生成を実行する。

### 4.2 調査済み DLQ エントリのクリア

トリアージと必要なデータ補完が完了し、残存エントリを破棄してよいことを確認できたら、`XTRIM ... MAXLEN 0` で DLQ ストリームを空にする（`streams_producer` ACL に `+xtrim` が許可されているため追加の ACL 変更は不要）。

```bash
# 対象ストリームの最終確認後にのみ実行すること
PRODUCER_PASS=$(cat secrets/redis_streams_producer_password.txt)
docker compose -f compose/compose.yaml -p alt exec -T redis-streams \
  redis-cli --user streams_producer --pass "$PRODUCER_PASS" --no-auth-warning \
  XTRIM alt:events:articles:dlq MAXLEN 0
```

> `XTRIM ... MAXLEN 0` はキーを空ストリームとして残し、次の観測周期（既定 `STREAM_TRIM_INTERVAL_SECONDS=60` 秒）で `mqhub_dlq_stream_length` が `0` に下がる。`StreamDLQGrowing` は負の `delta()` では誤発火しない設計のため、クリア操作による誤報は起きない。

---

## 5. 収束確認

1. 1〜2 観測周期（最大 2 分）後に Prometheus で `mqhub_dlq_stream_length{job="mq-hub"} == 0` を確認する:
   ```bash
   curl -s http://127.0.0.1:9090/api/v1/query \
     --data-urlencode 'query=mqhub_dlq_stream_length{job="mq-hub"}'
   ```
2. `StreamDLQMessagesPresent` / `StreamDLQGrowing` / `StreamDLQMetricsAbsent` がすべて解消していることを Prometheus UI または `/api/v1/alerts` で確認する。
3. 同一原因の再発が懸念される場合は、事後分析（postmortem）または再発防止テスト・ADR を起票する。
