"""Redundancy — mean pairwise ROUGE-L F1 across summary bullets (higher = more redundant)."""

import re
from itertools import combinations
from typing import Literal

from recap_evaluator.evaluator.rouge_eval import ROUGEEvaluator

_MIN_BULLETS_FOR_PAIRWISE = 2
_JAPANESE_RE = re.compile(r"[\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff]")


def _detect_lang(bullets: list[str]) -> Literal["en", "ja"]:
    return "ja" if any(_JAPANESE_RE.search(b) for b in bullets) else "en"


class RedundancyEvaluator:
    def __init__(self, rouge: ROUGEEvaluator | None = None) -> None:
        self._rouge = rouge or ROUGEEvaluator()

    def compute(
        self,
        bullets: list[str],
        lang: Literal["en", "ja"] | None = None,
    ) -> float:
        non_empty = [b for b in bullets if b and b.strip()]
        if len(non_empty) < _MIN_BULLETS_FOR_PAIRWISE:
            return 0.0

        resolved_lang = lang if lang is not None else _detect_lang(non_empty)
        scores: list[float] = []
        for a, b in combinations(non_empty, 2):
            result = self._rouge.compute_rouge(a, b, lang=resolved_lang)
            scores.append(result.rouge_l_f1)

        return sum(scores) / len(scores) if scores else 0.0
