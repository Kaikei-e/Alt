"""The published date a caller sends must reach the summary prompt on every path."""

from http import HTTPStatus

import pytest

from tests.fakes.summarize_app import (
    HIERARCHICAL_THRESHOLD,
    RecordingLLM,
    post_summarize,
)


def _summarize(body: dict[str, object]) -> str:
    """Post one summarize request and return the prompt that wrote the summary."""
    llm = RecordingLLM("市議会は図書館の新設を承認した。")
    response = post_summarize(llm, body)
    assert response.status_code == HTTPStatus.OK, response.text
    return llm.prompts[-1]


_PATHS = pytest.mark.parametrize(
    "path",
    [
        pytest.param({"content": "The council approved it. " * 6}, id="short"),
        pytest.param({"content": "The council approved it. " * 60}, id="normal"),
        pytest.param(
            {"content": "The council approved it. " * 60, "stream": True}, id="stream"
        ),
        pytest.param(
            {"content": "x" * (HIERARCHICAL_THRESHOLD + 1)}, id="hierarchical"
        ),
    ],
)


@_PATHS
def test_prompt_carries_the_published_date_in_japan_time(
    path: dict[str, object],
) -> None:
    prompt = _summarize({**path, "published_at": "2026-03-25T16:30:00Z"})

    assert prompt.count("Published: 2026-03-26\n") == 1
    assert "Current Date" not in prompt


@_PATHS
def test_prompt_has_no_date_line_when_the_date_is_unknown(
    path: dict[str, object],
) -> None:
    prompt = _summarize(path)

    assert "Published: " not in prompt
    assert "Current Date" not in prompt
    assert "None" not in prompt


def test_date_line_follows_the_static_instructions() -> None:
    """Two articles must share the prompt up to the date, so the prefix stays cached."""
    body = "The council approved it. " * 60
    first = _summarize({"content": body, "published_at": "2026-03-25T00:00:00Z"})
    second = _summarize({"content": body, "published_at": "2026-04-01T00:00:00Z"})

    shared = first[: first.index("Published: 2026-03-25")]
    assert second.startswith(shared)
    assert "ARTICLE TO SUMMARIZE:" in shared
