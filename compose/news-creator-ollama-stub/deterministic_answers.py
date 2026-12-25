"""Deterministic answers for the Acolyte report pipeline and the cross-encoder rerank.

Pure functions with no web-framework import, so the stub serves them and the
acolyte-orchestrator tests can replay exactly what the staging slice answers.

``acolyte_answer`` recognises each Acolyte prompt by the fixed opening of its
template and returns the block that prompt's parser expects. It returns None for
any other prompt, which keeps the stub's behaviour for its other callers.
"""

from __future__ import annotations

import json
import re

RERANK_MODEL = "BAAI/bge-reranker-v2-m3"

_TOKEN_RE = re.compile(r"[0-9a-z]+")

_PLANNER = "You are a report query planner."
_FACT_NORMALIZER = "Normalize one quote into one atomic fact."
_CLAIM_PLANNER = "You are a claim planner for report section"
_SYNTHESIS_PLANNER = "You are a synthesis planner for the conclusion section"
_PARAGRAPH_WRITER = "あなたはプロのレポートライターです。以下の分析ポイント1件"
_CONCLUSION_WRITER = "あなたはプロのレポートライターです。以下の複数の知見を統合し"
_SUMMARY_WRITER = "あなたはプロのレポートライターです。以下の確認済みの知見から"
_QUOTE_SELECTOR = "Select 1-3 verbatim quotes from this article"
_CRITIC = "You are a strict report quality critic."
_HYDE_EN = "You are a retrieval query expander."
_HYDE_JA = "あなたは検索クエリ拡張アシスタントです。"
_HYDE_PASSAGE_EN = (
    "Example Cloud announced a large expansion of its GPU clusters and the power and cooling capacity "
    "behind them, as AI infrastructure demand keeps growing across regions and supply chains."
)
_HYDE_PASSAGE_JA = (
    "サンプルクラウド社はGPUクラスタと電力設備の増設を進め、AIインフラへの投資を拡大すると発表した。"
    "冷却方式の見直しや調達網の整備も並行して進める。"
)


def _tokens(text: str) -> set[str]:
    return set(_TOKEN_RE.findall(text.lower()))


def rerank_score(query: str, candidate: str) -> float:
    """0.5 plus up to 0.45 for the share of query words the candidate contains; always above the default floor."""
    wanted = _tokens(query)
    if not wanted:
        return 0.5
    return round(0.5 + 0.45 * len(wanted & _tokens(candidate)) / len(wanted), 4)


def acolyte_answer(prompt: str) -> str | None:
    if _PLANNER in prompt:
        return _plan(prompt)
    if _QUOTE_SELECTOR in prompt:
        return _quotes(prompt)
    if _FACT_NORMALIZER in prompt:
        return _fact(prompt)
    if _CLAIM_PLANNER in prompt:
        return _claim_plan(prompt)
    if _SYNTHESIS_PLANNER in prompt:
        return _synthesis_plan(prompt)
    if _PARAGRAPH_WRITER in prompt:
        return _paragraph(prompt)
    if _CONCLUSION_WRITER in prompt:
        return _conclusion(prompt)
    if _SUMMARY_WRITER in prompt:
        return _summary(prompt)
    if _HYDE_EN in prompt:
        return _HYDE_PASSAGE_EN
    if _HYDE_JA in prompt:
        return _HYDE_PASSAGE_JA
    if _CRITIC in prompt:
        return "<critic><reasoning>The sections match the topic and cite their evidence.</reasoning><verdict>accept</verdict></critic>"
    return None


def _first(pattern: str, text: str, default: str = "") -> str:
    found = re.search(pattern, text)
    return found.group(1).strip() if found else default


def _tagged(tag: str, text: str) -> str:
    body, closed, _ = text.partition(f"<{tag}>")[2].partition(f"</{tag}>")
    return body.strip() if closed else ""


# Patterns below keep the tail optional and check it afterwards: a required tail is retried from every start.
def _strip_tags(text: str) -> str:
    return re.sub(r"<[^>]+(>)?", lambda tag: "" if tag[1] else tag[0], text)


def _quote_bodies(block: str) -> list[str]:
    """What ``<quote [^>]*>(.*?)</quote>`` finds, read once from ``>`` to ``>`` so the time stays linear."""
    bodies: list[str] = []
    body: list[str] | None = None
    for part in block.split(">")[:-1]:
        if body is not None and "\n" not in part:
            body.append(part)
            if part.endswith("</quote"):
                bodies.append(">".join(body).removesuffix("</quote"))
                body = None
        else:
            body = [] if "<quote " in part else None
    return bodies


def _plan(prompt: str) -> str:
    topic = _first(r"(?m)^Topic: (.+)$", prompt)
    keys = re.findall(r"(?m)^- (\w+) \(\w+\):", prompt)
    sections = "".join(f"<section><key>{key}</key><query>{topic}</query></section>" for key in keys)
    return f"<plan><reasoning>Search the request topic for every section.</reasoning>{sections}</plan>"


def _quotes(prompt: str) -> str:
    source_id = _first(r"(?m)^Article ID: (.+)$", prompt)
    title = _first(r"(?m)^Article Title: (.+)$", prompt)
    body = prompt.split("Article Body:\n", 1)[-1].split("\n\nReturn JSON:", 1)[0]
    sentences = [part.strip() + "。" for part in re.split(r"。|</p>", _strip_tags(body)) if part.strip()]
    quotes = [{"text": text, "source_id": source_id, "source_title": title} for text in sentences[:2]]
    return json.dumps({"reasoning": "The first sentences state the point.", "quotes": quotes}, ensure_ascii=False)


def _fact(prompt: str) -> str:
    quote = _first(r'(?m)^Quote: "(.*)"$', prompt)
    return (
        f"<facts><fact><claim>{quote}</claim><confidence>high</confidence><data_type>trend</data_type></fact></facts>"
    )


def _claim_plan(prompt: str) -> str:
    max_claims = int(_first(r"Plan up to (\d+) claims", prompt, "4"))
    entries = re.findall(
        r'(?m)^\d+\. \[[^\]]+(?:\] (.+)\n\s+Quote: "(.*)"\n\s+Source: (.+)$)?',
        prompt,
    )
    facts = [entry for entry in entries if entry[2]]
    bundles = [facts[i : i + 2] for i in range(0, len(facts), 2)][:max_claims]
    claims = "".join(
        f"<claim><text>{bundle[0][0]}</text><claim_type>factual</claim_type>"
        + "".join(f"<evidence_id>{source}</evidence_id>" for source in dict.fromkeys(f[2] for f in bundle))
        + "".join(f"<supporting_quote>{f[1]}</supporting_quote>" for f in bundle)
        + "<must_cite>true</must_cite></claim>"
        for bundle in bundles
    )
    return f"<section_plan><reasoning>Bundle two facts per claim.</reasoning>{claims}</section_plan>"


_SYNTHESIS_POINTS = (
    "投資の拡大が続く限り、電力の確保が事業拡大の速度を決める最大の変数になるとみられる。",
    "調達の分散と在庫の積み増しは短期の安全策にとどまり、長期では供給網の再設計が避けられない。",
    "設備を増やすだけでは成果に結びつかず、稼働率を高める運用の工夫が費用対効果を左右する。",
    "通信と保管の性能が計算資源の増強に追いつくかどうかが、次の投資判断の分かれ目になる。",
)
_SYNTHESIS_FOLLOW_UPS = (
    "立地や契約の選び方が、数年先の競争力にまで影響を及ぼす見通しである。",
    "価格や納期の変動に備えた余裕を、計画の段階から織り込む必要がある。",
    "利用実績の計測を基に容量を見直す体制が、各社で整いつつある。",
    "周辺機能への投資を後回しにした事業者ほど、性能の伸び悩みに直面しやすい。",
)


def _synthesis_plan(prompt: str) -> str:
    entries = re.findall(r"(?m)^\d+\. \[([^\]]+)(\] \[[^\]]+\])?", prompt)
    ids = [claim_id for claim_id, claim_type in entries if claim_type]
    groups = [ids[i : i + 2] for i in range(0, len(ids) - 1, 2)][: len(_SYNTHESIS_POINTS)]
    if len(ids) % 2 and groups and len(ids) <= 2 * len(_SYNTHESIS_POINTS):
        groups[-1].append(ids[-1])
    claims = "".join(
        f"<claim><text>{_SYNTHESIS_POINTS[n]}</text><claim_type>synthesis</claim_type>"
        + "".join(f"<source_claim>{claim_id}</source_claim>" for claim_id in group)
        + "<must_cite>true</must_cite></claim>"
        for n, group in enumerate(groups)
    )
    return f"<section_plan><reasoning>Integrate findings in pairs.</reasoning>{claims}</section_plan>"


def _clean(line: str) -> str:
    """A claim line as the prompts list it: without its bullet and trailing [Sn] markers."""
    # Reversed, so the run of markers is anchored and each character is read once.
    unmarked = re.sub(r"\A(?:\]\d+S\[\s*)+", "", line.removeprefix("- ")[::-1])[::-1]
    return unmarked.strip().rstrip("。")


def _paragraph(prompt: str) -> str:
    """The claim sentence, then each supporting quote that is not the claim itself, so every sentence is the source's own."""
    claim = _tagged("claim", prompt).rstrip("。")
    quotes = _quote_bodies(_tagged("supporting_quotes", prompt))
    sentences = list(dict.fromkeys([claim, *(q.strip().rstrip("。") for q in quotes)]))
    markers = "".join(f"[{part.strip()}]" for part in _tagged("evidence_ids", prompt).split(","))
    return "".join(f"{sentence}。" for sentence in sentences) + markers


def _conclusion(prompt: str) -> str:
    claim = _tagged("claim", prompt)
    follow_up = ""
    if claim in _SYNTHESIS_POINTS:
        follow_up = _SYNTHESIS_FOLLOW_UPS[_SYNTHESIS_POINTS.index(claim)]
    block = _tagged("source_claims", prompt)
    markers = "".join(dict.fromkeys(re.findall(r"\[S\d+\]", block)))
    return f"{claim}{follow_up}{markers}"


def _summary(prompt: str) -> str:
    numbers = re.findall(r"(\d+)(文以内で)?", prompt)
    limit = int(next((number for number, unit in numbers if unit), "3"))
    lines = _tagged("accepted_claims", prompt).splitlines()
    return "".join(f"{_clean(line)}。" for line in lines[:limit] if line.strip())
