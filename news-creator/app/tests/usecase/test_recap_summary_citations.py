"""What the recap model is shown about sources, and how its citations become links."""

import json
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from itertools import chain, repeat
from unittest.mock import AsyncMock, Mock
from uuid import uuid4

import pytest

from news_creator.domain.models import (
    LLMGenerateResponse,
    RecapClusterInput,
    RecapSummaryRequest,
    RecapSummaryResponse,
    RepresentativeSentence,
)
from news_creator.usecase.recap_summary_usecase import RecapSummaryUsecase

LIBRARY_ID = "11111111-aaaa-4aaa-8aaa-111111111111"
BRIDGE_ID = "22222222-bbbb-4bbb-8bbb-222222222222"
FERRY_ID = "33333333-cccc-4ccc-8ccc-333333333333"
UNKNOWN_ID = "99999999-dddd-4ddd-8ddd-999999999999"
LIBRARY_URL = "https://library.example.com/posts/opening"
BRIDGE_URL = "https://bridge.example.com/posts/repair"
FERRY_URL = "https://ferry.example.com/posts/route"

LIBRARY_BULLET = "架空の町の図書館は、来年の春から開館時間を2時間延ばすと発表した。利用者の声を受けた決定である。"
BRIDGE_BULLET = "架空の町の橋は、老朽化した部品を取り替えるために3か月のあいだ通行止めになると町が知らせた。"


def _config(*, hierarchical_clusters: int = 50) -> Mock:
    config = Mock()
    config.model_name = "test-model"
    config.summary_num_predict = 400
    config.recap_summary_num_predict = 400
    config.recap_min_avg_bullet_length = 0
    config.llm_temperature = 0.0
    config.max_repetition_retries = 0
    config.repetition_threshold = 2.0
    config.hierarchical_threshold_chars = 100_000
    config.hierarchical_threshold_clusters = hierarchical_clusters
    config.hierarchical_chunk_max_chars = 20_000
    config.hierarchical_chunk_overlap_ratio = 0.0
    config.recursive_reduce_max_chars = 10_000
    config.recursive_reduce_max_depth = 3
    config.ollama_request_concurrency = 1
    config.recap_summary_repair_attempts = 1
    config.recap_ja_ratio_threshold = 0.6
    return config


def _sentence(
    text: str, url: str, article_id: str, published_at: str | None = None
) -> RepresentativeSentence:
    return RepresentativeSentence(
        text=text, source_url=url, article_id=article_id, published_at=published_at
    )


def _request(genre: str = "software_dev_006") -> RecapSummaryRequest:
    return RecapSummaryRequest(
        job_id=uuid4(),
        genre=genre,
        window_days=3,
        clusters=[
            RecapClusterInput(
                cluster_id=71,
                representative_sentences=[
                    _sentence(
                        "図書館の開館時間が延びる。",
                        LIBRARY_URL,
                        LIBRARY_ID,
                        "2026-12-26T16:30:00+00:00",
                    ),
                    _sentence(
                        "橋の部品を取り替える。",
                        BRIDGE_URL,
                        BRIDGE_ID,
                        "2026-12-26T03:00:00Z",
                    ),
                ],
            ),
            RecapClusterInput(
                cluster_id=72,
                representative_sentences=[
                    _sentence("図書館は利用者に尋ねた。[2]", LIBRARY_URL, LIBRARY_ID),
                    _sentence("渡し船の航路が変わる。", FERRY_URL, FERRY_ID),
                ],
            ),
        ],
    )


def _answer(*bullets: str) -> dict[str, object]:
    return {
        "message": {
            "content": json.dumps(
                {"title": "架空の町の更新", "bullets": list(bullets), "language": "ja"},
                ensure_ascii=False,
            )
        },
        "model": "test-model",
    }


def _usecase(*answers: dict[str, object]) -> RecapSummaryUsecase:
    llm_provider = AsyncMock()
    # Further calls repeat the last answer.
    llm_provider.chat_generate.side_effect = chain(answers, repeat(answers[-1]))
    return RecapSummaryUsecase(config=_config(), llm_provider=llm_provider)


def _user_prompt(usecase: RecapSummaryUsecase, call: int = 0) -> str:
    payload = usecase.llm_provider.chat_generate.call_args_list[call].args[0]
    return payload["messages"][1]["content"]


def _links(response: RecapSummaryResponse) -> list[tuple[int, str, str | None]]:
    return [
        (ref.id, ref.url, ref.article_id) for ref in response.summary.references or []
    ]


@pytest.mark.asyncio
async def test_the_prompt_numbers_articles_and_hides_internal_identifiers() -> None:
    usecase = _usecase(_answer(f"{LIBRARY_BULLET}[1]", f"{BRIDGE_BULLET}[2]"))

    await usecase.generate_summary(_request())

    prompt = _user_prompt(usecase)
    material = prompt[prompt.rindex("### 入力") :]
    assert "- [1] 図書館の開館時間が延びる。" in material
    assert "- [2] 橋の部品を取り替える。" in material
    assert "- [1] 図書館は利用者に尋ねた。\n" in material
    assert "- [3] 渡し船の航路が変わる。" in material
    for hidden in (LIBRARY_ID, BRIDGE_ID, FERRY_ID, "example.com", "71", "72"):
        assert hidden not in material
    assert "article_id" not in prompt
    assert "software_dev_006" not in prompt
    assert "ソフトウェア開発" in prompt


@pytest.mark.asyncio
async def test_the_model_is_not_asked_to_copy_references() -> None:
    usecase = _usecase(_answer(f"{LIBRARY_BULLET}[1]", f"{BRIDGE_BULLET}[2]"))

    await usecase.generate_summary(_request())

    schema = usecase.llm_provider.chat_generate.call_args.args[0]["format"]
    assert "references" not in schema["properties"]
    assert set(schema["properties"]) == {"title", "bullets", "language"}


@pytest.mark.asyncio
async def test_links_follow_the_cited_numbers_and_stay_contiguous() -> None:
    usecase = _usecase(_answer(f"{BRIDGE_BULLET}[3]", f"{LIBRARY_BULLET}[1][3]"))

    response = await usecase.generate_summary(_request())

    assert response.summary.bullets == [
        f"{BRIDGE_BULLET}[1]",
        f"{LIBRARY_BULLET}[2][1]",
    ]
    assert _links(response) == [(1, FERRY_URL, FERRY_ID), (2, LIBRARY_URL, LIBRARY_ID)]


@pytest.mark.asyncio
async def test_article_ids_in_the_text_become_numbers_or_disappear() -> None:
    usecase = _usecase(
        _answer(
            f"{LIBRARY_BULLET}[{LIBRARY_ID}]",
            f"{BRIDGE_BULLET}(article_id: {BRIDGE_ID})[{UNKNOWN_ID}]",
            f"架空の町は渡し船の時刻も見直すと発表し、住民の意見を聞いたうえで来月の会議で決めるとした。{UNKNOWN_ID} [3, 1]",
        )
    )

    response = await usecase.generate_summary(_request())

    assert response.summary.bullets == [
        f"{LIBRARY_BULLET}[1]",
        f"{BRIDGE_BULLET}[2]",
        "架空の町は渡し船の時刻も見直すと発表し、住民の意見を聞いたうえで来月の会議で決めるとした。 [3][1]",
    ]
    assert [link[2] for link in _links(response)] == [LIBRARY_ID, BRIDGE_ID, FERRY_ID]


@pytest.mark.asyncio
async def test_a_number_no_article_has_asks_for_one_rewrite() -> None:
    answers = [
        _answer(f"{LIBRARY_BULLET}[8]", f"{BRIDGE_BULLET}[2]"),
        _answer(f"{LIBRARY_BULLET}[1]", f"{BRIDGE_BULLET}[2]"),
    ]
    usecase = _usecase(*answers)

    response = await usecase.generate_summary(_request())

    assert usecase.llm_provider.chat_generate.await_count == len(answers)
    assert _links(response) == [
        (1, LIBRARY_URL, LIBRARY_ID),
        (2, BRIDGE_URL, BRIDGE_ID),
    ]


@pytest.mark.asyncio
async def test_a_bullet_that_stays_uncited_is_shown_without_an_invented_link() -> None:
    usecase = _usecase(
        _answer(LIBRARY_BULLET, f"{BRIDGE_BULLET}[2]"),
        _answer(LIBRARY_BULLET, f"{BRIDGE_BULLET}[2]"),
    )

    response = await usecase.generate_summary(_request())

    assert response.metadata.is_degraded is False
    assert response.summary.bullets == [LIBRARY_BULLET, f"{BRIDGE_BULLET}[1]"]
    assert _links(response) == [(1, BRIDGE_URL, BRIDGE_ID)]


@pytest.mark.asyncio
async def test_a_single_source_needs_no_guess() -> None:
    request = RecapSummaryRequest(
        job_id=uuid4(),
        genre="education",
        window_days=3,
        clusters=[
            RecapClusterInput(
                cluster_id=0,
                representative_sentences=[
                    _sentence("図書館の開館時間が延びる。", LIBRARY_URL, LIBRARY_ID),
                    _sentence("図書館は利用者に尋ねた。", LIBRARY_URL, LIBRARY_ID),
                ],
            )
        ],
    )
    usecase = _usecase(_answer(LIBRARY_BULLET))

    response = await usecase.generate_summary(request)

    assert response.summary.bullets == [f"{LIBRARY_BULLET} [1]"]
    assert _links(response) == [(1, LIBRARY_URL, LIBRARY_ID)]


@pytest.mark.asyncio
async def test_an_unsafe_url_is_never_offered_as_a_source() -> None:
    request = _request()
    unsafe = _sentence("渡し船の航路が変わる。", "javascript:alert(1)", FERRY_ID)
    cluster = request.clusters[1].model_copy(
        update={"representative_sentences": [unsafe]}
    )
    clusters = [request.clusters[0], cluster]
    usecase = _usecase(_answer(f"{LIBRARY_BULLET}[1]", f"{BRIDGE_BULLET}[2][3]"))

    response = await usecase.generate_summary(
        request.model_copy(update={"clusters": clusters})
    )

    assert "- 渡し船の航路が変わる。" in _user_prompt(usecase)
    assert [ref.url for ref in response.summary.references or []] == [
        LIBRARY_URL,
        BRIDGE_URL,
    ]


@pytest.mark.asyncio
async def test_genre_highlights_carry_the_same_numbers() -> None:
    request = _request().model_copy(
        update={
            "genre_highlights": [
                _sentence("渡し船の航路が変わる。", FERRY_URL, FERRY_ID),
                _sentence("図書館の開館時間が延びる。", LIBRARY_URL, LIBRARY_ID),
            ]
        }
    )
    usecase = _usecase(_answer(f"{LIBRARY_BULLET}[1]", f"{BRIDGE_BULLET}[3]"))

    response = await usecase.generate_summary(request)

    assert "[3] 渡し船の航路が変わる。" in _user_prompt(usecase)
    assert "[1] 図書館の開館時間が延びる。" in _user_prompt(usecase)
    assert [link[2] for link in _links(response)] == [LIBRARY_ID, FERRY_ID]


def _hierarchical_usecase(
    map_bullets: list[str], final: dict[str, object]
) -> RecapSummaryUsecase:
    llm_provider = AsyncMock()

    @asynccontextmanager
    async def hold_slot(
        is_high_priority: bool = False,
    ) -> AsyncIterator[tuple[float, None, None]]:
        yield 0.0, None, None

    llm_provider.hold_slot = hold_slot
    llm_provider.generate_raw.return_value = LLMGenerateResponse(
        response=json.dumps(
            {"bullets": map_bullets, "language": "ja"}, ensure_ascii=False
        ),
        model="test-model",
    )
    llm_provider.chat_generate.return_value = final
    return RecapSummaryUsecase(
        config=_config(hierarchical_clusters=1), llm_provider=llm_provider
    )


@pytest.mark.asyncio
async def test_a_two_stage_summary_links_to_the_original_articles() -> None:
    usecase = _hierarchical_usecase(
        [f"{LIBRARY_BULLET}[1]", f"渡し船の航路が変わる。[{FERRY_ID}]"],
        _answer(f"{LIBRARY_BULLET}[1]", f"{BRIDGE_BULLET}[3]"),
    )

    response = await usecase.generate_summary(_request())

    map_prompt = usecase.llm_provider.generate_raw.call_args.args[0]
    assert "- [3] 渡し船の航路が変わる。" in map_prompt
    assert FERRY_ID not in map_prompt
    assert "渡し船の航路が変わる。[3]" in _user_prompt(usecase)
    assert _links(response) == [
        (1, LIBRARY_URL, LIBRARY_ID),
        (2, FERRY_URL, FERRY_ID),
    ]


@pytest.mark.asyncio
async def test_a_failed_second_stage_keeps_the_links_of_the_first() -> None:
    usecase = _hierarchical_usecase(
        [f"{LIBRARY_BULLET}[1]", f"{BRIDGE_BULLET}[3]"],
        {"message": {"content": "not json"}, "model": "test-model"},
    )

    response = await usecase.generate_summary(_request())

    assert response.metadata.is_degraded is True
    assert response.summary.bullets == [
        f"{LIBRARY_BULLET} [1]",
        f"{BRIDGE_BULLET} [2]",
    ]
    assert _links(response) == [
        (1, LIBRARY_URL, LIBRARY_ID),
        (2, FERRY_URL, FERRY_ID),
    ]


@pytest.mark.asyncio
async def test_the_prompt_dates_articles_by_their_day_in_japan() -> None:
    usecase = _usecase(_answer(f"{LIBRARY_BULLET}[1]", f"{BRIDGE_BULLET}[2]"))

    await usecase.generate_summary(_request())

    material = _user_prompt(usecase)
    # 16:30 UTC is already the next day in Japan.
    assert "図書館の開館時間が延びる。 (公開日: 2026年12月27日)" in material
    assert "橋の部品を取り替える。 (公開日: 2026年12月26日)" in material
    assert "16:30" not in material
    assert "2026-12-26" not in material
    assert "出来事の日付は入力の文に書かれているときだけ書く" in material


@pytest.mark.asyncio
async def test_an_unreadable_publication_date_is_left_out() -> None:
    request = _request()
    sentence = _sentence("図書館が開く。", LIBRARY_URL, LIBRARY_ID, "someday")
    cluster = request.clusters[0].model_copy(
        update={"representative_sentences": [sentence, sentence]}
    )
    usecase = _usecase(_answer(f"{LIBRARY_BULLET}[1]"))

    await usecase.generate_summary(request.model_copy(update={"clusters": [cluster]}))

    assert "図書館が開く。 (公開日" not in _user_prompt(usecase)
    assert "someday" not in _user_prompt(usecase)
