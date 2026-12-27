"""A model that declines to summarize must not have its excuse stored as a summary."""

from http import HTTPStatus

import pytest

from tests.fakes.summarize_app import (
    HIERARCHICAL_THRESHOLD,
    RecordingLLM,
    post_summarize,
)

_ARTICLE = "The council approved it. " * 60
_REFUSAL = "提供された記事には本文が含まれていないため、要約を作成することはできない。"


@pytest.mark.parametrize(
    "refusal",
    [
        _REFUSAL,
        "提供されたテキストはメニューの一覧である。\n\nニュース要約の作成は不可能である。",
        "提示された内容は利用規約であり、記事としての要約は困難だ。",
        "入力された情報が不足しており、指定の形式で生成できない。",
        "与えられた本文から事実を抽出できませんでした。",
    ],
)
def test_refusal_is_not_processable(refusal: str) -> None:
    response = post_summarize(RecordingLLM(refusal), {"content": _ARTICLE})

    assert response.status_code == HTTPStatus.UNPROCESSABLE_ENTITY
    assert response.json() == {"detail": "Content not processable"}


def test_refusal_on_a_long_article_is_not_processable() -> None:
    response = post_summarize(
        RecordingLLM(_REFUSAL), {"content": "x" * (HIERARCHICAL_THRESHOLD + 1)}
    )

    assert response.status_code == HTTPStatus.UNPROCESSABLE_ENTITY


@pytest.mark.parametrize(
    "summary",
    [
        "市議会は図書館の新設を承認した。財源の内訳は確認できない。",
        "提供された記事は、市議会が図書館の新設を承認した経緯を伝える。",
        "市は、提供された情報だけでは要約を作成できないと説明した。",
        "提示された和解案を、原告は受け入れられないとした。",
    ],
)
def test_ordinary_summary_is_returned(summary: str) -> None:
    response = post_summarize(RecordingLLM(summary), {"content": _ARTICLE})

    assert response.status_code == HTTPStatus.OK
    assert response.json()["summary"] == summary
