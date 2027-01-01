# 文言

画面の文言は、ラベル、ボタン、見出し、説明、日付、エラーまで英語で書く（ADR-001022 決定7）。短い文で、ふだんの単語を使う。先頭だけ大文字にし、感嘆符と絵文字は使わない。

## 行き先の名前

メニューの名前と、開いた画面の名前を同じ語にする。行き先の名前は `src/lib/config/navigation.ts` の1か所から取る。

新聞の部署名は雰囲気があるが、メニューで押した語が画面に無いと、違う場所に来たと感じる。新聞らしさは、組み方と書体で出す。

ブラウザのタブは `Today - Alt` の形に揃える。

## 使う言葉

| こと | 書く | 書かない |
| --- | --- | --- |
| 読む予定に入れる | Read today | Queue、Save for later |
| 流す | Pass | Dismiss、Skip |
| 自分が残したもの | takeaway、your note、your question | annotation |
| メモの種類 | Surprise、Question、Counter、Insight | 言い換えない |
| つながりの判定 | Connected、Not connected | Yes、No |
| もう一度試す | Retry | Try again、Reload、RECONNECT |
| 前に戻す | Undo | Revert |
| やめる | Cancel（入力）、Keep it（削除の確認） | No |
| 取り除く | Remove（一覧から外す）、Delete（消えて戻らない） | 混ぜない |

## 失敗の書き方

`Could not` ＋ できなかったこと。続けて、失われていないものか、次にすること。

- よい：`Could not save your takeaway. Your text is still here.`
- 避ける：`Failed to load articles`、`Error loading feeds`、`Unable to load`
- サーバーの文をそのまま出さない。原因が要るなら `Details` の中に入れる。

## 日付と数

| 使う場所 | 形 |
| --- | --- |
| 今日の画面名の横 | `Tue, Jan 5` |
| 一覧と出どころ | `Jan 5`、`read Dec 20` |
| 今年でない日付 | `Dec 20, 2025` |
| 自分のメモ | `saved 9 days ago`、30日を過ぎたら日付 |
| 残り時間 | `19h left`、`under 1h left` |
| 所要時間 | `11 min` |
| 時刻 | `14:05`（24時間） |
| 件数 | `48,302`、`5 articles`、`1 article` |

日付と数の書式は `src/lib/ui/format.ts` にまとめ、`en-US` を必ず渡す。端末の設定で形が変わらないようにするため。
