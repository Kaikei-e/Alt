# 画面の型

画面ごとに見た目を変えず、**用事の種類**で6つの型に分ける。同じ型の画面は、主役の置き方、文字の密度、押す場所が同じになる。

| 型 | 用事 | 主役 | 明朝 | 押すもの |
| --- | --- | --- | --- | --- |
| 入口 | 次にすることを1つ選ぶ | `Lead` | 使う | 塗りのボタン1つ |
| 選り分け | たくさんから速く選ぶ | 置かない | 題名だけ | 行かカードの全体 |
| 読む | 1つの文章に集中する | 本文 | 題名と引用 | 記事末にまとめる |
| 聞く | 質問し、根拠のある答えをもらう | 自分の質問 | 質問と出どころ | 下の入力欄 |
| 確かめる | 数と状態を見て、直す所を決める | 結論の1文 | 使わない | 悪い行 |
| 決める | 設定を変え、入力する | 入力欄 | 使わない | 欄の下の塗りのボタン |

## 31画面の割り当て

`/home` と `/knowledge/trail` は転送だけなので除く。

| 型 | 画面 |
| --- | --- |
| 入口 | `/today`、`/menu`、`/dashboard` |
| 選り分け | `/feeds/swipe/visual-preview`、`/feeds/visual-preview`、`/feeds`、`/feeds/favorites`、`/feeds/viewed`、`/feeds/search`、`/feeds/tag-trail`、`/feeds/tag-verse`、`/articles/by-tag`、`/search`、`/knowledge`、`/knowledge/takeaways`、`/augur/history`、`/acolyte` |
| 読む | 記事のリーダー、`/articles/[id]`、`/knowledge/themes/[id]`、`/recap`、`/recap/cards`、`/recap/morning-letter`、`/acolyte/reports/[id]` |
| 聞く | `/augur` |
| 確かめる | `/stats`、`/recap/job-status`、`/admin/monitor`、`/admin/knowledge-home` |
| 決める | `/settings/feeds`、`/settings/notifications`、`/acolyte/new` |

ログインと登録は「決める」、eval-dashboardは「確かめる」の型を使う。Tag Verseの3Dの空間だけは例外で、操作の部品と文字にだけ同じ決まりを使う。

## どの画面にも要る4つの状態

通常のほかに、**読み込み中、空、失敗、一部だけ取れた**を必ず描く。前の3つは `StateBlock`、最後は `Notice` を使う。

- 画面の一部が失敗しても、ほかの節は出す。Todayのキューが取れなくても、前に残したメモは見せる。
- つながりが無効か、見つからないときは、理由の欄を記事の書き出しに替える。`READING_CONNECTIONS_MODE=disabled` のときはこの形で出る。
- 空の画面には、何が入る場所かと、入れ方を書く。
