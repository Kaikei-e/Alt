"""Tests for RedundancyEvaluator — pairwise bullet similarity (higher = more redundant)."""

import pytest

from recap_evaluator.evaluator.redundancy import RedundancyEvaluator
from recap_evaluator.evaluator.rouge_eval import ROUGEEvaluator

MAX_LOW_REDUNDANCY_SCORE = 0.3
MIN_HIGH_REDUNDANCY = 0.8
MAX_LOW_REDUNDANCY = 0.2

NEAR_IDENTICAL_JA = (
    "政府は新たなAI推進計画を発表し、企業への支援を強化すると表明した。",
    "政府は新しいAI推進計画を発表し、企業向けの支援を強化すると表明した。",
)
UNRELATED_JA = (
    "政府は新たなAI推進計画を発表し、企業への支援を強化すると表明した。",
    "週末は各地で晴れとなり、海岸沿いでは家族連れでにぎわった。",
)


class TestRedundancyEvaluator:
    def test_single_bullet_has_zero_redundancy(self) -> None:
        evaluator = RedundancyEvaluator()
        score = evaluator.compute(["The cat sat on the mat."])
        assert score == 0.0

    def test_empty_bullets_returns_zero(self) -> None:
        evaluator = RedundancyEvaluator()
        assert evaluator.compute([]) == 0.0

    def test_identical_bullets_have_high_redundancy(self) -> None:
        evaluator = RedundancyEvaluator()
        bullets = [
            "The quick brown fox jumps over the lazy dog.",
            "The quick brown fox jumps over the lazy dog.",
        ]
        score = evaluator.compute(bullets)
        assert score == pytest.approx(1.0, abs=0.05)

    def test_different_bullets_have_low_redundancy(self) -> None:
        evaluator = RedundancyEvaluator()
        bullets = [
            "The cat sat on the mat.",
            "A dog ran across the park.",
            "Birds fly above the trees.",
        ]
        score = evaluator.compute(bullets)
        assert score < MAX_LOW_REDUNDANCY_SCORE

    def test_two_bullets_produces_single_pair_score(self) -> None:
        evaluator = RedundancyEvaluator()
        bullets = [
            "We saw clouds above mountains.",
            "Clouds drifted above tall mountains.",
        ]
        score = evaluator.compute(bullets)
        assert 0.0 < score < 1.0

    def test_english_bullets_discriminate_near_identical_and_unrelated(self) -> None:
        evaluator = RedundancyEvaluator()
        near = evaluator.compute(
            [
                "The government announced a new AI plan to support local companies.",
                "The government announced a new AI plan to support domestic companies.",
            ]
        )
        unrelated = evaluator.compute(
            [
                "The government announced a new AI plan to support local companies.",
                "Sunny skies brought many families to the beaches this weekend.",
            ]
        )
        assert near > MIN_HIGH_REDUNDANCY
        assert unrelated < MAX_LOW_REDUNDANCY

    def test_japanese_bullets_use_japanese_tokenizer(self) -> None:
        redundancy = RedundancyEvaluator()
        rouge = ROUGEEvaluator()

        near_default = redundancy.compute(list(NEAR_IDENTICAL_JA))
        near_ja = rouge.compute_rouge(
            NEAR_IDENTICAL_JA[0], NEAR_IDENTICAL_JA[1], lang="ja"
        ).rouge_l_f1

        unrel_default = redundancy.compute(list(UNRELATED_JA))
        unrel_ja = rouge.compute_rouge(UNRELATED_JA[0], UNRELATED_JA[1], lang="ja").rouge_l_f1

        assert near_default == pytest.approx(near_ja, abs=1e-6)
        assert unrel_default == pytest.approx(unrel_ja, abs=1e-6)
