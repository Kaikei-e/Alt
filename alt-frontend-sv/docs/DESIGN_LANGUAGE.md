# Alt のデザインシステム

Altは、記事を読み、考えを残し、次の1本へ進むための道具。紙面の組み方（Alt-Paper）を、入口から監視画面まで同じ決まりで使う。

画面の文言は英語で書く。記事の題名と本文、自分のメモは、元の言語のまま出す。

## 6つの決まり

1. **1画面に、主役は1つ。** いちばん大きい文字は1か所だけにする。迷ったら、開いた人が次にすることを主役にする。
2. **書いた人で、書体を分ける。** 記事は明朝とPlayfair Display、AltはSource Sans 3、自分のメモは青いラベルと太いゴシック。読む前に、誰の言葉かが分かる。
3. **色は、意味があるときだけ使う。** 緑は押せるもの、青は自分の書き込み、赤は失敗と消す操作。飾りには使わない。
4. **線で分け、箱に入れない。** 角は丸めず、影と地色で浮かせない。余白で足りなければ細い線を引く。
5. **読めない文字を作らない。** 12px未満と、コントラスト4.5:1未満の文字は置かない。
6. **理由と出どころを見せる。** 記事がそこにある理由は、自分のメモか記事の一節で示す。AIの文には出どころの番号を付ける。理由の文をAIに書かせない。

## 値の置き場所

色・間隔・大きさ・線・書体は [`src/app.css`](../src/app.css) のトークン、見た目のクラスは [`src/lib/ui/ui.css`](../src/lib/ui/ui.css)、部品は [`src/lib/ui/`](../src/lib/ui) にある。画面はこの3つを使い、自前のボタンや一覧の行の CSS を持たない。

| 部品 | 使う所 |
| --- | --- |
| `ScreenHeader`、`BackHeader` | 画面名、読む画面の戻る道 |
| `Section` | 線と見出しで始まる節 |
| `Lead` | 入口の画面の主役 |
| `ArticleRow` | 記事の行 |
| `Passage`、`SourceList`、`Cite` | 記事の一節、出どころの一覧、文中の番号 |
| `TakeawayEntry`（`src/lib/reading/`） | 読者が残した疑問やメモ |
| `Button`、`Segmented`、`TextField`、`Switch` | 押すもの、選ぶもの、書くもの |
| `StateBlock`、`Notice`、`Toast`、`Confirm` | 読み込み中・空・失敗、一部の失敗、取り消せる操作の返事、取り消せない操作の確認 |
| `Status`、`Figure` | 状態（形・色・言葉）、数と線 |

- `Toast` は6秒で消え、1度に1つだけ出す。失敗には `Notice` を使う。
- `Confirm` は押したボタンと入れ替わりに出る。やめたときにフォーカスを戻す先を `returnTo` で渡す。

画面の型は [design/screens.md](design/screens.md)、文言と日付は [design/writing.md](design/writing.md) に書く。

## 検査

[`src/lib/ui/design-rules.test.ts`](../src/lib/ui/design-rules.test.ts) が、`.svelte` の中の直に書いた色、12px未満の文字、型に無い大きさ、斜体、角丸、左の太い帯、大文字の変換、影、48rem と 64rem 以外の切り替え、代わりの輪が無い `outline: none`、宣言の無いトークンを落とす。`src/lib/ui/design-rules.pending/` の一覧は減らすことだけができる。

## 色

地は `surface-bg`、文字は `alt-charcoal` と `alt-slate` の2段だけ。3段目の薄い灰色は持たない。

| 色 | 意味 | 例 |
| --- | --- | --- |
| `alt-primary` | 押せる | Readボタン、See all、いまいるタブ |
| `alt-pencil` | 自分が書いた、自分がいる | Your question、選んだInsight、本文に引いた線、フォーカスの輪 |
| `alt-error` | 失敗、消す | Could not save、Delete report |
| `alt-warning` | 古い、遅い、一部だけ | Slow、Tags are unavailable |
| `alt-success` | 正常、終わった | OK、Feed added |

- 青は編集者の青鉛筆から取った。エラーの赤と重ならないので、自分の疑問と失敗を見間違えない。
- 状態は色だけで示さない。形と言葉を必ず添える（`Status`）。
- `surface-border` は行の区切りだけ。ボタンと入力欄の枠は `alt-charcoal` にする。
- グラフは `alt-charcoal` と `alt-slate` だけで描く。線が3本以上になるなら、小さいグラフを並べる。
- 部品の中に色の値を直接書かない。

## 文字

大きさは15種類の型から選ぶ。間の値は作らない。

- `lead` は1画面に1つ。題名が24字を超えたら `title` にする。Todayだけは、PCで `lead-wide`（60px）にする（`Lead` の `wide`）。
- `row` は18px。Today、Tag Trail、Ask Augurの主な一覧だけ、PCで20pxにする（一覧を囲む要素に `wide`）。
- 斜体は使わない。日本語の書体に斜体が無く、機械的に傾いた字になるため。
- 見出し（`section`）は先頭だけ大文字にする。全部大文字と、広げた字間は使わない。日本語の題名と並ぶと、そこだけ記号のように見えるため。
- 日付、件数、時間は `meta` で、等幅数字にする。`code` はIDとコマンドだけ。
- `title`、`row`、`passage` の数字は `lining-nums` にする。指定しないとPlayfair Displayの数字が上下に揺れ、「3つの方法」の3が沈んで見える。

**日本語を混ぜるとき**

- 記事の題名、本文、メモの要素に `lang="ja"` を付ける。ページ全体は `lang="en"` なので、付けないと漢字が中国語の字形で出る端末がある。
- 言語は、ひらがなかカタカナを含めば日本語と判定すれば足りる。
- `lang="ja"` には `word-break: auto-phrase` を当て、題名を文節で折り返す。対応しないブラウザでは、ふつうの折り返しになる。
- `title` より大きい題名には `text-wrap: balance` を当てる。

## 余白と幅

左右の余白はスマホで `space-5`、PCで `space-10`。一覧の行の上下は `space-4`、節と節の間は `space-7`。

読む本文の幅は `measure`（36rem）まで。17pxで全角およそ34字になる。PCで幅が余っても、本文は広げない。

画面の幅は2か所だけで切り替える。48rem未満はスマホ、64rem以上で左に `Sidebar` を出す。

## 線と角

| 線 | 太さと色 | 場所 |
| --- | --- | --- |
| `rule-head` | 1px `alt-charcoal` | 画面名の下、節の上 |
| `rule-row` | 1px `surface-border` | 一覧の行の間 |
| `rule-control` | 1.5px `alt-charcoal` | ボタン、入力欄 |
| `rule-pencil` | 2px `alt-pencil` | 本文に引く線 |

左だけの太い色帯は使わない。角はすべて `radius-none`。丸いのは、状態の丸と読み込み中の点だけ。影は使わない。

## 動き

- 押した返事は120msで、色だけ変える。
- 行が抜ける、欄が開くといった変化は200ms（ease-out）で、どこへ動いたかが分かるようにする。
- 画面を開いたときに、中身を順番に浮き上がらせない。
- マウスを重ねたときの色は、重ねられる機器だけに出す（`@media (hover: hover)`）。電話では、触った後に色が残って選ばれたように見える。
- 読み込み中は点1つと言葉。回る輪と、光が流れる灰色の箱は使わない。
- `prefers-reduced-motion` では、すべて止める。

## 押せるもの

指で触るものは44px以上、主なボタンは48px。マウスで使うPCでは40pxまで詰めてよい。

フォーカスの輪は `rule-focus`（3px、`alt-pencil`、2px離す）。`outline: none` を書くなら、必ず代わりの輪を付ける。

記事の行は `a` か `button` で作る。`div` に `role="button"` を付けて代用しない。

## アイコンとロゴ

アイコンはlucide（線の太さ1.8、20px）。必ず言葉を添える。言葉なしで使ってよいのは、閉じる、戻る、検索だけで、そのときも `aria-label` を付ける。

ロゴの画像はそのまま使う。色を変えたり、描き直したりしない。ロゴの緑は画面の色には使わない。Augurの顔は、Ask Augurの画面だけに出す。

## テーマ

紙の地の1種類だけ。暗い配色は持たない。

## 根拠

[ADR-001285](../../docs/ADR/001285.md)
