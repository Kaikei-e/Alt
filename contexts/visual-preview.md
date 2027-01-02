# Visual Preview — Context Glossary

feed 記事を OG 画像つきカードで閲覧する surface の用語集。デスクトップはカードグリッド、
モバイルは 1 枚カードのスワイプ面の 2 形態を持つ。画面に出る名前は Gallery と Swipe。
記事画像の取得・表示・欠落をめぐる正準語を固定する。実装詳細 (キュー・retry・閾値) は持たず、
それらは ADR 側に置く。alt-frontend-sv (表示) と alt-backend の image proxy (配信) にまたがる。

> 2026-06-22 grill セッションで定義開始。既読時の OG 画像 fallback バグを起点に語彙を鋭利化した。
> 2026-07-18 grill セッションでモバイルスワイプ面の操作語彙を追加 (誤タップ再設計を起点)。

## Language

### 画像

**OG image (Open Graph 画像)**:
記事の social-preview 画像。1 記事につき高々 1 枚。RSS 由来または scrape 由来。
_Avoid_: thumbnail (UI 上の見た目を指すときのみ可), サムネ画像

**OG image proxy URL**:
ブラウザの `<img src>` が唯一取得する HMAC 署名付きの内部 URL。
原画像 URL を base64 で内包し、上流ホストへの取得・キャッシュ・配信を仲介する。
_Avoid_: image URL (原画像 URL と紛れる), 画像リンク

**Age-gate (7 日保持)**:
OG 画像を著作権上 7 日のみ保持し、以降 purge する保持規則。
purge 後は backend が画像 URL を NULL 返却し、再ロードで再取得され得る。
_Avoid_: TTL (曖昧), キャッシュ期限

### Fallback の 2 つの意味 (最重要・撃ち分ける)

同じ gradient placeholder でも原因と正しい対応が異なる。UI は両者を区別する。

**Transient fallback (一過性フォールバック)**:
OG 画像は存在するのに proxy 取得が一時失敗して gradient を出している状態。
**回復可能** — 取得をやり直せば本来の画像が出る。既読バグの本体はこれ。
_Avoid_: 画像エラー (恒久と紛れる), 画像なし

**Absent OG image (恒久的な画像なし)**:
そもそも表示すべき OG 画像が無い (age-gate purge 済み / 未 scrape) ために gradient を出している状態。
**回復不能** — やり直しても出ない。設計通りの正常表示。
_Avoid_: フォールバック (単独では一過性と紛れる)

**Image fallback (gradient)**:
画像が出せないときに見せる gradient の placeholder。上記 2 状態の*見た目上*の共通帰着点。
それ自体は原因を語らないので、必ず transient / absent のどちらかと併せて使う。
_Avoid_: プレースホルダ (loading 中の shimmer と紛れる)

**Shimmer**:
proxy 取得が**進行中**であることを示すロード中アニメーション。
transient fallback (失敗) とも absent (画像なし) とも別の、第三の状態。
_Avoid_: ローディング (曖昧), placeholder

### 操作

**Mark as read (既読化)**:
この surface では、当該カードを未読グリッドから外し、後続記事を 1 枚補充する操作。
モバイルスワイプ面では左へ払う Pass だけがこの操作で、右へ払う Read today は既読にしない (ADR-001020)。
補充とそれに伴う画像取得が新たな取得負荷を生む点が、既読と画像欠落が相関して見える由来。
_Avoid_: 閲覧済み, 読了

### モバイルスワイプ面 (Swipe)

> 2026-07-18 grill セッションで確定し、2027-01-02 に ADR-001020 と ADR-001285 に合わせて書き直した。
> 画面の名前は Swipe。`dispatch-session` や `DispatchHeader` などコードの識別子には旧称の Dispatch が残る。

**Immersive mode (没入モード)**:
スワイプ面がボトムナビを退け、全画面で 1 枚のカードに集中する表示状態。
ボトムナビ persistent 原則 (ADR-000716) に対する、スワイプ面限定の明示的例外。
出口は必ず画面上部の Today で見える形に置く (mystery meat 禁止, ADR-000639)。
_Avoid_: フルスクリーンモード (OS の Fullscreen API と紛れる), キオスクモード

**Swipe header (画面上部の見出し)**:
画面の名前 Swipe、出口の Today、Filter、払った枚数を載せる。
カードの外にあり、面全体 (セッション) に属する操作だけを置く。
_Avoid_: Dispatch header (旧称), ナビバー, アプリバー

**Pass (流す)**:
左へ払うか Pass を押す操作。記事を既読にする。

**Read today (今日読む)**:
右へ払うか Read today を押す操作。記事を「今日読む」の列に入れ、既読にはしない。
_Avoid_: 保存, お気に入り (Favorites は期限の無い別の一覧)

**Undo (直前の操作の取り消し)**:
直前に払った 1 枚をカードの山に戻す操作。Pass と Read today のどちらも戻せる。カードの下に出る。
_Avoid_: 巻き戻し, リワインド

**廃止した語**: Keep stamp (カード右上の保存) と Reading actions (ARTICLE / SUMMARY の 2 ボタン) は
ADR-001020 で外した。要約は記事リーダーの中だけにある。
