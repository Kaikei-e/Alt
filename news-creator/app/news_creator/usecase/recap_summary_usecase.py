"""Recap summary usecase - generates structured summaries from clustering output."""

import asyncio
import hashlib
import json
import logging
import re
import textwrap
import time
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta, timezone
from pathlib import Path
from typing import Any
from urllib.parse import urlparse

from jinja2 import Template
from pydantic import ValidationError

try:
    import json_repair
except ImportError:
    json_repair = None  # type: ignore

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.errors import PreemptedException
from news_creator.domain.models import (
    BatchRecapSummaryError,
    BatchRecapSummaryRequest,
    BatchRecapSummaryResponse,
    IntermediateSummary,
    LLMGenerateResponse,
    RecapClusterInput,
    RecapSummary,
    RecapSummaryMetadata,
    RecapSummaryRequest,
    RecapSummaryResponse,
    Reference,
    RepresentativeSentence,
)
from news_creator.domain.output_guard import sanitize_output_markdown
from news_creator.domain.prompt_boundary import (
    wrap_untrusted_content_with_report,
)
from news_creator.domain.prompts import _THINKING_BLOCK_RE, wrap_gemma_prompt
from news_creator.port.cache_port import CachePort
from news_creator.port.llm_provider_port import LLMProviderPort
from news_creator.usecase.prompt_builder import PromptBuilderFactory
from news_creator.utils.repetition_detector import (
    detect_repetition,
    detect_repetition_ignoring_layout,
)

logger = logging.getLogger(__name__)

_JST = timezone(timedelta(hours=9))
_THREE_DAYS_WINDOW_DAYS = 3
_LOOKS_JAPANESE_RATIO_THRESHOLD = 0.15
_ABNORMAL_PROMPT_PREVIEW_MIN_CHARS = 1000
_THIN_EVIDENCE_MAX_SENTENCES = 3
_MIN_THREE_DAYS_BULLET_CHARS = 40
_MIN_INTERMEDIATE_BULLETS = 2
_TITLE_PUNCTUATION_MIN_IDX = 15
_TITLE_MAX_CHARS = 45


@dataclass(frozen=True)
class _ChunkSummaryTask:
    request: RecapSummaryRequest
    chunk_idx: int
    chunk_clusters: list[RecapClusterInput]
    json_schema: dict[str, Any]
    llm_options: dict[str, Any]
    total_chunks: int


@dataclass(frozen=True)
class _ReducePhaseParams:
    max_bullets: int
    temperature_override: float | None
    llm_options: dict[str, Any]
    depth: int = 0


if json_repair is None:
    logger.warning(
        "json_repair_disabled",
        extra={"status": "disabled", "reason": "ImportError"},
    )
else:
    logger.info("json_repair_enabled", extra={"status": "enabled"})

# Number of attempts for hold_slot+generate_raw when a BE map/reduce request
# is preempted by an RT request. The retry loop applies exponential backoff
# (1s, 2s) before the final attempt. Beyond this, the chunk falls back to
# the existing graceful-degradation path (returns None and the orchestrator
# rebuilds with extractive intermediate summaries).
_PREEMPT_RETRY_ATTEMPTS = 3

_UUID = r"[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}"
_ARTICLE_ID_RE = re.compile(_UUID)
_NUMBER_CITATION_RE = re.compile(
    r"[\[［【]\s*(\d{1,3}(?:\s*[,、，]\s*\d{1,3})*)\s*[\]］】]"
)
_ARTICLE_ID_CITATION_RE = re.compile(
    rf"[\[［【(（]\s*((?:article_id\s*[:：]\s*)?{_UUID}"
    rf"(?:\s*[,、，]\s*(?:article_id\s*[:：]\s*)?{_UUID})*)\s*[\]］】)）]"
)

REFERENCE_MARKER_RE = re.compile(r"\[(\d+)\]")
PLACEHOLDER_BULLET_RE = re.compile(r"^\s*(?:\.\.\.|…)(?:\s*\[\d+\])?\s*$")
JAPANESE_CHAR_RE = re.compile(r"[\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff]")
LATIN_CHAR_RE = re.compile(r"[A-Za-z]")


def _is_safe_url_scheme(url: str) -> bool:
    """Verify that a URL uses an explicit http or https scheme."""
    if not isinstance(url, str) or not url.strip():
        return False
    try:
        return urlparse(url.strip()).scheme.lower() in ("http", "https")
    except ValueError:
        return False


def _day_in_japan(published_at: str | None) -> str | None:
    try:
        published = datetime.fromisoformat(published_at or "")
    except ValueError:
        return None
    if published.tzinfo is None:
        published = published.replace(tzinfo=UTC)
    day = published.astimezone(_JST)
    return f"{day.year}年{day.month}月{day.day}日"


class _SourceList:
    """Numbers the articles of a request, so the model cites [n] and code adds the links."""

    def __init__(self, clusters: list[RecapClusterInput]) -> None:
        self._articles: list[RepresentativeSentence] = []
        self._numbers: dict[str, int] = {}
        for cluster in clusters:
            for sentence in cluster.representative_sentences:
                if (
                    sentence.source_url
                    and _is_safe_url_scheme(sentence.source_url)
                    and self.number_of(sentence) is None
                ):
                    self._articles.append(sentence)
                    for key in (sentence.article_id, sentence.source_url):
                        if key:
                            self._numbers.setdefault(key.lower(), len(self._articles))

    def __len__(self) -> int:
        return len(self._articles)

    def number_of(self, sentence: RepresentativeSentence) -> int | None:
        key = sentence.article_id or sentence.source_url
        return self._numbers.get(key.lower()) if key else None

    def article(self, number: int) -> RepresentativeSentence:
        return self._articles[number - 1]

    def normalize_citations(self, text: str) -> str:
        """Rewrite each citation as [n] and drop those that name no article."""

        def markers(numbers: list[int | None]) -> str:
            known = [n for n in numbers if n is not None and 1 <= n <= len(self)]
            return "".join(f"[{n}]" for n in dict.fromkeys(known))

        def from_numbers(match: re.Match[str]) -> str:
            return markers([int(n) for n in re.findall(r"\d+", match.group(1))])

        def from_ids(match: re.Match[str]) -> str:
            ids = _ARTICLE_ID_RE.findall(match.group(1))
            return markers([self._numbers.get(i.lower()) for i in ids])

        text = _NUMBER_CITATION_RE.sub(from_numbers, text)
        text = _ARTICLE_ID_CITATION_RE.sub(from_ids, text)
        text = _ARTICLE_ID_RE.sub("", text)
        return re.sub(r"[ \t]{2,}", " ", text).strip(" \t\n,、")

    def link(self, bullets: list[str]) -> tuple[list[str], list[dict[str, Any]]]:
        """Renumber the cited articles from 1 and return the references they point to."""
        order: dict[int, int] = {}

        def renumber(match: re.Match[str]) -> str:
            return f"[{order.setdefault(int(match.group(1)), len(order) + 1)}]"

        linked: list[str] = []
        for bullet in bullets:
            text = self.normalize_citations(bullet)
            if len(self) == 1 and not REFERENCE_MARKER_RE.search(text):
                text = f"{text} [1]"
            linked.append(REFERENCE_MARKER_RE.sub(renumber, text))

        references = []
        for number, ref_id in order.items():
            article = self.article(number)
            url = article.source_url or ""
            references.append(
                {
                    "id": ref_id,
                    "url": url,
                    "domain": urlparse(url).netloc or url,
                    "article_id": article.article_id,
                }
            )
        return linked, references


def _model_summary_schema() -> dict[str, Any]:
    """The summary shape asked of the model; references are built by code."""
    schema = RecapSummary.model_json_schema()
    del schema["properties"]["references"]
    schema.pop("$defs", None)
    return schema


GEMMA_RECAP_SYSTEM_PROMPT = PromptBuilderFactory.system().build(
    "You are an expert Japanese news editor. "
    "Follow the JSON contract exactly and respond with only the requested JSON object."
)


GENRE_JA_MAP: dict[str, str] = {
    "ai_data": "AI・データ",
    "climate_environment": "気候・環境",
    "consumer_products": "消費・生活用品",
    "consumer_tech": "家電・テクノロジー",
    "culture_arts": "文化・芸術",
    "cybersecurity": "サイバーセキュリティ",
    "diplomacy_security": "外交・安全保障",
    "economics_macro": "マクロ経済",
    "education": "教育",
    "energy_transition": "エネルギー",
    "film_tv": "映画・テレビ",
    "food_cuisine": "食・料理",
    "games_esports": "ゲーム・eスポーツ",
    "health_medicine": "医療・健康",
    "home_living": "住まい・暮らし",
    "industry_logistics": "産業・物流",
    "internet_platforms": "インターネット",
    "labor_workplace": "労働・キャリア",
    "law_crime": "法律・犯罪",
    "life_science": "生命科学",
    "markets_finance": "金融・市場",
    "mobility_automotive": "モビリティ・自動車",
    "music_audio": "音楽・オーディオ",
    "politics_government": "政治",
    "society_demographics": "社会・人口",
    "software_dev": "ソフトウェア開発",
    "space_astronomy": "宇宙・天文",
    "sports": "スポーツ",
    "startups_innovation": "スタートアップ",
    "travel_places": "旅行・観光",
}

_MIN_FALLBACK_SENTENCE_LEN = 20

# Headings, captions and "read more..." teasers do not end like this.
_FINISHED_SENTENCE_RE = re.compile(r"(?<![.])[。．.][」』）)\]】”’\"'\s]*$")


class RecapSummaryUsecase:
    """Generate recap summaries from evidence clusters via LLM."""

    def __init__(
        self,
        config: NewsCreatorConfig,
        llm_provider: LLMProviderPort,
        cache: CachePort | None = None,
    ) -> None:
        self.config = config
        self.llm_provider = llm_provider
        self.cache = cache

        # Load prompt templates (7days default + 3days change-focused)
        prompts_dir = Path(__file__).parent.parent.parent / "prompts"
        with (prompts_dir / "recap_summary.jinja").open(encoding="utf-8") as f:
            self.template_7days = Template(f.read())
        template_3days_path = prompts_dir / "recap_summary_3days.jinja"
        if template_3days_path.exists():
            with template_3days_path.open(encoding="utf-8") as f:
                self.template_3days = Template(f.read())
        else:
            self.template_3days = self.template_7days  # fallback
        # Backward compat alias
        self.template = self.template_7days

    @staticmethod
    def _is_3days_request(request: RecapSummaryRequest) -> bool:
        window_days = getattr(request, "window_days", None)
        return isinstance(window_days, int) and window_days <= _THREE_DAYS_WINDOW_DAYS

    def _max_cluster_section_length(self, request: RecapSummaryRequest) -> int:
        return 8_000 if self._is_3days_request(request) else 12_000

    _NUMERIC_PACKING_PATTERN = re.compile(
        r"(?:\d+(?:[.,]\d+)?\s*(?:%|％|円|ドル|億|千|百|兆|USD|JPY))"
        r"|(?:\$\s*\d+(?:[.,]\d+)?)"
        r"|(?:\b\d{4}[-/年]\d{1,2}[-/月]\d{1,2}(?:日)?\b)"
        r"|(?:\b\d{1,4}年\d{1,2}月\b)"
        r"|(?:\d+(?:\.\d+)?\s*%)",
    )

    @staticmethod
    def _source_domain(url: str | None) -> str | None:
        if not url:
            return None
        try:
            parsed = urlparse(url if "://" in url else f"https://{url}")
        except ValueError:
            return None
        else:
            return parsed.netloc or None

    def _score_sentence_for_packing(
        self,
        sentence: RepresentativeSentence,
        cluster_sentences: list[RepresentativeSentence],
    ) -> float:
        score = 1.0
        if getattr(sentence, "is_centroid", False):
            score += 2.0

        text = getattr(sentence, "text", "") or ""
        if self._NUMERIC_PACKING_PATTERN.search(text):
            score += 1.0

        own_domain = self._source_domain(getattr(sentence, "source_url", None))
        other_domains = {
            self._source_domain(getattr(s, "source_url", None))
            for s in cluster_sentences
            if s is not sentence
        }
        other_domains.discard(None)
        other_domains.discard(own_domain)
        if own_domain and other_domains:
            score += 0.5

        return score

    def _resolve_generation_temperature(self, request: RecapSummaryRequest) -> float:
        if request.options and request.options.temperature is not None:
            return float(request.options.temperature)
        if self._is_3days_request(request):
            return float(self._config_float("recap_summary_temperature", 0.0))
        return float(self.config.llm_temperature)

    def _wrap_gemma_prompt(
        self, prompt_body: str, system_prompt: str = GEMMA_RECAP_SYSTEM_PROMPT
    ) -> str:
        return wrap_gemma_prompt(user_prompt=prompt_body, system_prompt=system_prompt)

    async def generate_summary(
        self, request: RecapSummaryRequest
    ) -> RecapSummaryResponse:
        """Produce structured summary JSON from clustering evidence."""
        if not request.clusters:
            msg = "clusters must not be empty"
            raise ValueError(msg)

        # Try to get from cache first
        cache_key = self._generate_cache_key(request)
        cached_response = await self._get_cached_response(cache_key)
        if cached_response is not None:
            logger.info(
                "Returning cached recap summary",
                extra={"job_id": str(request.job_id), "genre": request.genre},
            )
            return cached_response

        max_bullets = self._resolve_max_bullets(request)
        temperature_override = self._resolve_generation_temperature(request)

        if self._should_bypass_llm(request):
            logger.info(
                "Bypassing LLM for low-evidence recap request",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "window_days": request.window_days,
                },
            )
            response = self._create_low_evidence_response(request)
            await self._cache_response(cache_key, response)
            return response

        # Check if hierarchical summarization is needed
        cluster_section_length = self._estimate_cluster_section_length(request)
        use_hierarchical = (
            cluster_section_length > self.config.hierarchical_threshold_chars
            or len(request.clusters) > self.config.hierarchical_threshold_clusters
        )

        if use_hierarchical:
            logger.info(
                "Using hierarchical summarization (map-reduce)",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "cluster_section_length": cluster_section_length,
                    "cluster_count": len(request.clusters),
                },
            )
            response = await self._generate_hierarchical_summary(
                request, max_bullets, temperature_override
            )
            if not response.metadata.is_degraded:
                await self._cache_response(cache_key, response)
            return response

        # Single-shot summarization for smaller inputs
        response = await self._generate_single_shot_summary(
            request, max_bullets, temperature_override, _SourceList(request.clusters)
        )
        if not response.metadata.is_degraded:
            await self._cache_response(cache_key, response)
        return response

    async def generate_batch_summary(
        self, batch_request: BatchRecapSummaryRequest
    ) -> BatchRecapSummaryResponse:
        """Process multiple recap summary requests in parallel.

        This method reduces the "chatty microservices" anti-pattern by allowing
        multiple genres to be processed in a single HTTP request.

        Args:
            batch_request: Contains a list of individual recap summary requests

        Returns:
            BatchRecapSummaryResponse with successful responses and any errors
        """
        logger.info(
            "Processing batch recap summary request",
            extra={"request_count": len(batch_request.requests)},
        )

        # Throttle parallel execution to avoid saturating the LLM queue
        batch_semaphore = asyncio.Semaphore(
            min(3, self.config.ollama_request_concurrency)
        )

        async def throttled_request(
            req: RecapSummaryRequest,
        ) -> RecapSummaryResponse | BatchRecapSummaryError:
            async with batch_semaphore:
                return await self._generate_summary_with_error_handling(req)

        tasks = [throttled_request(req) for req in batch_request.requests]

        # TaskGroup: fail-fast on unexpected exceptions; per-request errors are
        # returned as BatchRecapSummaryError from _generate_summary_with_error_handling.
        async with asyncio.TaskGroup() as tg:
            task_handles = [tg.create_task(t) for t in tasks]
        results = [t.result() for t in task_handles]

        # Separate successful responses from errors
        responses: list[RecapSummaryResponse] = []
        errors: list[BatchRecapSummaryError] = []

        for _req, result in zip(batch_request.requests, results, strict=True):
            if isinstance(result, BatchRecapSummaryError):
                errors.append(result)
            else:
                responses.append(result)

        logger.info(
            "Batch recap summary completed",
            extra={
                "total_requests": len(batch_request.requests),
                "successful": len(responses),
                "failed": len(errors),
            },
        )

        return BatchRecapSummaryResponse(responses=responses, errors=errors)

    async def _generate_summary_with_error_handling(
        self, request: RecapSummaryRequest
    ) -> RecapSummaryResponse | BatchRecapSummaryError:
        """Generate a summary with error handling for batch processing.

        Args:
            request: Individual recap summary request

        Returns:
            Either the successful response or an error object
        """
        try:
            return await self.generate_summary(request)
        except (
            Exception
        ) as e:  # batch item error boundary returning BatchRecapSummaryError
            logger.warning(
                "Failed to generate summary in batch",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "error": str(e),
                    "error_type": type(e).__name__,
                },
                exc_info=True,
            )
            return BatchRecapSummaryError(
                job_id=request.job_id,
                genre=request.genre,
                error="summary_generation_failed",
            )

    def _should_bypass_llm(self, request: RecapSummaryRequest) -> bool:
        if request.window_days is None or request.window_days > _THREE_DAYS_WINDOW_DAYS:
            return False

        min_sources = max(1, self._config_int("recap_min_source_articles_for_llm", 1))
        min_sentences = max(
            1, self._config_int("recap_min_representative_sentences_for_llm", 2)
        )

        distinct_sources, representative_sentence_count = self._count_request_evidence(
            request
        )
        if representative_sentence_count < min_sentences:
            return True
        return bool(distinct_sources and distinct_sources < min_sources)

    def _count_request_evidence(self, request: RecapSummaryRequest) -> tuple[int, int]:
        source_keys = set()
        representative_sentence_count = 0

        for cluster in request.clusters:
            for sentence in cluster.representative_sentences:
                representative_sentence_count += 1
                key = sentence.article_id or sentence.source_url
                if key:
                    source_keys.add(key)

        return len(source_keys), representative_sentence_count

    def _config_int(self, name: str, default: int) -> int:
        value = getattr(self.config, name, default)
        if isinstance(value, bool):
            return int(value)
        if isinstance(value, int):
            return value
        if isinstance(value, float):
            return int(value)
        if isinstance(value, str):
            try:
                return int(value)
            except ValueError:
                return default
        return default

    def _config_float(self, name: str, default: float) -> float:
        value = getattr(self.config, name, default)
        if isinstance(value, (int, float)) and not isinstance(value, bool):
            return float(value)
        if isinstance(value, str):
            try:
                return float(value)
            except ValueError:
                return default
        return default

    async def _generate_chunk_summary(
        self,
        task: _ChunkSummaryTask,
    ) -> IntermediateSummary | None:
        """Generate an intermediate summary for a single chunk.

        Uses hold_slot() + generate_raw() on the local gateway with preemption retry.
        """
        logger.debug(
            "Map phase: Processing chunk",
            extra={
                "job_id": str(task.request.job_id),
                "genre": task.request.genre,
                "chunk_index": task.chunk_idx + 1,
                "total_chunks": task.total_chunks,
                "clusters_in_chunk": len(task.chunk_clusters),
            },
        )

        # Create a temporary request for this chunk
        chunk_request = RecapSummaryRequest(
            job_id=task.request.job_id,
            genre=task.request.genre,
            clusters=task.chunk_clusters,
            genre_highlights=None,
            options=task.request.options,
            window_days=task.request.window_days,
        )
        chunk_prompt = self._build_prompt(
            chunk_request,
            max_bullets=4,
            intermediate=True,
            sources=_SourceList(task.request.clusters),
        )

        try:
            llm_response = await self._hold_slot_generate_raw_with_preempt_retry(
                chunk_prompt,
                num_predict=self.config.recap_summary_num_predict // 2,
                output_format=task.json_schema,
                options=task.llm_options,
            )
            return self._parse_intermediate_summary_json(
                llm_response.response, task.request
            )
        except Exception as e:  # noqa: BLE001 - chunk failure degrades gracefully by skipping the chunk
            logger.warning(
                "Failed to generate intermediate summary for chunk, skipping",
                extra={
                    "job_id": str(task.request.job_id),
                    "genre": task.request.genre,
                    "chunk_index": task.chunk_idx + 1,
                    "error": str(e),
                },
            )
            return None

    def _estimate_cluster_section_length(self, request: RecapSummaryRequest) -> int:
        """Estimate the character length of cluster section for prompt."""
        if request.genre_highlights:
            # If highlights are provided, they will be used instead
            return 0

        sources = _SourceList(request.clusters)
        return sum(
            len(self._format_cluster_block(cluster, sources)) + 2
            for cluster in request.clusters
        )

    async def _generate_hierarchical_summary(
        self,
        request: RecapSummaryRequest,
        max_bullets: int,
        temperature_override: float | None,
    ) -> RecapSummaryResponse:
        """Generate summary using hierarchical (map-reduce) approach with recursive reduce."""
        start_time = time.monotonic()
        # Map phase: Split clusters into chunks and summarize each in parallel
        chunks = self._split_clusters_into_chunks(request.clusters)

        json_schema_intermediate = IntermediateSummary.model_json_schema()
        llm_options = {}
        if temperature_override is not None:
            llm_options["temperature"] = float(temperature_override)
        else:
            llm_options["temperature"] = float(self.config.llm_temperature)

        logger.info(
            "Map phase: Processing chunks in parallel",
            extra={
                "job_id": str(request.job_id),
                "genre": request.genre,
                "total_chunks": len(chunks),
            },
        )

        # Throttle map phase concurrency to prevent queue saturation
        map_semaphore = asyncio.Semaphore(
            min(3, self.config.ollama_request_concurrency)
        )

        async def throttled_chunk_summary(
            chunk_idx: int, chunk_clusters: list[RecapClusterInput]
        ) -> IntermediateSummary | None:
            async with map_semaphore:
                return await self._generate_chunk_summary(
                    _ChunkSummaryTask(
                        request=request,
                        chunk_idx=chunk_idx,
                        chunk_clusters=chunk_clusters,
                        json_schema=json_schema_intermediate,
                        llm_options=llm_options,
                        total_chunks=len(chunks),
                    )
                )

        map_tasks = [
            throttled_chunk_summary(chunk_idx, chunk_clusters)
            for chunk_idx, chunk_clusters in enumerate(chunks)
        ]

        async with asyncio.TaskGroup() as tg:
            map_handles = [tg.create_task(t) for t in map_tasks]
        map_results = [t.result() for t in map_handles]

        # Collect successful intermediate summaries
        intermediate_summaries: list[IntermediateSummary] = [
            result for result in map_results if result is not None
        ]
        dropped_map_chunks = len(chunks) - len(intermediate_summaries)
        if dropped_map_chunks > 0 and intermediate_summaries:
            logger.warning(
                "Map phase completed with partial chunk failures",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "total_chunks": len(chunks),
                    "succeeded_chunks": len(intermediate_summaries),
                    "dropped_chunks": dropped_map_chunks,
                },
            )

        if not intermediate_summaries:
            # Fallback if all map phases failed
            response = self._create_fallback_from_clusters(request)
            reduce_depth = 0
        else:
            # Reduce phase: Combine intermediate summaries into final summary (recursive if needed)
            response, reduce_depth = await self._recursive_reduce_phase(
                intermediate_summaries,
                request,
                _ReducePhaseParams(
                    max_bullets=max_bullets,
                    temperature_override=temperature_override,
                    llm_options=llm_options,
                ),
            )
            if dropped_map_chunks > 0 and not response.metadata.is_degraded:
                response = response.model_copy(
                    update={
                        "metadata": response.metadata.model_copy(
                            update={
                                "is_degraded": True,
                                "degradation_reason": "map_chunks_partial",
                            }
                        )
                    }
                )

        # Single aggregate INFO log for the whole job, replacing the need to
        # infer job shape from per-round-trip logs scattered across dozens of
        # chunk/reduce calls. cache_hit is always False here -- generate_summary()
        # already returns early on a cache hit before reaching this method.
        logger.info(
            "Hierarchical summary job completed",
            extra={
                "job_id": str(request.job_id),
                "genre": request.genre,
                "chunk_count": len(chunks),
                "reduce_depth": reduce_depth,
                "total_wall_time_seconds": round(time.monotonic() - start_time, 3),
                "cache_hit": False,
            },
        )
        return response

    async def _recursive_reduce_phase(
        self,
        summaries: list[IntermediateSummary],
        request: RecapSummaryRequest,
        params: _ReducePhaseParams,
    ) -> tuple[RecapSummaryResponse, int]:
        """Recursively reduce summaries until they fit in 12K context."""
        max_reduce_chars = getattr(self.config, "recursive_reduce_max_chars", 10_000)
        max_recursion_depth = getattr(self.config, "recursive_reduce_max_depth", 3)

        # Combine all bullets from intermediate summaries
        combined_bullets = []
        for s in summaries:
            combined_bullets.extend(s.bullets)
        combined_text = "\n".join(combined_bullets)

        logger.info(
            "Reduce phase: Evaluating intermediate summaries",
            extra={
                "job_id": str(request.job_id),
                "genre": request.genre,
                "intermediate_count": len(summaries),
                "combined_length": len(combined_text),
                "max_reduce_chars": max_reduce_chars,
                "depth": params.depth,
            },
        )

        # If combined text fits within limit or max depth reached, do final reduce
        if (
            len(combined_text) <= max_reduce_chars
            or params.depth >= max_recursion_depth
        ):
            response = await self._final_reduce(
                summaries,
                request,
                params.max_bullets,
                params.temperature_override,
            )
            return response, params.depth

        # Recursive reduce: Split summaries into groups and reduce each
        logger.info(
            "Recursive reduce: Intermediate summaries too large, splitting",
            extra={
                "job_id": str(request.job_id),
                "genre": request.genre,
                "combined_length": len(combined_text),
                "depth": params.depth,
            },
        )

        # Split summaries into 2-3 groups
        num_groups = min(3, max(2, len(summaries) // 2))
        chunk_size = len(summaries) // num_groups + (
            1 if len(summaries) % num_groups else 0
        )
        summary_groups = [
            summaries[i : i + chunk_size] for i in range(0, len(summaries), chunk_size)
        ]

        # Reduce each group in parallel
        json_schema_intermediate = IntermediateSummary.model_json_schema()
        reduce_tasks = [
            self._reduce_group(
                group, request, params.llm_options, json_schema_intermediate
            )
            for group in summary_groups
        ]

        async with asyncio.TaskGroup() as tg:
            reduce_handles = [tg.create_task(t) for t in reduce_tasks]
        reduced_results = [t.result() for t in reduce_handles]

        # Collect successful reduced summaries
        reduced_summaries: list[IntermediateSummary] = [
            result
            for result in reduced_results
            if result is not None and isinstance(result, IntermediateSummary)
        ]
        dropped_groups = len(summary_groups) - len(reduced_summaries)
        if dropped_groups > 0:
            logger.warning(
                "Recursive reduce completed with dropped groups",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "depth": params.depth,
                    "total_groups": len(summary_groups),
                    "succeeded_groups": len(reduced_summaries),
                    "dropped_groups": dropped_groups,
                },
            )

        if not reduced_summaries:
            # Fallback: use original summaries and do final reduce anyway
            logger.warning(
                "Recursive reduce failed, falling back to final reduce",
                extra={"job_id": str(request.job_id), "genre": request.genre},
            )
            response = await self._final_reduce(
                summaries,
                request,
                params.max_bullets,
                params.temperature_override,
            )
            if not response.metadata.is_degraded:
                response = response.model_copy(
                    update={
                        "metadata": response.metadata.model_copy(
                            update={
                                "is_degraded": True,
                                "degradation_reason": "reduce_groups_partial",
                            }
                        )
                    }
                )
            return response, params.depth

        # Recurse with reduced summaries
        response, final_depth = await self._recursive_reduce_phase(
            reduced_summaries,
            request,
            _ReducePhaseParams(
                max_bullets=params.max_bullets,
                temperature_override=params.temperature_override,
                llm_options=params.llm_options,
                depth=params.depth + 1,
            ),
        )
        if dropped_groups > 0 and not response.metadata.is_degraded:
            response = response.model_copy(
                update={
                    "metadata": response.metadata.model_copy(
                        update={
                            "is_degraded": True,
                            "degradation_reason": "reduce_groups_partial",
                        }
                    )
                }
            )
        return response, final_depth

    async def _reduce_group(
        self,
        group: list[IntermediateSummary],
        request: RecapSummaryRequest,
        llm_options: dict[str, Any],
        json_schema: dict[str, Any],
    ) -> IntermediateSummary | None:
        """Reduce a group of intermediate summaries into one.

        Uses hold_slot() + generate_raw() on the local gateway with preemption retry.

        Args:
            group: List of intermediate summaries in this group
            request: Original recap summary request
            llm_options: LLM generation options
            json_schema: JSON schema for intermediate summary

        Returns:
            Reduced IntermediateSummary or None if failed
        """
        # Combine bullets from group
        combined_bullets = []
        for s in group:
            combined_bullets.extend(s.bullets)

        reduce_prompt = self._build_reduce_group_prompt(request, combined_bullets)

        try:
            llm_response = await self._hold_slot_generate_raw_with_preempt_retry(
                reduce_prompt,
                num_predict=self.config.recap_summary_num_predict // 2,
                output_format=json_schema,
                options=llm_options,
            )
            return self._parse_intermediate_summary_json(llm_response.response, request)
        except Exception as e:  # noqa: BLE001 - group reduce failure degrades gracefully by dropping the group
            logger.warning(
                "Failed to reduce group in recursive reduce",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "error": str(e),
                },
            )
            return None

    async def _hold_slot_generate_raw_with_preempt_retry(
        self,
        prompt: str,
        *,
        num_predict: int,
        output_format: dict[str, Any],
        options: dict[str, Any],
    ) -> LLMGenerateResponse:
        """Acquire a BE slot and run generate_raw, retrying when an RT request preempts.

        PreemptedException is not a permanent failure — it signals that an RT
        request bumped the BE work mid-flight. Re-acquiring a slot and replaying
        the prompt usually succeeds. Up to ``_PREEMPT_RETRY_ATTEMPTS`` total
        attempts are made with exponential backoff (1s, 2s) before the
        exception propagates to the caller's graceful-degradation path.
        """
        last_exc: BaseException | None = None
        for attempt in range(_PREEMPT_RETRY_ATTEMPTS):
            try:
                async with self.llm_provider.hold_slot(is_high_priority=False) as (
                    _wait_time,
                    cancel_event,
                    task_id,
                ):
                    return await self.llm_provider.generate_raw(
                        prompt,
                        cancel_event=cancel_event,
                        task_id=task_id,
                        num_predict=num_predict,
                        format=output_format,
                        options=options,
                    )
            except PreemptedException as exc:
                last_exc = exc
                if attempt + 1 >= _PREEMPT_RETRY_ATTEMPTS:
                    raise
                backoff = 2**attempt
                logger.info(
                    "Preempted during generate_raw, retrying after backoff",
                    extra={"attempt": attempt + 1, "backoff_seconds": backoff},
                )
                await asyncio.sleep(backoff)
        # Defensive: the loop must have either returned or raised.
        raise (
            last_exc
            if last_exc is not None
            else RuntimeError("preempt retry loop exited without result")
        )

    def _build_reduce_group_prompt(
        self,
        request: RecapSummaryRequest,
        combined_bullets: list[str],
    ) -> str:
        bullet_target = "2〜3" if self._is_3days_request(request) else "3〜4"
        bullets_text = "\n".join(f"- {bullet}" for bullet in combined_bullets)
        prompt_body = textwrap.dedent(
            f"""
            以下の要点リストを {bullet_target} 項目に統合・要約してください。

            ### 必須契約
            - 出力は JSON オブジェクト 1 つのみ。
            - Markdown、説明文、前置きは禁止。
            - `language` は必ず `"ja"`。
            - `bullets` は placeholder を禁止し、すべて完結した日本語にする。
            - 出典マーカー `[n]` がある場合は必ず保持する。
            - 企業名・サービス名・固有名詞・数値は落とさない。
            - 関連する変化は統合してもよいが、無関係な話題は混ぜない。

            ### Schema Mirror
            {{
              "bullets": [
                "要約1 [1]",
                "要約2 [2]"
              ],
              "language": "ja"
            }}

            ### 不正な例
            {{
              "bullets": ["..."],
              "language": "en"
            }}

            ### 入力要点
            {bullets_text}

            ### 出力
            JSON オブジェクトのみを返してください。
            """
        ).strip()
        return self._wrap_gemma_prompt(prompt_body)

    async def _final_reduce(
        self,
        summaries: list[IntermediateSummary],
        request: RecapSummaryRequest,
        max_bullets: int,
        temperature_override: float | None,
    ) -> RecapSummaryResponse:
        """Perform final reduce to create the summary response.

        Args:
            summaries: Intermediate summaries to combine
            request: Original recap summary request
            max_bullets: Maximum number of bullets
            temperature_override: Optional temperature override

        Returns:
            Final RecapSummaryResponse
        """
        logger.info(
            "Final reduce phase: Combining intermediate summaries",
            extra={
                "job_id": str(request.job_id),
                "genre": request.genre,
                "intermediate_count": len(summaries),
            },
        )

        # Convert intermediate summaries to highlights format
        reduce_highlights = [
            RepresentativeSentence(
                text=bullet,
                published_at=None,
                source_url=None,
                article_id=None,
                is_centroid=False,
            )
            for inter_summary in summaries
            for bullet in inter_summary.bullets
        ]

        # Create a dummy cluster to satisfy Pydantic validation
        # The genre_highlights will be used for the actual summarization
        dummy_cluster = RecapClusterInput(
            cluster_id=0,
            representative_sentences=[
                RepresentativeSentence(
                    text="(Hierarchical reduce - see genre_highlights)",
                    is_centroid=True,
                )
            ],
            top_terms=[],
        )

        # Create reduce request with highlights
        reduce_request = RecapSummaryRequest(
            job_id=request.job_id,
            genre=request.genre,
            clusters=[dummy_cluster],  # Dummy cluster to satisfy validation
            genre_highlights=reduce_highlights,
            options=request.options,
            window_days=request.window_days,
        )

        # Use single-shot path for final reduce
        return await self._generate_single_shot_summary(
            reduce_request,
            max_bullets,
            temperature_override,
            _SourceList(request.clusters),
        )

    def _split_clusters_into_chunks(self, clusters: list) -> list[list]:
        """Split clusters into chunks that fit within max_chunk_chars with overlap.

        Uses overlap to preserve context between chunks, preventing information
        loss at chunk boundaries. The overlap ratio is configured via
        hierarchical_chunk_overlap_ratio (default 15%).
        """
        if not clusters:
            return []

        max_chars = self.config.hierarchical_chunk_max_chars
        overlap_ratio = getattr(self.config, "hierarchical_chunk_overlap_ratio", 0.15)

        # Calculate cluster lengths
        sources = _SourceList(clusters)
        cluster_lengths = [
            len(self._format_cluster_block(cluster, sources)) + 2
            for cluster in clusters
        ]

        chunks: list[list] = []
        current_chunk: list = []
        current_length = 0
        chunk_start_idx = 0

        for idx, cluster in enumerate(clusters):
            cluster_length = cluster_lengths[idx]

            if current_length + cluster_length > max_chars and current_chunk:
                chunks.append(current_chunk)

                # Calculate overlap: include trailing clusters from previous chunk
                overlap_chars = int(max_chars * overlap_ratio)
                overlap_clusters: list = []
                overlap_length = 0

                # Add clusters from end of previous chunk for overlap
                for j in range(len(current_chunk) - 1, -1, -1):
                    overlap_idx = chunk_start_idx + j
                    if overlap_length + cluster_lengths[overlap_idx] <= overlap_chars:
                        overlap_clusters.insert(0, current_chunk[j])
                        overlap_length += cluster_lengths[overlap_idx]
                    else:
                        break

                # Start new chunk with overlap clusters
                current_chunk = [*overlap_clusters, cluster]
                current_length = overlap_length + cluster_length
                chunk_start_idx = idx - len(overlap_clusters)
            else:
                current_chunk.append(cluster)
                current_length += cluster_length

        if current_chunk:
            chunks.append(current_chunk)

        return (
            chunks if chunks else [[c] for c in clusters]
        )  # At least one chunk per cluster if needed

    def _build_chat_messages(
        self,
        request: RecapSummaryRequest,
        max_bullets: int,
        sources: _SourceList | None = None,
    ) -> list[dict[str, str]]:
        """Build chat messages for /api/chat (no manual turn tokens)."""
        prompt_body, _ = self._render_prompt_body(request, max_bullets, sources=sources)
        return [
            {"role": "system", "content": GEMMA_RECAP_SYSTEM_PROMPT},
            {"role": "user", "content": prompt_body},
        ]

    @staticmethod
    def _extract_chat_content(raw_response: object) -> str:
        if not isinstance(raw_response, dict):
            msg = "chat_generate returned non-dict response"
            raise TypeError(msg)
        content = raw_response.get("message", {}).get("content")
        if not isinstance(content, str):
            msg = "chat_generate response missing message.content string"
            raise TypeError(msg)
        return content

    async def _call_llm_for_recap(
        self,
        messages: list[dict[str, str]],
        json_schema: dict[str, Any],
        llm_options: dict[str, Any],
    ) -> LLMGenerateResponse:
        """Call LLM via /api/chat (think enabled) with generate() fallback.

        Prefers chat_generate() for correct format constraint enforcement
        with Gemma 4 thinking mode (Ollama #15260 workaround).
        Falls back to generate() for backward compatibility.
        """
        try:
            chat_payload: dict[str, Any] = {
                "model": self.config.model_name,
                "messages": messages,
                "format": json_schema,
                "options": llm_options,
            }
            # Recap is a batch job: it must not consume the RT slots reserved
            # for interactive Ask Augur chat (see ADR 140 / HybridPrioritySemaphore).
            raw_response = await self.llm_provider.chat_generate(
                chat_payload, priority="low"
            )
            content = self._extract_chat_content(raw_response)
            return LLMGenerateResponse(
                response=content,
                model=raw_response.get("model", self.config.model_name),
                prompt_eval_count=raw_response.get("prompt_eval_count", 0),
                eval_count=raw_response.get("eval_count", 0),
                total_duration=raw_response.get("total_duration", 0),
            )
        except (NotImplementedError, TypeError) as err:
            # Fallback: use generate() with raw prompt (legacy path)
            opts = {**llm_options}
            num_predict = opts.pop("num_predict", self.config.recap_summary_num_predict)
            prompt = self._wrap_gemma_prompt(messages[1]["content"])
            result = await self.llm_provider.generate(
                prompt,
                num_predict=num_predict,
                format=json_schema,
                options=opts,
            )
            if not isinstance(result, LLMGenerateResponse):
                msg = "Expected specific type"
                raise TypeError(msg) from err
            return result

    @staticmethod
    def _compute_attempt_sampling(
        base_temperature: float, attempt: int, *, is_3days: bool
    ) -> tuple[float, float]:
        current_temp = base_temperature
        # Use lower repeat_penalty for recap to avoid EOS bias (ADR-632 insight)
        current_repeat_penalty = 1.0
        if attempt > 0:
            if not is_3days:
                current_temp = max(0.05, base_temperature - (0.05 * attempt))
            current_repeat_penalty = min(1.2, current_repeat_penalty + (0.05 * attempt))
        return current_temp, current_repeat_penalty

    def _build_repair_messages(
        self,
        request: RecapSummaryRequest,
        max_bullets: int,
        raw_response: str,
        issues: list[str],
        sources: _SourceList,
    ) -> list[dict[str, str]]:
        repair_body = self._build_repair_prompt_body(
            request,
            max_bullets,
            raw_response,
            issues,
            sources,
        )
        return [
            {"role": "system", "content": GEMMA_RECAP_SYSTEM_PROMPT},
            {"role": "user", "content": repair_body},
        ]

    @staticmethod
    def _material_length(request: RecapSummaryRequest) -> int:
        sentences = request.genre_highlights or [
            sentence
            for cluster in request.clusters
            for sentence in cluster.representative_sentences
        ]
        return sum(len(sentence.text) for sentence in sentences)

    def _check_bullet_length_gate(
        self,
        request: RecapSummaryRequest,
        bullets: list[str],
        attempt: int,
        max_retries: int,
    ) -> RuntimeError | None:
        if not bullets:
            return None
        # A quarter of the material is as much as a retry can reasonably ask for.
        min_avg = min(
            self._config_int("recap_min_avg_bullet_length", 150),
            self._material_length(request) // (4 * len(bullets)),
        )
        avg_bullet_len = sum(len(b) for b in bullets) / len(bullets)
        if avg_bullet_len < min_avg and attempt < max_retries:
            logger.warning(
                "Recap bullets too short, will retry",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "attempt": attempt + 1,
                    "avg_bullet_length": avg_bullet_len,
                    "min_required": min_avg,
                },
            )
            return RuntimeError(
                f"Bullets too short (avg: {avg_bullet_len:.0f} < {min_avg})"
            )
        return None

    def _build_single_shot_response(
        self,
        request: RecapSummaryRequest,
        summary_payload: dict[str, Any],
        llm_response: LLMGenerateResponse,
        current_temp: float | None,
        json_validation_error_count: int,
    ) -> RecapSummaryResponse:
        summary = RecapSummary(**summary_payload)
        metadata = RecapSummaryMetadata(
            model=llm_response.model,
            temperature=current_temp
            if current_temp is not None
            else self.config.llm_temperature,
            prompt_tokens=llm_response.prompt_eval_count,
            completion_tokens=llm_response.eval_count,
            processing_time_ms=self._nanoseconds_to_milliseconds(
                llm_response.total_duration
            ),
            json_validation_errors=json_validation_error_count,
            summary_length_bullets=len(summary.bullets),
        )
        return RecapSummaryResponse(
            job_id=request.job_id,
            genre=request.genre,
            summary=summary,
            metadata=metadata,
        )

    def _single_shot_fallback_response(
        self,
        request: RecapSummaryRequest,
        last_error: RuntimeError | None,
        sources: _SourceList,
    ) -> RecapSummaryResponse:
        if request.genre_highlights:
            logger.warning(
                "Falling back to genre highlights due to LLM failure",
                extra={"job_id": str(request.job_id), "genre": request.genre},
            )
            return self._create_fallback_response(request, sources)

        if request.clusters:
            logger.warning(
                "Falling back to cluster representatives due to LLM failure",
                extra={"job_id": str(request.job_id), "genre": request.genre},
            )
            return self._create_fallback_from_clusters(request)

        if last_error:
            raise last_error
        msg = "Failed to generate recap summary"
        raise RuntimeError(msg)

    def _check_repetition_retry(
        self,
        text: str,
        request: RecapSummaryRequest,
        attempt: int,
        max_retries: int,
        *,
        parsed: bool,
    ) -> RuntimeError | None:
        detect = detect_repetition if parsed else detect_repetition_ignoring_layout
        has_rep, score, patterns = detect(
            text, threshold=self.config.repetition_threshold
        )
        if not (has_rep and attempt < max_retries):
            return None
        log_msg = (
            "Repetition detected in parsed recap summary, will retry"
            if parsed
            else "Repetition detected in recap summary, will retry"
        )
        err_msg = (
            f"Repetition in parsed summary (score: {score:.2f})"
            if parsed
            else f"Repetition detected (score: {score:.2f})"
        )
        logger.warning(
            log_msg,
            extra={
                "job_id": str(request.job_id),
                "genre": request.genre,
                "attempt": attempt + 1,
                "repetition_score": score,
                "patterns": patterns,
            },
        )
        return RuntimeError(err_msg)

    async def _generate_single_shot_summary(
        self,
        request: RecapSummaryRequest,
        max_bullets: int,
        temperature_override: float | None,
        sources: _SourceList,
    ) -> RecapSummaryResponse:
        """Generate summary using single-shot approach via /api/chat with thinking."""
        active_messages = self._build_chat_messages(request, max_bullets, sources)
        is_3days = self._is_3days_request(request)

        base_temperature = (
            float(temperature_override)
            if temperature_override is not None
            else self._resolve_generation_temperature(request)
        )
        max_retries = max(2, self.config.max_repetition_retries)
        remaining_repair_attempts = max(
            0, self._config_int("recap_summary_repair_attempts", 1)
        )
        last_error: RuntimeError | None = None
        json_validation_error_count = 0
        json_schema = _model_summary_schema()

        for attempt in range(max_retries + 1):
            current_temp, current_repeat_penalty = self._compute_attempt_sampling(
                base_temperature, attempt, is_3days=is_3days
            )
            llm_options_retry = {
                "temperature": float(current_temp),
                "repeat_penalty": float(current_repeat_penalty),
                "num_predict": self.config.recap_summary_num_predict,
            }
            llm_response = await self._call_llm_for_recap(
                active_messages, json_schema, llm_options_retry
            )

            raw_rep_err = self._check_repetition_retry(
                llm_response.response, request, attempt, max_retries, parsed=False
            )
            if raw_rep_err is not None:
                last_error = raw_rep_err
                continue

            try:
                summary_payload, parse_errors = self._parse_summary_json(
                    llm_response.response,
                    max_bullets,
                    sources,
                    strict_contract=is_3days,
                )
                json_validation_error_count += parse_errors

                summary_text = (
                    summary_payload.get("title", "")
                    + " "
                    + " ".join(summary_payload.get("bullets", []))
                )
                parsed_rep_err = self._check_repetition_retry(
                    summary_text, request, attempt, max_retries, parsed=True
                )
                if parsed_rep_err is not None:
                    last_error = parsed_rep_err
                    continue

                quality_issues = self._validate_summary_quality(
                    request,
                    summary_payload,
                    has_sources=bool(sources),
                    can_ask_again=remaining_repair_attempts > 0
                    and attempt < max_retries,
                )
                if quality_issues:
                    logger.warning(
                        "Semantic contract violation detected in recap summary",
                        extra={
                            "job_id": str(request.job_id),
                            "genre": request.genre,
                            "attempt": attempt + 1,
                            "issues": quality_issues,
                        },
                    )
                    last_error = RuntimeError("; ".join(quality_issues))
                    json_validation_error_count += len(quality_issues)
                    if remaining_repair_attempts > 0:
                        remaining_repair_attempts -= 1
                        active_messages = self._build_repair_messages(
                            request,
                            max_bullets,
                            llm_response.response,
                            quality_issues,
                            sources,
                        )
                        continue
                    break

                length_err = self._check_bullet_length_gate(
                    request,
                    summary_payload.get("bullets", []),
                    attempt,
                    max_retries,
                )
                if length_err is not None:
                    last_error = length_err
                    continue

                return self._build_single_shot_response(
                    request,
                    summary_payload,
                    llm_response,
                    current_temp,
                    json_validation_error_count,
                )
            except (RuntimeError, ValidationError) as e:
                last_error = e if isinstance(e, RuntimeError) else RuntimeError(str(e))
                if isinstance(e, ValidationError):
                    validation_issues = [err["msg"] for err in e.errors()]
                    json_validation_error_count += len(validation_issues)
                    if remaining_repair_attempts > 0:
                        remaining_repair_attempts -= 1
                        active_messages = self._build_repair_messages(
                            request,
                            max_bullets,
                            llm_response.response,
                            validation_issues,
                            sources,
                        )
                        continue
                if attempt < max_retries:
                    continue
                break

        return self._single_shot_fallback_response(request, last_error, sources)

    def _create_fallback_response(
        self, request: RecapSummaryRequest, sources: _SourceList
    ) -> RecapSummaryResponse:
        """Create a response from genre highlights when LLM generation fails."""
        candidates: list[dict[str, Any]] = []
        for highlight in request.genre_highlights or []:
            cited = REFERENCE_MARKER_RE.findall(
                sources.normalize_citations(highlight.text)
            )
            article = sources.article(int(cited[0])) if cited else highlight
            text = REFERENCE_MARKER_RE.sub("", highlight.text).strip()
            if _FINISHED_SENTENCE_RE.search(text):
                candidates.append(
                    {
                        "text": text,
                        "source_url": article.source_url,
                        "article_id": article.article_id,
                        "topic_label": request.genre.replace("_", " "),
                    }
                )
        return self._create_degraded_response(
            request,
            candidates,
            model_name="extractive-fallback",
            degradation_reason="llm_failed_after_repair",
            json_validation_errors=1,
        )

    def _create_low_evidence_response(
        self, request: RecapSummaryRequest
    ) -> RecapSummaryResponse:
        """Create a degraded response when 3days evidence is too thin for reliable generation."""
        response = self._create_fallback_from_clusters(request)
        return response.model_copy(
            update={
                "metadata": response.metadata.model_copy(
                    update={
                        "model": "low-evidence-extractive",
                        "json_validation_errors": 0,
                        "degradation_reason": "low_evidence_extractive",
                    }
                )
            }
        )

    def _create_fallback_from_clusters(
        self, request: RecapSummaryRequest
    ) -> RecapSummaryResponse:
        """Create a degraded response preserving references and preferring centroids."""
        candidates = self._collect_fallback_candidates_from_clusters(request)
        return self._create_degraded_response(
            request,
            candidates,
            model_name="cluster-fallback",
            degradation_reason="llm_failed_after_repair",
            json_validation_errors=1,
        )

    def _collect_fallback_candidates_from_clusters(
        self,
        request: RecapSummaryRequest,
    ) -> list[dict[str, Any]]:
        max_fallback_bullets = 4 if self._is_3days_request(request) else 7
        sorted_clusters = sorted(
            request.clusters,
            key=lambda c: len(c.representative_sentences),
            reverse=True,
        )

        seen_texts: set[str] = set()

        # Collect all valid sentences, preferring Japanese
        ja_candidates: list[dict[str, Any]] = []
        other_candidates: list[dict[str, Any]] = []

        for cluster in sorted_clusters:
            ordered_sentences = sorted(
                cluster.representative_sentences,
                key=lambda sentence: not sentence.is_centroid,
            )
            topic_label = self._genre_to_japanese(request.genre)
            for sentence in ordered_sentences:
                normalized_text = " ".join(sentence.text.split())
                if not normalized_text or normalized_text in seen_texts:
                    continue
                if len(normalized_text) < _MIN_FALLBACK_SENTENCE_LEN:
                    continue
                if not _FINISHED_SENTENCE_RE.search(normalized_text):
                    continue
                # Filter code-heavy sentences (>30% backticks)
                if normalized_text.count("`") > len(normalized_text) * 0.3:
                    continue
                seen_texts.add(normalized_text)
                entry = {
                    "text": normalized_text,
                    "source_url": sentence.source_url,
                    "article_id": sentence.article_id,
                    "topic_label": topic_label,
                }
                if self._looks_japanese(normalized_text):
                    ja_candidates.append(entry)
                else:
                    other_candidates.append(entry)

        # Prefer Japanese sentences, then fill with others
        return (ja_candidates + other_candidates)[:max_fallback_bullets]

    def _create_degraded_response(
        self,
        request: RecapSummaryRequest,
        candidates: list[dict[str, Any]],
        *,
        model_name: str,
        degradation_reason: str,
        json_validation_errors: int,
    ) -> RecapSummaryResponse:
        references: list[Reference] = []
        bullets: list[str] = []
        ref_id = 1

        for candidate in candidates:
            source_url = candidate.get("source_url")
            article_id = candidate.get("article_id")
            topic_label = str(
                candidate.get("topic_label") or request.genre.replace("_", " ")
            ).strip()
            reference_id: int | None = None
            if isinstance(source_url, str) and _is_safe_url_scheme(source_url):
                reference_id = ref_id
                references.append(
                    Reference(
                        id=ref_id,
                        url=source_url,
                        domain=self._extract_domain(source_url),
                        article_id=article_id,
                    )
                )
                ref_id += 1
            bullets.append(
                self._format_degraded_bullet(
                    request,
                    text=str(candidate.get("text") or "").strip(),
                    topic_label=topic_label or request.genre.replace("_", " "),
                    reference_id=reference_id,
                )
            )

        if not bullets:
            bullets = [
                "関連する更新が確認されたが、要約の自動生成には失敗した。出典の再処理が必要である。"
            ]

        title_suffix = "直近更新" if self._is_3days_request(request) else "主要トピック"
        genre_ja = self._genre_to_japanese(request.genre)
        summary = RecapSummary(
            title=f"{genre_ja}の{title_suffix}",
            bullets=[sanitize_output_markdown(bullet) for bullet in bullets],
            language="ja",
            references=references if references else None,
        )

        metadata = RecapSummaryMetadata(
            model=model_name,
            temperature=0.0,
            prompt_tokens=0,
            completion_tokens=0,
            processing_time_ms=0,
            json_validation_errors=json_validation_errors,
            summary_length_bullets=len(summary.bullets),
            is_degraded=True,
            degradation_reason=degradation_reason,
        )

        return RecapSummaryResponse(
            job_id=request.job_id,
            genre=request.genre,
            summary=summary,
            metadata=metadata,
        )

    def _format_degraded_bullet(
        self,
        request: RecapSummaryRequest,
        *,
        text: str,
        topic_label: str,
        reference_id: int | None,
    ) -> str:
        reference_suffix = f" [{reference_id}]" if reference_id is not None else ""
        if self._looks_japanese(text):
            return f"{text}{reference_suffix}"
        genre_ja = self._genre_to_japanese(request.genre)
        return f"【{genre_ja}】{text}{reference_suffix}"

    @staticmethod
    def _looks_japanese(text: str) -> bool:
        if not text:
            return False
        ja_count = len(JAPANESE_CHAR_RE.findall(text))
        return ja_count / max(len(text), 1) > _LOOKS_JAPANESE_RATIO_THRESHOLD

    @staticmethod
    def _genre_to_japanese(genre: str) -> str:
        base_genre = re.sub(r"_\d+$", "", genre)
        return GENRE_JA_MAP.get(base_genre, genre.replace("_", " "))

    @staticmethod
    def _truncate_fallback_snippet(text: str, max_chars: int = 120) -> str:
        cleaned = " ".join(text.split())
        if len(cleaned) <= max_chars:
            return cleaned
        return cleaned[: max_chars - 1].rstrip() + "…"

    @staticmethod
    def _extract_domain(url: str) -> str:
        try:
            parsed = urlparse(url if "://" in url else f"https://{url}")
            return parsed.netloc or parsed.path.split("/")[0] or url
        except ValueError:
            return url

    @staticmethod
    def _format_cluster_block(cluster: RecapClusterInput, sources: _SourceList) -> str:
        top_terms = ", ".join(cluster.top_terms or []) or "未提示"
        sentence_lines: list[str] = []
        for sentence in cluster.representative_sentences:
            number = sources.number_of(sentence)
            citation = f"[{number}] " if number is not None else ""
            main_point = "[Main Point] " if sentence.is_centroid else ""
            # A footnote mark in the article would read as one of our numbers.
            text = REFERENCE_MARKER_RE.sub("", sentence.text)
            published = _day_in_japan(sentence.published_at)
            dated = f" (公開日: {published})" if published else ""
            sentence_lines.append(f"- {citation}{main_point}{text}{dated}")
        sentences = "\n".join(sentence_lines)
        return textwrap.dedent(
            f"""
            ### Cluster
            Top Terms: {top_terms}
            Representative Sentences:
            {sentences}
            """
        ).strip()

    def _render_prompt_body(
        self,
        request: RecapSummaryRequest,
        max_bullets: int,
        intermediate: bool = False,
        sources: _SourceList | None = None,
    ) -> tuple[str, str]:
        sources = sources or _SourceList(request.clusters)
        max_cluster_section_length = self._max_cluster_section_length(request)

        max_clusters = (
            len(request.clusters)
            if intermediate
            else max(3, min(len(request.clusters), max_bullets + 2))
        )
        cluster_lines: list[str] = []
        cluster_section_length = 0

        for cluster in request.clusters[:max_clusters]:
            cluster_block = self._format_cluster_block(cluster, sources)

            # Check if adding this cluster would exceed the limit
            estimated_length = (
                cluster_section_length + len(cluster_block) + 2
            )  # +2 for "\n\n"
            if cluster_lines and estimated_length > max_cluster_section_length:
                logger.warning(
                    "Cluster section truncated to fit context window",
                    extra={
                        "job_id": str(request.job_id),
                        "genre": request.genre,
                        "clusters_included": len(cluster_lines),
                        "clusters_dropped": len(request.clusters) - len(cluster_lines),
                        "total_clusters": len(request.clusters),
                        "cluster_section_length": cluster_section_length,
                        "max_length": max_cluster_section_length,
                    },
                )
                break

            cluster_lines.append(cluster_block)
            cluster_section_length = estimated_length

        cluster_section = "\n\n".join(cluster_lines)

        # Final truncation if still too long (safety check)
        if len(cluster_section) > max_cluster_section_length:
            original_length = len(cluster_section)
            cluster_section = cluster_section[:max_cluster_section_length]
            logger.warning(
                "Cluster section truncated at final check",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "original_length": original_length,
                    "truncated_length": len(cluster_section),
                    "max_length": max_cluster_section_length,
                },
            )

        # Decide whether to use cluster_section or genre_highlights
        # If genre_highlights is present and we prefer it (e.g. for efficiency), we can suppress cluster_section.
        # However, the prompt template logic handles it:
        # {% if cluster_section %} ... {% else %} ... {% endif %}
        # So passing BOTH might be ambiguous if the template prioritizes one.
        # My template says {% if cluster_section %}, so if I pass it, it uses it.
        # To use highlights, I should NOT pass cluster_section, or update logic.

        # Policy: If genre_highlights are provided, USE THEM and ignore clusters for the prompt context
        # (unless user explicitly wants full clustering, but here we want optimization).
        # Actually, @refine_plan4.md says: "Genre Merge Logic: ... collected into mini-summary... input to LLM".
        # So yes, if highlights exist, we use them.

        render_kwargs: dict[str, Any] = {
            "job_id": str(request.job_id),
            "genre": self._genre_to_japanese(request.genre),
            "max_bullets": max_bullets,
            "intermediate": intermediate,
        }

        if request.genre_highlights:
            sanitized_highlights = []
            for highlight in request.genre_highlights:
                number = sources.number_of(highlight)
                citation = f"[{number}] " if number is not None else ""
                hl_report = wrap_untrusted_content_with_report(
                    f"{citation}{highlight.text}"
                )
                if (
                    hl_report.control_tokens_removed
                    or hl_report.hidden_characters_removed
                    or hl_report.delimiters_removed
                ):
                    logger.warning(
                        "Removed prompt injection artifacts from recap highlight input",
                        extra={
                            "job_id": str(request.job_id),
                            "genre": request.genre,
                            "tokens_removed": hl_report.control_tokens_removed,
                            "hidden_characters_removed": hl_report.hidden_characters_removed,
                            "delimiters_removed": hl_report.delimiters_removed,
                        },
                    )
                sanitized_highlights.append(
                    highlight.model_copy(update={"text": hl_report.text})
                )
            render_kwargs["highlights"] = sanitized_highlights
            render_kwargs["cluster_section"] = None  # Force use of highlights path
        else:
            cs_report = wrap_untrusted_content_with_report(cluster_section)
            if (
                cs_report.control_tokens_removed
                or cs_report.hidden_characters_removed
                or cs_report.delimiters_removed
            ):
                logger.warning(
                    "Removed prompt injection artifacts from recap cluster_section",
                    extra={
                        "job_id": str(request.job_id),
                        "genre": request.genre,
                        "tokens_removed": cs_report.control_tokens_removed,
                        "hidden_characters_removed": cs_report.hidden_characters_removed,
                        "delimiters_removed": cs_report.delimiters_removed,
                    },
                )
            render_kwargs["cluster_section"] = cs_report.text
            render_kwargs["highlights"] = None

        # Select template: 3days change-focused vs 7days deep-dive
        is_3days = self._is_3days_request(request)
        template = self.template_3days if is_3days else self.template_7days
        prompt_body = template.render(**render_kwargs)
        return prompt_body, cluster_section

    def _build_prompt(
        self,
        request: RecapSummaryRequest,
        max_bullets: int,
        intermediate: bool = False,
        sources: _SourceList | None = None,
    ) -> str:
        prompt_body, cluster_section = self._render_prompt_body(
            request,
            max_bullets,
            intermediate=intermediate,
            sources=sources,
        )
        prompt = self._wrap_gemma_prompt(prompt_body)
        prompt_length = len(prompt)
        estimated_tokens = prompt_length // 4  # Rough estimate: 1 token ≈ 4 chars

        # Validate prompt size - detect abnormal amplification
        abnormal_prompt_threshold = 100_000  # characters (>25K tokens)
        if prompt_length > abnormal_prompt_threshold:
            # Check for repetition in the prompt
            has_repetition, repetition_score, repetition_patterns = (
                detect_repetition_ignoring_layout(prompt, threshold=0.3)
            )

            logger.error(
                "ABNORMAL PROMPT SIZE DETECTED in recap_summary_usecase._build_prompt",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "prompt_length": prompt_length,
                    "estimated_tokens": estimated_tokens,
                    "cluster_section_length": len(cluster_section)
                    if cluster_section
                    else 0,
                    "highlights_length": len(str(request.genre_highlights))
                    if request.genre_highlights
                    else 0,
                    "prompt_preview_start": prompt[:500],
                    "prompt_preview_end": prompt[-500:]
                    if prompt_length > _ABNORMAL_PROMPT_PREVIEW_MIN_CHARS
                    else "",
                    "has_repetition": has_repetition,
                    "repetition_score": repetition_score,
                    "repetition_patterns": repetition_patterns,
                },
            )
            # Check if prompt contains repeated content
            if cluster_section and len(cluster_section) * 10 < prompt_length:
                logger.error(
                    "Prompt size is much larger than cluster_section - possible repetition or amplification",
                    extra={
                        "job_id": str(request.job_id),
                        "cluster_section_length": len(cluster_section),
                        "prompt_length": prompt_length,
                        "ratio": prompt_length / len(cluster_section)
                        if cluster_section
                        else 0,
                        "has_repetition": has_repetition,
                        "repetition_score": repetition_score,
                    },
                )
        else:
            logger.info(
                "Recap summary prompt built",
                extra={
                    "job_id": str(request.job_id),
                    "genre": request.genre,
                    "prompt_length": prompt_length,
                    "estimated_tokens": estimated_tokens,
                    "cluster_section_length": len(cluster_section)
                    if cluster_section
                    else 0,
                    "highlights_length": len(str(request.genre_highlights))
                    if request.genre_highlights
                    else 0,
                },
            )

        return prompt

    def _build_repair_prompt_body(
        self,
        request: RecapSummaryRequest,
        max_bullets: int,
        invalid_response: str,
        issues: list[str],
        sources: _SourceList,
    ) -> str:
        """Build repair prompt body (without turn tokens, for /api/chat)."""
        issue_lines = "\n".join(f"- {issue}" for issue in issues)
        truncated_response = invalid_response[:3000]
        base_prompt_body, _ = self._render_prompt_body(
            request, max_bullets, sources=sources
        )
        return (
            f"{base_prompt_body}\n\n"
            "### 修正タスク\n"
            "前回の出力は契約違反でした。入力にない事実を追加せず、"
            "下記の問題だけを修正して JSON オブジェクト 1 つだけを返してください。\n"
            f"{issue_lines}\n\n"
            "### 前回の不正な出力\n"
            f"{truncated_response}\n"
        )

    def _validate_summary_quality(
        self,
        request: RecapSummaryRequest,
        payload: dict[str, Any],
        *,
        has_sources: bool,
        can_ask_again: bool,
    ) -> list[str]:
        is_3days = (
            request.window_days is not None
            and request.window_days <= _THREE_DAYS_WINDOW_DAYS
        )
        if not is_3days:
            return []

        issues: list[str] = []
        title = str(payload.get("title", "")).strip()
        bullets = payload.get("bullets") or []
        language = payload.get("language")

        # Count total representative sentences for thin-evidence detection
        _, total_sentences = self._count_request_evidence(request)
        is_thin_evidence = total_sentences <= _THIN_EVIDENCE_MAX_SENTENCES

        if not title:
            issues.append("title must be a non-empty Japanese string")

        # A missing [n] or thin text is worth another call, never the whole summary.
        min_bullets = 2 if can_ask_again and not is_thin_evidence else 1
        if len(bullets) < min_bullets:
            issues.append(
                f"bullets must contain at least {min_bullets} non-empty items"
            )

        if len(bullets) == 1 and bullets[0].strip() == title:
            issues.append("bullets must not collapse to a title-only fallback")

        if any(self._is_placeholder_bullet(bullet) for bullet in bullets):
            issues.append("bullets must not contain placeholder text such as '... [1]'")

        if language != "ja":
            issues.append("language must be 'ja'")

        japanese_ratio = self._compute_japanese_ratio(" ".join([title, *bullets]))
        min_ja_ratio = self._config_float("recap_ja_ratio_threshold", 0.6)
        if japanese_ratio < min_ja_ratio:
            issues.append(f"Japanese text ratio must be >= {min_ja_ratio:.2f}")
        title_ja_ratio = self._compute_japanese_ratio(title)
        if title and title_ja_ratio < min_ja_ratio:
            issues.append(f"title Japanese text ratio must be >= {min_ja_ratio:.2f}")

        if (
            can_ask_again
            and has_sources
            and any(not REFERENCE_MARKER_RE.search(str(bullet)) for bullet in bullets)
        ):
            issues.append(
                "every 3days bullet must cite at least one [n] from the input"
            )

        min_bullet_chars = (
            _MIN_THREE_DAYS_BULLET_CHARS
            if can_ask_again
            else _MIN_FALLBACK_SENTENCE_LEN
        )
        if any(len(str(bullet).strip()) < min_bullet_chars for bullet in bullets):
            issues.append(
                "3days recap bullets must be substantive, not ultra-short stubs"
            )

        return issues

    def _validate_intermediate_summary_quality(
        self,
        request: RecapSummaryRequest,
        payload: dict[str, Any],
    ) -> list[str]:
        if not self._is_3days_request(request):
            return []

        issues: list[str] = []
        bullets = payload.get("bullets") or []
        language = payload.get("language")

        if language != "ja":
            issues.append("intermediate summary language must be 'ja'")
        if len(bullets) < _MIN_INTERMEDIATE_BULLETS:
            issues.append("intermediate summary must contain at least 2 bullets")
        if any(self._is_placeholder_bullet(str(bullet)) for bullet in bullets):
            issues.append(
                "intermediate summary bullets must not contain placeholder text"
            )

        japanese_ratio = self._compute_japanese_ratio(
            " ".join(str(bullet) for bullet in bullets)
        )
        min_ja_ratio = self._config_float("recap_ja_ratio_threshold", 0.6)
        if japanese_ratio < min_ja_ratio:
            issues.append(
                f"intermediate summary Japanese text ratio must be >= {min_ja_ratio:.2f}"
            )

        return issues

    def _is_placeholder_bullet(self, bullet: str) -> bool:
        return bool(PLACEHOLDER_BULLET_RE.fullmatch(bullet.strip()))

    def _compute_japanese_ratio(self, text: str) -> float:
        japanese_chars = len(JAPANESE_CHAR_RE.findall(text))
        latin_chars = len(LATIN_CHAR_RE.findall(text))
        relevant_chars = japanese_chars + latin_chars
        if relevant_chars == 0:
            return 1.0
        return japanese_chars / relevant_chars

    def _resolve_max_bullets(self, request: RecapSummaryRequest) -> int:
        if request.options and request.options.max_bullets is not None:
            return request.options.max_bullets
        if (
            request.window_days is not None
            and request.window_days <= _THREE_DAYS_WINDOW_DAYS
        ):
            return 7
        return 15

    def _parse_summary_json(
        self,
        content: str,
        max_bullets: int,
        sources: _SourceList,
        *,
        strict_contract: bool = False,
    ) -> tuple[dict[str, Any], int]:
        if not content:
            msg = "LLM returned empty response for recap summary"
            raise RuntimeError(msg)

        # Strip Gemma 4 thinking blocks before JSON parse
        content = _THINKING_BLOCK_RE.sub("", content)

        parse_errors = 0
        try:
            # Structured Outputs should trigger clean JSON, but just in case, straightforward load.
            parsed = json.loads(content)
        except json.JSONDecodeError as exc:
            parse_errors += 1
            logger.warning(
                "Structured Output parsing failed, attempting repair",
                extra={"error": str(exc), "content_preview": content[:200]},
            )
            # Minimal fallback if even structured output fails (rare)
            if json_repair:
                try:
                    repaired_json = json_repair.repair_json(content)
                    parsed = json.loads(repaired_json)
                except ValueError, TypeError, RuntimeError:
                    # If repair fails, we can't do much without heuristics,
                    # but let's assume Structured Outputs generally work.
                    # We could re-introduce heuristics if strictly necessary,
                    # but usually this means the model completely refused or broke.
                    msg = f"Failed to parse structured output: {exc}"
                    raise RuntimeError(msg) from exc
            else:
                msg = f"Failed to parse structured output: {exc}"
                raise RuntimeError(msg) from exc

        if not isinstance(parsed, dict):
            msg = "LLM response must be a JSON object"
            raise RuntimeError(msg)  # noqa: TRY004 - contract raises RuntimeError for malformed JSON shape

        return self._sanitize_summary_payload(
            parsed,
            max_bullets,
            sources,
            strict_contract=strict_contract,
        ), parse_errors

    def _parse_intermediate_summary_json(
        self,
        content: str,
        request: RecapSummaryRequest,
    ) -> IntermediateSummary:
        if not content:
            msg = "LLM returned empty response for intermediate recap summary"
            raise RuntimeError(msg)

        # Strip Gemma 4 thinking blocks before JSON parse
        content = _THINKING_BLOCK_RE.sub("", content)

        try:
            parsed = json.loads(content)
        except json.JSONDecodeError as exc:
            if json_repair:
                repaired_json = json_repair.repair_json(content)
                parsed = json.loads(repaired_json)
            else:
                msg = f"Failed to parse intermediate structured output: {exc}"
                raise RuntimeError(msg) from exc

        if not isinstance(parsed, dict):
            msg = "Intermediate summary response must be a JSON object"
            raise RuntimeError(msg)  # noqa: TRY004 - contract raises RuntimeError for malformed JSON shape

        payload = self._sanitize_intermediate_payload(parsed)
        sources = _SourceList(request.clusters)
        payload["bullets"] = [
            text
            for bullet in payload["bullets"]
            if (text := sources.normalize_citations(bullet))
        ]
        if not payload.get("language") and not self._is_3days_request(request):
            payload["language"] = "ja"
        issues = self._validate_intermediate_summary_quality(request, payload)
        if issues:
            raise RuntimeError("; ".join(issues))

        return IntermediateSummary(**payload)

    def _sanitize_summary_title(
        self, payload: dict[str, Any], *, strict_contract: bool
    ) -> str:
        title = payload.get("title")
        invalid_titles = ["```json", "```", "json", "{", ""]
        if strict_contract:
            title = title.strip()[:200] if isinstance(title, str) else ""
        elif not isinstance(title, str) or title.strip().lower() in invalid_titles:
            bullets = payload.get("bullets", [])
            if bullets and isinstance(bullets[0], str):
                title = self._extract_title_from_bullet(bullets[0])
            else:
                title = "主要トピックのまとめ"

        if not isinstance(title, str) or not title.strip():
            title = "" if strict_contract else "主要トピックのまとめ"
        return sanitize_output_markdown(title).strip()[:200]

    @staticmethod
    def _sanitize_summary_bullets(
        payload: dict[str, Any],
        max_bullets: int,
        title: str,
        *,
        strict_contract: bool,
    ) -> list[str]:
        bullets_field = payload.get("bullets")
        if isinstance(bullets_field, list):
            bullets = [
                str(bullet).strip()
                for bullet in bullets_field
                if isinstance(bullet, (str, int, float)) and str(bullet).strip()
            ]
        else:
            bullets = []

        max_allowed = min(max(1, max_bullets), 15)
        if len(bullets) > max_allowed:
            logger.debug(
                "Trimming recap summary bullets to schema limit",
                extra={
                    "original_count": len(bullets),
                    "trimmed_to": max_allowed,
                },
            )
            bullets = bullets[:max_allowed]

        if not bullets and not strict_contract:
            bullets = [title]
        return bullets

    def _sanitize_summary_payload(
        self,
        payload: dict[str, Any],
        max_bullets: int,
        sources: _SourceList,
        *,
        strict_contract: bool = False,
    ) -> dict[str, Any]:
        summary_section = payload.get("summary")
        if isinstance(summary_section, dict):
            payload = summary_section

        title = self._sanitize_summary_title(payload, strict_contract=strict_contract)
        bullets = self._sanitize_summary_bullets(
            payload, max_bullets, title, strict_contract=strict_contract
        )

        language = payload.get("language")
        if strict_contract:
            language = language.strip() if isinstance(language, str) else ""
        elif not isinstance(language, str) or not language.strip():
            language = "ja"

        final_bullets, references = sources.link(
            [sanitize_output_markdown(bullet)[:1000] for bullet in bullets]
        )

        sanitized: dict[str, Any] = {
            "title": title,
            "bullets": final_bullets,
            "language": language,
        }
        if "source_url" in payload:
            raw_payload_source_url = payload.get("source_url")
            if isinstance(raw_payload_source_url, str) and _is_safe_url_scheme(
                raw_payload_source_url
            ):
                sanitized["source_url"] = raw_payload_source_url
        if references:
            sanitized["references"] = references

        return sanitized

    def _sanitize_intermediate_payload(self, payload: dict[str, Any]) -> dict[str, Any]:
        summary_section = payload.get("summary")
        if isinstance(summary_section, dict):
            payload = summary_section

        bullets_field = payload.get("bullets")
        if isinstance(bullets_field, list):
            bullets = [
                str(bullet).strip()[:1000]
                for bullet in bullets_field
                if isinstance(bullet, (str, int, float)) and str(bullet).strip()
            ]
        else:
            bullets = []

        language = payload.get("language")
        if not isinstance(language, str):
            language = ""

        return {
            "bullets": bullets,
            "language": language.strip(),
        }

    def _extract_title_from_bullet(self, bullet: str) -> str:
        """bulletテキストから適切なタイトルを抽出する"""
        # 最初の句点または45文字までを取得
        for i, char in enumerate(bullet):
            if char in "。、" and _TITLE_PUNCTUATION_MIN_IDX <= i <= _TITLE_MAX_CHARS:
                return bullet[: i + 1]
            if i >= _TITLE_MAX_CHARS:
                return bullet[:_TITLE_MAX_CHARS] + "…"
        return bullet[:_TITLE_MAX_CHARS] if len(bullet) > _TITLE_MAX_CHARS else bullet

    @staticmethod
    def _nanoseconds_to_milliseconds(value: int | None) -> int | None:
        if value is None:
            return None
        try:
            return int(value / 1_000_000)
        except TypeError, ValueError:
            return None

    # ============================================================================
    # Cache Methods
    # ============================================================================

    def _generate_cache_key(self, request: RecapSummaryRequest) -> str:
        """Generate a unique cache key for a recap summary request.

        The key is based on the request content (clusters, genre, options),
        not the job_id, so identical requests return the same cached result.
        """
        # Create a deterministic hash of the request content
        key_data = {
            "genre": request.genre,
            "window_days": request.window_days,
            "clusters": [
                {
                    "cluster_id": c.cluster_id,
                    "sentences": [s.text for s in c.representative_sentences],
                    "top_terms": c.top_terms,
                }
                for c in request.clusters
            ],
            "genre_highlights": [s.text for s in request.genre_highlights]
            if request.genre_highlights
            else None,
            "max_bullets": request.options.max_bullets if request.options else None,
            "temperature": request.options.temperature if request.options else None,
        }
        content_hash = hashlib.sha256(
            json.dumps(key_data, sort_keys=True, ensure_ascii=False).encode()
        ).hexdigest()[:16]

        return f"recap:summary:{request.genre}:{content_hash}"

    async def _get_cached_response(self, cache_key: str) -> RecapSummaryResponse | None:
        """Try to retrieve a cached response.

        Args:
            cache_key: The cache key to look up

        Returns:
            The cached response if found and valid, None otherwise
        """
        if self.cache is None:
            return None

        try:
            cached_json = await self.cache.get(cache_key)
            if cached_json is None:
                return None

            cached_data = json.loads(cached_json)
            return RecapSummaryResponse(**cached_data)
        except (OSError, RuntimeError, ValueError, TypeError) as e:
            logger.warning(
                "Failed to retrieve cached response",
                extra={"cache_key": cache_key, "error": str(e)},
            )
            return None

    async def _cache_response(
        self, cache_key: str, response: RecapSummaryResponse
    ) -> None:
        """Cache a response.

        Args:
            cache_key: The cache key to store under
            response: The response to cache
        """
        if self.cache is None:
            return

        try:
            response_json = response.model_dump_json()
            await self.cache.set(cache_key, response_json)
            logger.debug(
                "Cached recap summary response",
                extra={"cache_key": cache_key},
            )
        except (OSError, RuntimeError, ValueError, TypeError) as e:
            logger.warning(
                "Failed to cache response",
                extra={"cache_key": cache_key, "error": str(e)},
            )
