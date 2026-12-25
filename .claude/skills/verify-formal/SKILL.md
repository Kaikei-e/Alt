---
name: verify-formal
description: >
  Alt の形式検証スキル。保存した記事の本文が outbox から RAG 索引へ届く順序を TLA+/TLC のモデルで総当たりし、
  実コードが同じ手順を踏むことを 1 コマンド（`./scripts/lint/run.sh tla`）で照合する。
  outbox-worker、outbox_events の claim とリース、再試行の数え方、SaveArticleForUser、rag-orchestrator の UpsertIndex を
  変更・レビューするとき、lint ターゲット tla が落ちたとき、「形式検証して」「モデルを更新して」「TLA+」「verify-formal」と
  言われたときに使う。HybridPrioritySemaphore と projection gap / checkpoint CAS を変えるときの Tauto への行き先もここにある。
allowed-tools:
  - "Bash(./scripts/lint/run.sh tla)"
  - "Bash(./scripts/lint/run.sh tauto)"
  - "Bash(make tla-vectors)"
  - "Bash(git diff *)"
  - "Bash(git log *)"
  - "Bash(git status *)"
  - Read
  - Grep
  - Glob
  - Edit
  - Write
---

# Verify Formal (Article Delivery to the RAG Index)

記事を保存すると、本文は `outbox_events` の 1 行として並び、`alt-harvester` の `outbox-worker` が順に
rag-orchestrator へ送る。Ask Augur はその索引だけを検索する。このスキルは、保存の重なり・再試行・停止・リース切れが
どんな順で起きても約束が守られるかを確かめる。

## 1. What Is Promised

| 性質（`specs/tla/article-outbox-rag/ArticleOutboxRag.tla`） | 約束 | 破れたときの害 | 現行コード |
|---|---|---|---|
| `NewestTextWins` | outbox が空になったとき、索引には最後に保存した本文が入っている | Ask Augur が古い本文で答え続け、エラーもアラートも出ない | **破れている**（[Open Findings](#5-open-findings)） |
| `ProcessedMeansDelivered` | `PROCESSED` の行は、本文が rag-orchestrator に届き、`ArticleCreated` も保存されている | 記事が検索にも Knowledge Home にも出ないのに、配送済みに見える | 成り立つ |
| `EventuallySettled` | 積まれた行は必ず `PROCESSED` か `FAILED` で終わる | 行が永久に残り、後ろの記事の配送を塞ぐ | 成り立つ |

## 2. Does My Change Touch It

同期コミットから手元の作業ツリーまでの差分を見る。何か出たら、下の表で対応する行動を探す。

```bash
git diff --stat 7f36a79ac42f5fbdc8e23cc21b90224d8ef91861 -- ':!*_test.go' ':!*/testdata/*' \
  alt-backend/app/orchestrator/job/ alt-backend/app/adapter/augur_adapter/ \
  alt-backend/app/shared/driver/alt_db/ alt-backend/app/dataplane/ alt-backend/app/shared/gateway/datahub_gateway/ \
  rag-orchestrator/internal/adapter/rag_http/ rag-orchestrator/internal/usecase/index_article_usecase.go
```

### Coverage Record

**同期コミット**: `7f36a79ac42f5fbdc8e23cc21b90224d8ef91861`（モデルを実コードと突き合わせた時点の製品コード）

| モデル | 実コード | 照合の方法 |
|---|---|---|
| `SaveBegins` `SaveCommits` | `alt-backend/app/shared/driver/alt_db/save_article_driver.go` `SaveArticleForUser`、`cross_domain_helpers.go` `saveOutboxEventWithTx` | SQL の文面と順番 |
| `ClaimBatch` `Claimable` `ClaimOrder` | 同 `save_outbox_event_driver.go` `FetchAndLockPendingOutboxEvents`（`claimOutboxBatchQuery` `takeOutboxLeaseQuery`） | SQL の文面と順番 |
| `WriteStatus` | 同 `UpdateOutboxEventStatus` | SQL の文面 |
| `LeaseRunsOut` `JobTimesOut` | 同 `outboxClaimLease`、`alt-backend/app/orchestrator/job/registry.go` の `outbox-worker` | リース 15 分がジョブの上限時間より長いこと |
| `StartEvent` `StepAfterUpsert` `Append*` `StatusWriteLost` | `alt-backend/app/orchestrator/job/outbox_worker.go` `processOutboxEvents` `handleUpsertFailure` `handleArticleCreatedFailure` `markProcessed` `releaseForRetry` `resetClaimedEventsToPending` | 1 tick の全手順を再生 |
| `CountFailure` `Forget` `RememberUpsert` `AttemptsAtClaim` `HarvesterKilled` | 同 `outbox_retry_tracker.go`、`OutboxWorkerJob` | 再生、および tick をまたぐ回数 |
| `UpsertSucceeds` `UpsertFails` `UpsertRejected` | `alt-backend/app/adapter/augur_adapter/augur_adapter.go` `UpsertArticle` | 再生（200 / 500 / 403） |
| `IndexAfter` | `rag-orchestrator/internal/adapter/rag_http/handler.go` `UpsertIndex`、`internal/usecase/index_article_usecase.go` `Upsert` | 手元と到着の全組を再生 |

次の中継は「呼び出しをそのまま渡す」と仮定しただけで、照合していない。変えたら読んで確かめる:
`alt-backend/app/shared/gateway/datahub_gateway/outbox.go`、
`alt-backend/app/dataplane/{connect/datahubapi/outbox_handler.go,usecase/outbox_usecase/,gateway/datahub_capability_gateway/outbox_gateway.go}`。

### Other Models

次のコードはこのモデルの対象外で、Tauto で証明済みである（[[001029]]）。`./scripts/lint/run.sh tauto` と、右の適合テストを走らせる。
任意の数・長さで成り立つ純粋な規則なので、順序を総当たりする TLA+ には移さない。

| 変更するコード | モデルと決定 | 適合テスト |
|---|---|---|
| `news-creator/app/news_creator/gateway/hybrid_priority_semaphore.py` | `specs/tauto/hybrid-priority-semaphore/`、[[001030]] | `cd news-creator/app` のうえで `uv run pytest tests/gateway/test_hybrid_priority_semaphore_conformance.py` |
| `knowledge-sovereign/app/usecase/projection_gap/`、`usecase/{knowledge_home,knowledge_trail,reading}_projector/`、`driver/sovereign_db/{read_events,read_infra_checkpoints,rebuild_projection}.go` | `specs/tauto/sovereign-projection/`、[[001031]] | `cd knowledge-sovereign/app` のうえで `go test -run Conformance ./usecase/projection_gap/`。CAS の `driver/sovereign_db/cas_conformance_pg_test.go` は `integration` タグと使い捨ての PostgreSQL が要る |

それ以外の順序・並行の不具合は、このスキルでは分からない。既存の結果を根拠に「安全」と言わない。

## 3. Run

```bash
make install-tla            # 初回だけ。版とハッシュを固定した tla2tools.jar を置く（Java 11 以上が要る）
./scripts/lint/run.sh tla   # 約 20 秒。CI も同じコマンド
```

最後の行が `PASS: tla (1 model(s), 5 open finding(s))` なら、モデルも実コードも前回のままである。
`OPEN FINDING` は未修正の不具合であり、合格ではない。変更の報告には必ず件数を添える。

## 4. Read The Result

検査の結果は、合格も反例も pstack の `/statechart` で読む。使えない環境では、ゲートが出した反例を最後の状態まで読む。
反例はモデルの変数名のまま報告しない。「保存 1 の行を claim → `UpsertIndex` が 500 → …」のように、実コードの出来事で書く。

| 出力 | 意味 | 次にすること |
|---|---|---|
| `the code and the model disagree` | 実コードがモデルにない手順を踏んだ | 失敗したテスト名が tick の始まりの状態と手順を、その下の行が食い違った呼び出しを示す。下の手順へ |
| `expected "pass", got "… is violated"` | モデルの変更が約束を破った | 直前に出る反例を最後まで追う |
| `finding-*.cfg` で `got "pass"` | 指摘がモデル上で消えた | [Update](#6-update) の「指摘を直した」へ。モデルを狭めて消したのなら戻す |
| `broken-*.cfg` で `got "pass"` | 性質が落とす力を失った | 性質か `MayHappen` を弱めていないか見る |
| `no longer matches the model` | 生成ベクタが古い | 差分を読み、意図どおりなら `make tla-vectors` |
| `TLC did not finish` | 構文誤り、メモリ不足、Java が古い | 直前の TLC の出力を読む |

**実コードがモデルと違う手順を踏んだとき**は、適合テストの期待を合わせる前に、その手順が約束を破るかを調べる。

1. Coverage Record で対応する行動を探し、実コードの新しい手順をモデルに書き写して、もう一度 `./scripts/lint/run.sh tla` を走らせる。
2. `holds-*.cfg` が反例を出したら、変更は約束を破っている。モデルを戻し、反例を添えて製品コードの不具合として報告する。
3. `holds-*.cfg` が通り、残りがベクタの差分だけなら、約束は守られている。[Update](#6-update) の手順で更新する。

**本当の不具合かモデルの誤りか**は、反例の 1 手ずつを Coverage Record のファイルで確かめて決める。

1. どの手にも、それを起こす実コードの行がある → 不具合である。実コードのテストで再現し、`finding` に記録する。性質もモデルも弱めない。
2. 実コードでは起きない手がある → モデルの誤りである。起きない理由になる行を示してからモデルを直す。
3. 起きるか分からない → 不具合として扱い、分からない点をそのまま報告する。

## 5. Open Findings

どれも `NewestTextWins` を破り、根は同じである。`UpsertIndex` は届いた `updated_at` を使わず、内容が違えば何でも今の版にし、
前の版を消す。同じ記事を本文 1、本文 2 の順に保存したとする。

| 設定 | 起きる順番 |
|---|---|
| `finding-retry.cfg` | 本文 1 の `UpsertIndex` が 500 で失敗し `PENDING` に戻る → 同じ tick で本文 2 を索引 → 次の tick で本文 1 を索引 |
| `finding-killed.cfg` | 本文 1 の行を claim したまま harvester が落ちる → 本文 2 を索引 → 15 分後にリースが切れ、本文 1 を索引 |
| `finding-status-lost.cfg` | 本文 1 を索引したが `MarkProcessed` が届かない → 本文 2 を索引 → リースが切れ、本文 1 をもう一度索引 |
| `finding-overlapping-saves.cfg` | 2 つの保存が重なり、`created_at` と逆の順で commit → 古い本文が後に索引される。障害は 1 つも要らない |
| `finding-requeue.cfg` | 本文 1 が `FAILED` で終わる → 本文 2 を索引 → 運用者が `FAILED` の行を `PENDING` に戻す |

`holds-with-fix.cfg` は、rag-orchestrator が今の版より古い `updated_at` を捨てれば全部消えることを示す。
実装では `updated_at` が秒単位（`time.RFC3339`）なので、同じ秒の 2 回の保存を区別できる精度も要る。

## 6. Update

意図して動作を変えたら、同じ変更の中でモデルも変える。

1. 製品コードと、その通常のテストを先に決める。
2. Coverage Record で対応する行動を `ArticleOutboxRag.tla` から探し、実コードと同じ区切りに直す。
   1 つの行動は、実コードで割り込めない 1 区切り（1 トランザクション、1 回の RPC、メモリ上の計算）に当たる。
3. 新しい性質や分岐を足したら、それを落とす変種を `Variants.tla` と `broken-<何を壊したか>.cfg` に足す。
   落とす設定のない性質はゲートが拒否する。
4. 設定の 1 行目に期待（`pass` / `finding <性質>` / `broken <性質>` / `vectors <パス>`）、2 行目に何を示すかの 1 文を書く。
5. `make tla-vectors` でベクタを作り直し、差分が意図どおりか読む。`testdata/*_vectors.txt` は手で編集しない。
6. SQL を変えたら、`alt_db/outbox_model_conformance_test.go` の文面を、モデルがまだ正しいと確かめてから直す。
7. `./scripts/lint/run.sh tla` を通す。適合テストの期待だけを合わせて緑にしない。
8. 突き合わせが済んでから、上の同期コミットを、確かめた製品コードのコミットに進める。確かめる前に進めない。

**指摘を直したとき**: 適合テスト `TestModelConformance_UpsertIndex/holds_2_gets_1` が赤になる。`IndexAfter` を `Variants.tla` の `KeepNewerText` の定義に置き換え、
`finding-*.cfg` を `pass` に変え、`finding` が消えた後も性質を落とせるように元の `IndexAfter(t) == t` を `broken` の変種として残す。
この文書の表と Open Findings も直す。

コードとモデルのずれをまとめて点検するときは、pstack の `/maintain-formal-verification-skill` を使う。

## 7. Limits

- 1 つの記事だけを扱う。保存 2 回（`holds-order.cfg` は 3 回）、試行 2 回、障害は合わせて 2 回までの全順序を調べる。
  実コードの試行は 24 回で、再生テストは先頭の 22 回を飛ばす。これより長い順序は調べていない。
- 次を仮定する: harvester は 1 プロセス。1 tick はリースの 15 分以内に終わる。中断した `UpsertIndex` は、worker が次へ進む前に
  終わったか取り消された。返事を失った `ArticleCreated` は、保存されなかったものとして送り直す（重複は dedupe key が消す）。
- claim の SQL は文面を比べるだけで、PostgreSQL では実行しない。`FOR UPDATE SKIP LOCKED` の働きは仮定である。
- 対象外: 壊れた payload、`user_id` がないか不正な行、所有者の衝突、`PruneOutboxEvents`、outbox を通らずに `Upsert` を呼ぶ
  `rag-orchestrator/internal/{worker,backfill}/`、outbox の行を作らずに本文を変える `CreateArticleInternal`。

決定の理由は [[001103]] にある。
