# Context Map

Alt は 20+ microservices の monorepo。各 bounded context の正準語 (ubiquitous language) は
それぞれの glossary に固定する。本マップは **context の所在と関係のみ** を持ち、用語定義は持たない。

> 2026-06-17: 単一 `CONTEXT.md` (Knowledge Trail glossary) を本マップへ昇格。
> 以降、新しい境界を grill するごとに `contexts/` 配下へ glossary を 1 つ追加する。

## Contexts

- [Knowledge Home](./contexts/knowledge-home.md) — today digest + recall を束ねるダッシュボード型サーフェス。
  画面は ADR-001043 で `/today` に統合し、`/home` は転送だけ。knowledge_events を disposable read model へ投影する append-first 構造。
  knowledge-sovereign / alt-backend / alt-frontend-sv にまたがる。
- [Knowledge Trail](./contexts/knowledge-trail.md) — 調査の再開点 (resume surface、2026-07-18 改訂)。
  footprint の連なりを背骨に、型付き branch を提案する認知フィードバック循環。低頻度・高価値の
  rediscovery を仕事とする。knowledge-sovereign / alt-backend / alt-frontend-sv にまたがる。
- [Resource Efficiency](./contexts/resource-efficiency.md) — _(定義中, 2026-06-17 grill)_ 構成・アーキテクチャを
  変えずに、ログと実測値からランタイムのリソース消費を right-size する **運用境界**。全サービス横断。
- [Visual Preview](./contexts/visual-preview.md) — _(定義中, 2026-06-22 grill)_ feed 記事を OG 画像カードグリッドで
  閲覧する surface（画面の名前は Gallery と Swipe）。画像の取得・表示・欠落の語彙 (transient fallback vs absent image) を固定。alt-frontend-sv / alt-backend image proxy にまたがる。
- [Inference Topology](./contexts/inference-topology.md) — _(定義中, 2026-07-13 grill)_ GPU 推論の配置境界。
  Primary Host / Enhancement Tier / 劣化契約 (Degraded・Deferred・Feature-off) の語彙を固定。
  news-creator / rag-orchestrator / recap-subworker / acolyte-orchestrator にまたがる。
- [Stack Operations](./contexts/stack-operations.md) — _(定義中, 2026-07-25 grill)_ 開発者ローカルの
  スタック起動・停止・再構築・診断の運用境界。Stack (= compose ファイル stem) と Stack Semantics の語彙を固定。
  altctl / compose/*.yaml にまたがる。デプロイ (c2quay) との役割境界もここで定義。

## Relationships

- **Resource Efficiency は全 context に対し cross-cutting**: 各 context が吐く観測信号
  (OTEL ログ・Prometheus metrics・plecto-proxy access log・`docker stats`) を消費し、それらのランタイム footprint を
  制約する。ドメイン語彙は共有しない (Knowledge Trail の footprint と Resource Efficiency の measurement は別物)。
- **Knowledge Trail は旧 Knowledge Loop を置換** (2026-06-10)。イベント基盤・relation 語彙・evidence 供給機構を継承。
- **Knowledge Home と Knowledge Trail は別系統**: Home は Loop 以前から続く独立のダッシュボード型サーフェスで、
  Loop→Trail の置換とは無関係に現役継続する。両者は `knowledge_events` という同一イベント基盤を共有するが、
  概念語彙・read model・projector は独立 (Home: `knowledge_home_items`/`today_digest_view`/`recall_candidate_view`、
  Trail: `trail_footprints` 等)。
- **Resource Efficiency → Visual Preview**: image proxy の per-host レート制限 (上流ホスト保護) と OG 画像 age-gate は
  Resource Efficiency の保持・cadence 規律に従う。Visual Preview はその制約下で transient fallback を retry で吸収する。
- **Inference Topology ↔ Resource Efficiency**: Degraded 契約の発動はローカル GPU/RAM の resident footprint を増やす。
  ローカル代替を常駐させるか on-demand 起動にするかは Resource Efficiency の measurement-first に従う。
- **Inference Topology → 全 context**: 劣化契約の Loud degradation は CLAUDE.md Rule 8 (サイレントフォールバック禁止) の
  トポロジ版であり、リモート依存を持つ全サービスに適用される。
