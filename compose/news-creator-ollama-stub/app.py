"""Ollama-compatible stub for the news-creator E2E staging slice.

Surface implemented (current = Phase 4):

- `GET  /api/tags`     → fixed model list (Phase 1)
- `POST /api/generate` → fixed Ollama-style response, `stream=true` emits NDJSON (Phase 2-4)
- `POST /api/chat`     → fixed non-streaming response, `stream=true` emits NDJSON (Phase 2-4)
- `POST /v1/rerank`    → deterministic cross-encoder scores in news-creator's response shape

Response content selection:

- `format` field present (Ollama Structured Outputs):
  - schema with `sections` + `lead`            → `MorningLetterContent` JSON
  - schema with `bullets` and no `sections`    → `RecapSummary` JSON
  - otherwise                                  → `RecapSummary` JSON (default)
- any request whose prompt is one of the Acolyte report pipeline's (recognised by the fixed opening of
  its template, see `deterministic_answers.py`) → the deterministic answer that step's parser accepts
- `/api/chat` without `format`                 → `QueryPlan` JSON
- `/api/generate` without `format`             → multi-line ASCII (works for
  both summarize and expand-query)

Streaming (`stream: true` in body):

- `/api/generate` → NDJSON of 3 chunks. The last chunk has `done: true`.
  Each chunk's `response` field is one ASCII token.
- `/api/chat`     → NDJSON of 3 chunks. The last chunk has `done: true`.
  Each chunk's `message.content` is one ASCII token.

Out of scope of this Phase:

- Queue saturation control endpoint (`/admin/set-delay`). Triggering
  the HybridPrioritySemaphore's QueueFullError reliably from a serial
  E2E suite would need either parallel client orchestration or per-
  invocation env overrides; both add machinery the present scope can't
  justify yet.
"""

from __future__ import annotations

import asyncio
import json
from typing import AsyncIterator

from deterministic_answers import RERANK_MODEL, acolyte_answer, rerank_score
from fastapi import FastAPI, HTTPException, Request
from fastapi.responses import StreamingResponse
from pydantic import BaseModel, ConfigDict, Field

app = FastAPI(title="news-creator-ollama-stub", version="0.5.0")

STUB_MODEL_NAME = "gemma3:4b-it-qat"

PLAIN_GENERATE_RESPONSE = (
    "stub expansion alpha keyword\n"
    "stub expansion beta keyword\n"
    "stub expansion gamma keyword"
)

RECAP_CARD_RESPONSE = (
    "【見出し】\n"
    "分散ログ基盤の次期バージョンが公開されメモリ効率が向上\n"
    "【何が起きた】\n"
    "ソラリス社は新しい分散ログ収集エンジンを正式に公開しました。[1]\n"
    "従来比でメモリ使用量が大幅に削減され処理性能が改善しています。[1]\n"
    "【なぜ重要】\n"
    "大規模クラスタの運用コストとサーバ費用が継続的に削減されます。[1]\n"
    "【出典】\n"
    "[1]"
)

RECAP_PAYLOAD = {
    "title": "stub recap summary title",
    "bullets": [
        "Stub bullet one describing a fictional event for E2E shape tests.",
        "Stub bullet two providing additional varied wording to avoid the repetition guard.",
        "Stub bullet three closing the structured payload with distinct vocabulary.",
    ],
    "language": "ja",
}

MORNING_LETTER_PAYLOAD = {
    "schema_version": 1,
    "lead": "本日の朝刊ブリーフィングでは、AI基盤モデルの刷新と分散ストレージ基盤の性能改善が主要トピックです。",
    "sections": [
        {
            "key": "top3",
            "title": "Top 3 Stories",
            "bullets": [
                "次世代マルチモーダル基盤モデルが公開され、推論レイテンシが40%短縮された [1]",
                "分散オブジェクトストレージの暗号化レプリケーションが標準機能として導入された [2]",
                "クラウドネイティブ観測基盤のメモリ消費量が刷新により25%削減された [3]",
            ],
            "genre": None,
            "narrative": None,
        }
    ],
    "source_recap_window_days": 3,
}

QUERY_PLAN_PAYLOAD = {
    "reasoning": "Stub planner: the query is treated as a generic topic deep dive for E2E shape tests.",
    "resolved_query": "stub resolved query",
    "search_queries": [
        "stub search query alpha",
        "stub search query beta",
        "stub search query gamma",
    ],
    "intent": "general",
    "retrieval_policy": "global_only",
    "answer_format": "summary",
    "should_clarify": False,
    "topic_entities": ["stub-entity"],
}

# Streaming token sequence — chosen to be ASCII, distinct enough to
# avoid summarize_usecase's repetition guard, and short enough that
# the full NDJSON body fits in a single body assertion. Three
# tokens give two `done: false` lines + one `done: true` final line.
STREAM_TOKENS = ("stub-token-alpha ", "stub-token-beta ", "stub-token-gamma")


def _has_format(payload: dict) -> bool:
    return payload.get("format") is not None


def _is_morning_letter_schema(format_value: object) -> bool:
    if not isinstance(format_value, dict):
        return False
    properties = format_value.get("properties")
    if not isinstance(properties, dict):
        return False
    return "sections" in properties and "lead" in properties


def _structured_payload_for(format_value: object) -> dict:
    if _is_morning_letter_schema(format_value):
        return MORNING_LETTER_PAYLOAD
    return RECAP_PAYLOAD


def _chat_prompt(payload: dict) -> str:
    messages = payload.get("messages")
    if not isinstance(messages, list):
        return ""
    return "\n".join(
        message["content"]
        for message in messages
        if isinstance(message, dict) and isinstance(message.get("content"), str)
    )


def _resolve_chat_content(payload: dict) -> str:
    acolyte = acolyte_answer(_chat_prompt(payload))
    if acolyte is not None:
        return acolyte
    if _has_format(payload):
        return json.dumps(
            _structured_payload_for(payload.get("format")), ensure_ascii=False
        )
    return json.dumps(QUERY_PLAN_PAYLOAD, ensure_ascii=False)


def _resolve_generate_content(payload: dict) -> str:
    prompt = payload.get("prompt")
    acolyte = acolyte_answer(prompt) if isinstance(prompt, str) else None
    if acolyte is not None:
        return acolyte
    if _has_format(payload):
        return json.dumps(
            _structured_payload_for(payload.get("format")), ensure_ascii=False
        )
    if isinstance(prompt, str) and "【見出し】" in prompt:
        return RECAP_CARD_RESPONSE
    return PLAIN_GENERATE_RESPONSE


def _resolve_model(payload: dict) -> str:
    requested = payload.get("model")
    if isinstance(requested, str) and requested:
        return requested
    return STUB_MODEL_NAME


def _is_streaming(payload: dict) -> bool:
    return bool(payload.get("stream"))


@app.get("/api/tags")
async def list_tags() -> dict:
    return {
        "models": [
            {
                "name": STUB_MODEL_NAME,
                "model": STUB_MODEL_NAME,
                "modified_at": "2026-04-18T00:00:00Z",
                "size": 0,
                "digest": "stub-digest",
                "details": {
                    "format": "gguf",
                    "family": "gemma3",
                    "parameter_size": "4B",
                    "quantization_level": "Q4_K_M",
                },
            }
        ]
    }


def _make_generate_chunk(model: str, token: str, done: bool) -> dict:
    chunk = {
        "model": model,
        "created_at": "2026-04-18T00:00:00Z",
        "response": token,
        "done": done,
    }
    if done:
        chunk["done_reason"] = "stop"
        chunk["context"] = []
        chunk["total_duration"] = 1_000_000
        chunk["load_duration"] = 100_000
        chunk["prompt_eval_count"] = 16
        chunk["prompt_eval_duration"] = 200_000
        chunk["eval_count"] = 32
        chunk["eval_duration"] = 700_000
    return chunk


def _make_chat_chunk(model: str, token: str, done: bool) -> dict:
    chunk = {
        "model": model,
        "created_at": "2026-04-18T00:00:00Z",
        "message": {"role": "assistant", "content": token},
        "done": done,
    }
    if done:
        chunk["done_reason"] = "stop"
        chunk["total_duration"] = 1_000_000
        chunk["load_duration"] = 100_000
        chunk["prompt_eval_count"] = 16
        chunk["prompt_eval_duration"] = 200_000
        chunk["eval_count"] = 32
        chunk["eval_duration"] = 700_000
    return chunk


async def _ndjson_stream(chunks: list[dict]) -> AsyncIterator[bytes]:
    for chunk in chunks:
        yield (json.dumps(chunk, ensure_ascii=False) + "\n").encode("utf-8")
        # Tiny sleep so chunks actually flush separately rather than
        # being coalesced into one TCP packet — matches real Ollama's
        # token-by-token cadence closely enough for shape testing.
        await asyncio.sleep(0)


@app.post("/api/generate")
async def generate(request: Request):
    payload = await request.json()
    model = _resolve_model(payload)
    if _is_streaming(payload):
        chunks = [
            _make_generate_chunk(model, token, done=(i == len(STREAM_TOKENS) - 1))
            for i, token in enumerate(STREAM_TOKENS)
        ]
        return StreamingResponse(
            _ndjson_stream(chunks),
            media_type="application/x-ndjson",
        )
    response_text = _resolve_generate_content(payload)
    return {
        "model": model,
        "created_at": "2026-04-18T00:00:00Z",
        "response": response_text,
        "done": True,
        "done_reason": "stop",
        "context": [],
        "total_duration": 1_000_000,
        "load_duration": 100_000,
        "prompt_eval_count": 16,
        "prompt_eval_duration": 200_000,
        "eval_count": 32,
        "eval_duration": 700_000,
    }


@app.post("/api/chat")
async def chat(request: Request):
    payload = await request.json()
    model = _resolve_model(payload)
    if _is_streaming(payload):
        chunks = [
            _make_chat_chunk(model, token, done=(i == len(STREAM_TOKENS) - 1))
            for i, token in enumerate(STREAM_TOKENS)
        ]
        return StreamingResponse(
            _ndjson_stream(chunks),
            media_type="application/x-ndjson",
        )
    content = _resolve_chat_content(payload)
    return {
        "model": model,
        "created_at": "2026-04-18T00:00:00Z",
        "message": {
            "role": "assistant",
            "content": content,
        },
        "done": True,
        "done_reason": "stop",
        "total_duration": 1_000_000,
        "load_duration": 100_000,
        "prompt_eval_count": 16,
        "prompt_eval_duration": 200_000,
        "eval_count": 32,
        "eval_duration": 700_000,
    }


class RerankRequest(BaseModel):
    """Same constraints as news-creator's RerankRequest: a non-empty query and 1-100 candidates."""

    model_config = ConfigDict(strict=True, frozen=True)

    query: str = Field(min_length=1, max_length=4096)
    candidates: list[str] = Field(min_length=1, max_length=100)
    model: str | None = None
    top_k: int | None = Field(default=None, ge=1, le=100)


@app.post("/v1/rerank")
async def rerank(request: RerankRequest) -> dict:
    if request.model is not None and request.model != RERANK_MODEL:
        raise HTTPException(status_code=400, detail="Invalid request")
    if not request.query.strip():
        raise HTTPException(status_code=400, detail="Invalid request")
    scored = sorted(
        ((index, rerank_score(request.query, candidate)) for index, candidate in enumerate(request.candidates)),
        key=lambda item: item[1],
        reverse=True,
    )
    if request.top_k is not None:
        scored = scored[: request.top_k]
    return {
        "results": [{"index": index, "score": score} for index, score in scored],
        "model": RERANK_MODEL,
        "processing_time_ms": 1.0,
    }
