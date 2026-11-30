"""Translate handler - REST/SSE endpoint for article translation."""

import logging

from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import JSONResponse, StreamingResponse

from news_creator.domain.errors import PreemptedException, QueueFullError
from news_creator.domain.models import TranslateRequest, TranslateResponse
from news_creator.handler.sse_stream import create_sse_response
from news_creator.usecase.translate_usecase import TranslateUsecase
from news_creator.utils.context_logger import (
    clear_context,
    set_ai_pipeline,
    set_article_id,
    set_processing_stage,
)

logger = logging.getLogger(__name__)

_MIN_CONTENT_LENGTH = 10


def _validate_translate_content(request: TranslateRequest) -> None:
    if not request.content or len(request.content.strip()) < _MIN_CONTENT_LENGTH:
        error_msg = (
            f"Content is too short for translation. "
            f"Content length: {len(request.content) if request.content else 0}, "
            f"Minimum required: {_MIN_CONTENT_LENGTH} characters."
        )
        logger.warning(
            "Rejecting translate request: content too short",
            extra={
                "article_id": request.article_id,
                "content_length": len(request.content) if request.content else 0,
                "min_required": _MIN_CONTENT_LENGTH,
            },
        )
        raise HTTPException(status_code=400, detail=error_msg)


async def _handle_translate_request(
    translate_usecase: TranslateUsecase,
    request: TranslateRequest,
    http_request: Request,
) -> TranslateResponse | StreamingResponse | JSONResponse:
    set_article_id(request.article_id)
    set_ai_pipeline("translation")
    set_processing_stage("handler")

    incoming_length = len(request.content) if request.content else 0
    logger.info(
        "Received translate request",
        extra={
            "incoming_content_length": incoming_length,
            "target_language": request.target_language,
            "stream": request.stream,
            "force_refresh": request.force_refresh,
        },
    )

    _validate_translate_content(request)

    try:
        if request.stream:
            original_stream = translate_usecase.translate_stream(
                article_id=request.article_id,
                content=request.content,
                target_language=request.target_language,
                priority=request.priority,
                force_refresh=request.force_refresh,
            )
            return create_sse_response(
                original_stream,
                http_request,
                stream_id=request.article_id,
                error_message="translation generation failed",
            )

        translation, metadata = await translate_usecase.translate(
            article_id=request.article_id,
            content=request.content,
            target_language=request.target_language,
            priority=request.priority,
            force_refresh=request.force_refresh,
        )

        return TranslateResponse(
            success=True,
            article_id=request.article_id,
            translation=translation,
            target_language=request.target_language,
            model=metadata.model,
            is_cached=metadata.is_cached,
            prompt_tokens=metadata.prompt_tokens,
            completion_tokens=metadata.completion_tokens,
            total_duration_ms=metadata.total_duration_ms,
        )

    except QueueFullError as exc:
        logger.warning(
            "Queue full, returning 429 for translate",
            extra={"article_id": request.article_id, "error": str(exc)},
        )
        return JSONResponse(
            status_code=429,
            content={"error": "queue full"},
            headers={"Retry-After": "30"},
        )

    except ValueError as exc:
        logger.warning("Invalid translate request", extra={"error": str(exc)})
        raise HTTPException(status_code=400, detail="Invalid request") from exc

    except PreemptedException as exc:
        logger.warning(
            "Translation preempted by higher-priority request",
            extra={"article_id": request.article_id, "error": str(exc)},
        )
        raise HTTPException(status_code=502, detail="Upstream service error") from exc

    except RuntimeError as exc:
        error_detail = str(exc)
        if "empty/whitespace translation" in error_detail:
            logger.warning(
                "Article content caused empty translation output",
                extra={"article_id": request.article_id, "error": error_detail},
            )
            raise HTTPException(
                status_code=422, detail="Content not processable"
            ) from exc
        logger.exception(
            "Failed to generate translation",
            extra={
                "error": error_detail,
                "article_id": request.article_id,
                "error_type": type(exc).__name__,
            },
        )
        raise HTTPException(status_code=502, detail="Upstream service error") from exc

    except Exception as exc:
        logger.exception(
            "Unexpected error while generating translation",
            extra={"article_id": request.article_id},
        )
        raise HTTPException(status_code=500, detail="Internal server error") from exc

    finally:
        clear_context()


def create_translate_router(translate_usecase: TranslateUsecase) -> APIRouter:
    """Create translate router with dependency injection."""
    router = APIRouter()

    @router.post("/api/v1/translate", response_model=TranslateResponse)
    async def translate_endpoint(
        request: TranslateRequest, http_request: Request
    ) -> TranslateResponse | StreamingResponse | JSONResponse:
        """Translate article content into the requested target language."""
        return await _handle_translate_request(translate_usecase, request, http_request)

    return router
