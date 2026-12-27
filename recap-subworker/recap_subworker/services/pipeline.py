"""Evidence pipeline orchestrating preprocessing, clustering, and selection."""

from __future__ import annotations

import math
import re
import time
import unicodedata
from collections.abc import Sequence
from concurrent.futures import ProcessPoolExecutor
from dataclasses import dataclass

import numpy as np
import structlog
from scipy.cluster.hierarchy import fcluster, linkage

from ..domain import selectors, topics
from ..domain.models import (
    ClusterLabel,
    ClusterStats,
    CorpusClassifierStats,
    CorpusMetadata,
    EvidenceBudget,
    EvidenceCluster,
    EvidenceConstraints,
    EvidenceRequest,
    EvidenceResponse,
    RepresentativeSentence,
    RepresentativeSource,
    WarmupResponse,
    build_response_template,
)
from ..domain.schema import validate_request
from ..infra.config import Settings
from ..infra.telemetry import (
    DEDUP_REMOVED,
    EMBED_SECONDS,
    HDBSCAN_SECONDS,
    MMR_SELECTED,
    REQUEST_EMBED_SENTENCES,
    REQUEST_PROCESS_SECONDS,
)
from ..port.embedder import EmbedderPort
from .clusterer import Clusterer, ClusterResult

_SENTENCE_SPLIT_RE = re.compile(r"(?<=[.!?。！？])\s+")
_FINISHED_SENTENCE_RE = re.compile(r"""(?:[。!?]|(?<!\.)\.)[\s」』)\]】”’"']*$""")
_LOGGER = structlog.get_logger(__name__)
_MIN_DOCUMENTS_PER_GENRE = 3
_SMALL_CORPUS_SENTENCE_THRESHOLD = 10
_MEDIUM_CORPUS_SENTENCE_THRESHOLD = 50
_MIN_CLUSTERS_FOR_MERGE = 2
_MIN_SENTENCE_CHARS = 2
_MIN_VECTORS_FOR_PAIRWISE_SIM = 2
_MIN_COVERAGE_FOR_CONFIDENCE_FILTER = 0.5
_LOW_CONFIDENCE_THRESHOLD = 0.3
_LOW_CLASSIFIER_CONFIDENCE = 0.35
_HIGH_CLASSIFIER_CONFIDENCE = 0.75
_HIGH_CLASSIFIER_COVERAGE = 0.6
_MIN_REPRESENTATIVE_CHARS = 20
_MAX_CODE_SYMBOL_RATIO = 0.3

# URL and email matching patterns (scanned linearly to avoid quadratic backtracking)
_URL_ONLY_PATTERN = re.compile(r"https?://[^\s]+|www\.[^\s]+")
_URL_PREFIX_PATTERN = re.compile(r"https?://|www\.")
_WS_CHAR_PATTERN = re.compile(r"\s")
_EMAIL_LOCAL_CHARS = frozenset(
    "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._%+-"
)
_EMAIL_DOMAIN_CHARS = frozenset("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-")
_EMAIL_DOMAIN_PATTERN = re.compile(r"[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}")
# Punctuation repetition pattern (3+ consecutive identical punctuation marks)
_PUNCT_REPEAT_PATTERN = re.compile(r"([。！？!?])\1{2,}")
# Match what a runtime prints, not single words: "at", "line" and "error" are ordinary English.
_STACK_TRACE_PATTERNS = tuple(
    re.compile(pattern, re.ASCII)
    for pattern in (
        r"Traceback \(most recent call last\)",
        r'File "[^"]+", line \d+',
        r"\bat [\w.$<>/@-]+\((?:[\w$-]+\.\w+:\d+|Native Method|Unknown Source)\)",
        r"\bat (?:[^\s()]+ ){0,4}\(?(?:[^\s()]*\.[A-Za-z]\w*|node:[\w/.-]+):\d+:\d+",
        r"(?:\bat (?:[^\s()]+ ){0,4}\(?<URL>\s*){2}",
        r"\bgoroutine \d+ \[",
        r'^(?:Exception in thread "[^"]*" |Caused by: |Uncaught (?:\(in promise\) )?)?'
        r"(?:panic|fatal error|error|[\w.$]*(?:Error|Exception))"
        r"(?::|$|(?: .*\b(?:at|on)|(?: .*)?,) line \d+\b)",
        r"\b(?:throw new|raise) [\w.$]*(?:Error|Exception)\s?\(",
        r"(?m)^[ \t]*except (?:\( ?)?[\w.]*(?:Error|Exception)\b[^.:\n]{0,80}:",
    )
)


def _find_next_url(text: str, pos: int, cached_end: int) -> tuple[int, int] | None:
    search_from = pos
    while True:
        prefix = _URL_PREFIX_PATTERN.search(text, search_from)
        if prefix is None:
            return None
        start = prefix.start()
        if start < cached_end:
            end = cached_end
        else:
            ws = _WS_CHAR_PATTERN.search(text, prefix.end())
            end = ws.start() if ws is not None else len(text)
            cached_end = end
        if prefix.end() < end:
            return start, end
        search_from = prefix.end()


def _replace_urls_and_emails(text: str) -> str:
    if "@" not in text:
        return _URL_ONLY_PATTERN.sub("<URL>", text)
    parts: list[str] = []
    pos = 0
    length = len(text)
    url = _find_next_url(text, 0, -1)
    at = text.find("@", 0)
    while url is not None or at != -1:
        if at == -1:
            if url is None:
                break
            parts.append(text[pos : url[0]])
            parts.append("<URL>")
            pos = url[1]
            url = _find_next_url(text, pos, url[1])
            continue
        local_start = at
        while local_start > pos and text[local_start - 1] in _EMAIL_LOCAL_CHARS:
            local_start -= 1
        if url is not None and url[0] <= local_start:
            parts.append(text[pos : url[0]])
            parts.append("<URL>")
            pos = url[1]
            url = _find_next_url(text, pos, url[1])
            if at < pos:
                at = text.find("@", pos)
            continue
        if local_start < at:
            dom_end = at + 1
            while dom_end < length and text[dom_end] in _EMAIL_DOMAIN_CHARS:
                dom_end += 1
            dom_match = _EMAIL_DOMAIN_PATTERN.match(text, at + 1, dom_end)
            if dom_match is not None:
                email_end = dom_match.end()
                parts.append(text[pos:local_start])
                parts.append("<EMAIL>")
                pos = email_end
                if url is not None and url[0] < pos:
                    url = _find_next_url(text, pos, url[1])
                at = text.find("@", pos)
                continue
        at = text.find("@", at + 1)
    parts.append(text[pos:])
    return "".join(parts)


def normalize_text(text: str, enable_sudachi: bool = False) -> str:
    """
    Normalize text for embedding generation to reduce noise and improve distance stability.

    Applies:
    - Whitespace normalization (removes excessive newlines/spaces)
    - Unicode normalization (NFKC: full-width to half-width, etc.)
    - URL/email placeholder replacement
    - Punctuation repetition reduction

    Args:
        text: Input text to normalize
        enable_sudachi: If True, apply Sudachi morphological normalization (experimental)

    Returns:
        Normalized text string
    """
    if not text:
        return text

    # Step 1: Unicode normalization (NFKC: full-width to half-width, etc.)
    normalized = unicodedata.normalize("NFKC", text)

    # Step 2: Replace URLs and emails with placeholders
    normalized = _replace_urls_and_emails(normalized)

    # Step 3: Reduce excessive punctuation repetition (e.g., "。。。" -> "。")
    normalized = _PUNCT_REPEAT_PATTERN.sub(r"\1", normalized)

    # Step 4: Whitespace normalization (collapse multiple spaces/newlines to single space)
    normalized = re.sub(r"\s+", " ", normalized)

    # Step 5: Optional Sudachi preprocessing (for dedup/internal representation only)
    if enable_sudachi:
        try:
            from .classifier import (  # noqa: PLC0415 - optional Sudachi tokenizer import deferred unless enable_sudachi=True
                SudachiTokenizer,
            )

            tokenizer = SudachiTokenizer(mode="C")
            # Tokenize and rejoin with spaces (surface form normalization)
            tokens = tokenizer.tokenize(normalized)
            normalized = " ".join(tokens)
        except ImportError:
            _LOGGER.warning("Sudachi not available, skipping morphological normalization")
        except Exception as e:  # noqa: BLE001 - optional Sudachi normalization failure falls back to un-tokenized text
            _LOGGER.warning("Sudachi normalization failed", error=str(e))

    return normalized.strip()


@dataclass
class SentenceRecord:
    text: str
    article_id: str
    url: str | None
    paragraph_idx: int
    sentence_idx: int
    lang: str | None
    tokens_estimate: int


class EvidencePipeline:
    """Top-level orchestrator for the recap evidence workflow."""

    def __init__(
        self,
        *,
        settings: Settings,
        embedder: EmbedderPort,
        process_pool: ProcessPoolExecutor | None,
    ) -> None:
        self.settings = settings
        self.embedder = embedder
        self.clusterer = Clusterer(settings)
        self.process_pool = process_pool

    def _bind_request_logger(self, request: EvidenceRequest) -> structlog.stdlib.BoundLogger:
        logger = _LOGGER.bind(job_id=request.job_id, genre=request.genre)
        if request.telemetry:
            if request.telemetry.request_id:
                logger = logger.bind(request_id=request.telemetry.request_id)
            if request.telemetry.prompt_version:
                logger = logger.bind(prompt_version=request.telemetry.prompt_version)
        return logger

    def _select_clustering_ranges(
        self, count: int
    ) -> tuple[list[int], list[int | None], list[int | None] | None]:
        """Select grid search ranges for HDBSCAN and UMAP based on corpus size."""
        if count < _SMALL_CORPUS_SENTENCE_THRESHOLD:
            return [3, 4, 5], [1, 2, 3], None
        if count < _MEDIUM_CORPUS_SENTENCE_THRESHOLD:
            return [5, 7, 10], [None, 3, 5], [15, 30]
        return [10, 15, 20], [None, 5], [30, 50]

    def _cluster_sentences(
        self,
        sentences: Sequence[SentenceRecord],
        embeddings: np.ndarray,
        request: EvidenceRequest,
        response: EvidenceResponse,
        logger: structlog.stdlib.BoundLogger,
    ) -> ClusterResult:
        classifier_stats = request.metadata.classifier if request.metadata else None
        cluster_params = self._compute_cluster_params(
            len(sentences), request.constraints, classifier_stats
        )
        logger.info(
            "pipeline.cluster.start",
            sentence_count=len(sentences),
            min_cluster_size=cluster_params[0],
            min_samples=cluster_params[1],
        )
        cluster_start = time.perf_counter()

        if request.genre == "other":
            token_counts = np.array([s.tokens_estimate for s in sentences], dtype=int)
            cluster_result = self.clusterer.subcluster_other(embeddings, token_counts=token_counts)
        else:
            mcs_range, ms_range, umap_range = self._select_clustering_ranges(len(sentences))
            cluster_result = self.clusterer.optimize_clustering(
                embeddings,
                min_cluster_size_range=mcs_range,
                min_samples_range=ms_range,
                umap_n_neighbors_range=umap_range if self.settings.enable_umap_auto else None,
                token_counts=np.array([s.tokens_estimate for s in sentences], dtype=int),
            )

        hdbscan_duration = time.perf_counter() - cluster_start
        HDBSCAN_SECONDS.observe(hdbscan_duration)
        response.diagnostics.hdbscan_ms = hdbscan_duration * 1000

        # Merge excessive clusters if > 10
        if cluster_result.labels.size > 0:
            if not cluster_result.found_clusters:
                response.diagnostics.noise_ratio = 1.0
            else:
                cluster_result.labels = self._merge_excessive_clusters(
                    cluster_result.labels, embeddings, max_clusters=10
                )
                noise = int((cluster_result.labels < 0).sum())
                response.diagnostics.noise_ratio = noise / float(cluster_result.labels.size)

        return cluster_result

    def run(self, request: EvidenceRequest) -> EvidenceResponse:
        start_time = time.perf_counter()
        logger = self._bind_request_logger(request)
        logger.info("pipeline.start", documents=len(request.documents))
        validate_request(request.model_dump(mode="json"))

        response = build_response_template(request)
        sentences = self._extract_sentences(request)
        if not sentences:
            logger.info("pipeline.no-sentences")
            return response
        logger.info("pipeline.sentences.collected", sentences=len(sentences))

        if len(sentences) > request.constraints.max_total_sentences:
            sentences = sentences[: request.constraints.max_total_sentences]
            response.diagnostics.partial = True

        response.diagnostics.total_sentences = len(sentences)
        sentence_texts = [record.text for record in sentences]
        REQUEST_EMBED_SENTENCES.observe(len(sentence_texts))

        embed_start = time.perf_counter()
        embeddings = self.embedder.encode(sentence_texts)
        embed_duration = time.perf_counter() - embed_start
        EMBED_SECONDS.observe(embed_duration)
        response.diagnostics.embedding_ms = embed_duration * 1000
        logger.info(
            "pipeline.embedding.complete",
            sentences=len(sentence_texts),
            embedding_ms=response.diagnostics.embedding_ms,
        )

        dedup_threshold = self._adjust_dedup_threshold(
            request.constraints.dedup_threshold, request.metadata, request.genre
        )
        keep_indices, removed = selectors.prune_duplicates(embeddings, threshold=dedup_threshold)
        DEDUP_REMOVED.inc(removed)
        sentences = [sentences[idx] for idx in keep_indices]
        embeddings = embeddings[keep_indices]
        logger.info(
            "pipeline.dedup.complete",
            kept=len(sentences),
            removed=removed,
            threshold=dedup_threshold,
        )

        if not sentences:
            logger.warning("pipeline.exhausted-after-dedup")
            return response

        cluster_result = self._cluster_sentences(sentences, embeddings, request, response, logger)

        unique_labels, cluster_indices = self._group_clusters(cluster_result.labels)
        logger.info(
            "pipeline.cluster.complete",
            cluster_count=len(unique_labels),
            hdbscan_ms=response.diagnostics.hdbscan_ms,
            noise_ratio=response.diagnostics.noise_ratio,
        )
        corpora = ["\n".join(sentences[idx].text for idx in indices) for indices in cluster_indices]
        logger.info("pipeline.topics.start", corpora=len(corpora))
        top_terms = self._compute_topics(corpora)
        logger.info("pipeline.topics.complete", corpora=len(corpora))

        cluster_specs = [
            (cluster_id, indices, top_terms[offset] if offset < len(top_terms) else [])
            for offset, (cluster_id, indices) in enumerate(
                zip(unique_labels, cluster_indices, strict=False)
            )
        ]
        clusters, budget_tokens, rep_indices = self._build_clusters(
            sentences,
            embeddings,
            cluster_specs,
            request.constraints,
        )

        genre_highlights = self._select_genre_highlights(
            sentences, embeddings, rep_indices, request.constraints.mmr_lambda
        )

        response.clusters = clusters
        response.evidence_budget = EvidenceBudget(
            sentences=sum(len(cluster.representatives) for cluster in clusters),
            tokens_estimated=budget_tokens,
        )
        response.genre_highlights = genre_highlights
        response.diagnostics.dedup_pairs = removed
        response.diagnostics.umap_used = cluster_result.used_umap
        response.diagnostics.hdbscan = cluster_result.params
        response.diagnostics.dbcv_score = cluster_result.dbcv_score
        response.diagnostics.silhouette_score = cluster_result.silhouette_score
        logger.info(
            "pipeline.clusters.built",
            clusters=len(response.clusters),
            representatives=response.evidence_budget.sentences,
            budget_tokens=budget_tokens,
        )

        REQUEST_PROCESS_SECONDS.observe(time.perf_counter() - start_time)
        logger.info(
            "pipeline.success",
            clusters=len(response.clusters),
            representatives=response.evidence_budget.sentences,
            dedup_removed=removed,
        )
        return response

    def _merge_excessive_clusters(
        self, labels: np.ndarray, embeddings: np.ndarray, max_clusters: int
    ) -> np.ndarray:
        """
        Merge excessive clusters using Ward hierarchical clustering.
        Uses scipy.cluster.hierarchy to merge clusters until count <= max_clusters.
        """
        unique_labels = sorted(set(labels))
        unique_labels = [lbl for lbl in unique_labels if lbl != -1]  # Ignore noise

        # Early return if already within limit or too few clusters
        if len(unique_labels) <= max_clusters or len(unique_labels) < _MIN_CLUSTERS_FOR_MERGE:
            return labels

        # Calculate cluster centroids (Ward method uses Euclidean distance)
        centroids = []
        label_to_index = {}
        for idx, lbl in enumerate(unique_labels):
            mask = labels == lbl
            centroids.append(embeddings[mask].mean(axis=0))
            label_to_index[lbl] = idx

        # Convert to numpy array for linkage
        centroid_matrix = np.stack(centroids)

        # Perform Ward hierarchical clustering
        # Ward method minimizes within-cluster variance increase
        Z = linkage(centroid_matrix, method="ward")  # noqa: N806 - scipy linkage matrix convention

        # Cut tree to get max_clusters clusters
        # fcluster returns cluster assignments (1-indexed)
        cluster_assignments = fcluster(Z, t=max_clusters, criterion="maxclust")

        # Map cluster assignments back to original labels
        # Create mapping: original_label -> new_label
        # Use the first label in each new cluster as the representative
        new_label_map = {}
        for orig_idx, new_cluster_id in enumerate(cluster_assignments):
            orig_label = unique_labels[orig_idx]
            # Find the first label assigned to this cluster to use as representative
            if new_cluster_id not in new_label_map:
                new_label_map[new_cluster_id] = orig_label
            # All labels in the same cluster get the same representative label
            target_label = new_label_map[new_cluster_id]
            if target_label != orig_label:
                labels[labels == orig_label] = target_label

        return labels

    def warmup(self, samples: Sequence[str] | None = None) -> WarmupResponse:
        examples = list(samples or ["Warmup sentence."])
        batches = math.ceil(len(examples) / max(1, self.settings.batch_size))
        processed = self.embedder.warmup(examples)
        return WarmupResponse(
            warmed=processed > 0,
            batches=batches,
            backend=self.embedder.config.backend,  # pyrefly: ignore[missing-attribute]
        )

    def _extract_sentences(self, request: EvidenceRequest) -> list[SentenceRecord]:
        sentences: list[SentenceRecord] = []
        tokens_budget = request.constraints.max_tokens_budget
        accumulated_tokens = 0
        total_documents = len(request.documents)
        classifier_stats = request.metadata.classifier if request.metadata else None
        allow_low_confidence_filter = bool(
            classifier_stats
            and classifier_stats.coverage_ratio >= _MIN_COVERAGE_FOR_CONFIDENCE_FILTER
        )
        filter_low_confidence = (
            allow_low_confidence_filter and total_documents > _MIN_DOCUMENTS_PER_GENRE
        )
        skipped_low_confidence = 0
        for document_idx, document in enumerate(request.documents):
            confidence = getattr(document, "confidence", None)
            if (
                filter_low_confidence
                and confidence is not None
                and confidence < _LOW_CONFIDENCE_THRESHOLD
                and (total_documents - (skipped_low_confidence + 1)) >= _MIN_DOCUMENTS_PER_GENRE
            ):
                skipped_low_confidence += 1
                continue
            sentence_counter = 0
            for paragraph_idx, paragraph in enumerate(document.paragraphs):
                for sentence in self._split_paragraph(paragraph):
                    if len(sentence) < _MIN_SENTENCE_CHARS:
                        continue
                    estimate = self._estimate_tokens(sentence)
                    if accumulated_tokens + estimate > tokens_budget:
                        # Not `partial`: recap-worker shows evidence of `succeeded` runs only.
                        _LOGGER.warning(
                            "pipeline.sentences.over_token_budget",
                            job_id=request.job_id,
                            genre=request.genre,
                            tokens_budget=tokens_budget,
                            sentences_kept=len(sentences),
                            documents_cut=total_documents - document_idx,
                        )
                        return sentences
                    if sentence_counter >= self.settings.max_sentences_per_doc:
                        break
                    sentences.append(
                        SentenceRecord(
                            text=sentence,
                            article_id=document.article_id,
                            url=str(document.source_url) if document.source_url else None,
                            paragraph_idx=paragraph_idx,
                            sentence_idx=sentence_counter,
                            lang=document.lang_hint,
                            tokens_estimate=estimate,
                        )
                    )
                    sentence_counter += 1
                    accumulated_tokens += estimate
                if sentence_counter >= self.settings.max_sentences_per_doc:
                    break
        if skipped_low_confidence:
            _LOGGER.debug(
                "pipeline.documents.skipped_low_confidence",
                skipped=skipped_low_confidence,
            )
        return sentences

    def _split_paragraph(self, paragraph: str) -> list[str]:
        # Split into lines first: normalization would glue headings to sentences.
        by_line = [part for line in paragraph.splitlines() for part in self._split_text(line)]
        finished = [part for part in by_line if _FINISHED_SENTENCE_RE.search(part)]
        return finished or self._split_text(paragraph)

    def _split_text(self, text: str) -> list[str]:
        normalized = normalize_text(text, enable_sudachi=self.settings.enable_sudachi_preprocessing)
        return [part.strip() for part in _SENTENCE_SPLIT_RE.split(normalized) if part.strip()]

    def _estimate_tokens(self, sentence: str) -> int:
        return max(1, math.ceil(len(sentence) / 4))

    def _compute_cluster_params(
        self,
        sentence_count: int,
        constraints: EvidenceConstraints,
        classifier_stats: CorpusClassifierStats | None = None,
    ) -> tuple[int, int]:
        base = max(2, sentence_count // 20)
        min_cluster_size = constraints.hdbscan_min_cluster_size or base
        min_cluster_size = max(2, min_cluster_size)
        min_samples = constraints.hdbscan_min_samples or max(1, min_cluster_size // 2)
        if classifier_stats:
            if classifier_stats.avg_confidence < _LOW_CLASSIFIER_CONFIDENCE:
                inferred = max(2, sentence_count // 12)
                min_cluster_size = max(min_cluster_size, inferred)
                min_samples = max(1, min_cluster_size // 2)
            elif (
                classifier_stats.avg_confidence > _HIGH_CLASSIFIER_CONFIDENCE
                and classifier_stats.coverage_ratio > _HIGH_CLASSIFIER_COVERAGE
            ):
                min_cluster_size = max(2, int(float(min_cluster_size) * 0.75))
                min_samples = max(1, min_samples - 1)
        return min_cluster_size, min_samples

    def _group_clusters(self, labels: np.ndarray) -> tuple[list[int], list[list[int]]]:
        unique_labels = sorted({int(label) for label in labels})
        cluster_sentences = [
            [idx for idx, label in enumerate(labels) if int(label) == cluster_id]
            for cluster_id in unique_labels
        ]
        return unique_labels, cluster_sentences

    def _compute_topics(self, corpora: list[str]) -> list[list[str]]:
        if not corpora:
            return []
        if self.process_pool:
            future = self.process_pool.submit(
                topics.extract_topics, corpora, 5, bm25_weighting=True
            )
            return future.result()
        return topics.extract_topics(corpora, bm25_weighting=True)

    def _avg_pairwise_cosine_sim(self, cluster_embeddings: np.ndarray) -> float | None:
        """Calculate average pairwise cosine similarity for cluster embeddings.

        Args:
            cluster_embeddings: Normalized embedding vectors (N, D)

        Returns:
            Average pairwise cosine similarity, or None if < 2 vectors
        """
        if cluster_embeddings.shape[0] < _MIN_VECTORS_FOR_PAIRWISE_SIM:
            return None

        # Embeddings are normalized, so dot product is cosine similarity
        sim_matrix = cluster_embeddings @ cluster_embeddings.T
        numerator = float(sim_matrix.sum() - cluster_embeddings.shape[0])
        denominator = cluster_embeddings.shape[0] * (cluster_embeddings.shape[0] - 1)

        if denominator <= 0:
            return None

        avg_sim = numerator / denominator
        # Clip to valid cosine similarity range [-1, 1]
        return min(1.0, max(-1.0, avg_sim))

    def _lambda_from_avg_sim(self, avg_sim: float | None, base_lambda: float) -> float:
        """Calculate adaptive lambda parameter from average similarity.

        Formula: lambda = 0.5 + 0.3 * (1 - avg_sim)
        - High avg_sim (homogeneous cluster) -> lower lambda (more diversity)
        - Low avg_sim (diverse cluster) -> higher lambda (more relevance)

        Args:
            avg_sim: Average pairwise cosine similarity, or None
            base_lambda: Fallback lambda when avg_sim is None

        Returns:
            Lambda parameter in [0.0, 1.0]
        """
        if avg_sim is None:
            return base_lambda

        lambda_param = 0.5 + 0.3 * (1.0 - avg_sim)
        # Clip to valid range
        return min(1.0, max(0.0, lambda_param))

    def _is_valid_representative_text(self, text: str) -> bool:
        """
        Check if text is valid for use as a representative sentence.

        Filters out:
        - Text shorter than 20 characters (API schema requirement)
        - Stack traces and code fragments (heuristic detection)

        Args:
            text: Text to validate

        Returns:
            True if text is valid for representative sentence, False otherwise
        """
        if not text or len(text) < _MIN_REPRESENTATIVE_CHARS:
            return False

        if any(pattern.search(text) for pattern in _STACK_TRACE_PATTERNS):
            return False

        # Check for excessive code-like symbols (brackets, braces, semicolons, etc.)
        code_symbols = set("{}[]();=<>")
        symbol_count = sum(1 for char in text if char in code_symbols)
        if len(text) > 0 and symbol_count / len(text) > _MAX_CODE_SYMBOL_RATIO:
            return False

        # Check for consecutive code-like patterns (e.g., "}){", "});", etc.)
        code_patterns = [r"\)\s*\{", r"\}\s*\)", r"\}\s*;", r"\)\s*;", r"\{\s*\}"]
        return all(not re.search(pattern, text) for pattern in code_patterns)

    def _build_clusters(
        self,
        sentences: Sequence[SentenceRecord],
        embeddings: np.ndarray,
        cluster_specs: Sequence[tuple[int, list[int], list[str]]],
        constraints: EvidenceConstraints,
    ) -> tuple[list[EvidenceCluster], int, list[int]]:
        max_sentences_per_cluster = constraints.max_sentences_per_cluster
        mmr_lambda = constraints.mmr_lambda
        clusters: list[EvidenceCluster] = []
        budget_tokens = 0
        used_articles: set[str] = set()
        all_rep_indices: list[int] = []
        for cluster_id, indices, label_terms in cluster_specs:
            cluster_embeddings = embeddings[indices]

            # Calculate avg_sim first, then derive adaptive lambda
            avg_sim = self._avg_pairwise_cosine_sim(cluster_embeddings)
            lambda_cluster = self._lambda_from_avg_sim(avg_sim, mmr_lambda)

            selected_local = selectors.mmr_select(
                cluster_embeddings, k=max_sentences_per_cluster, lambda_param=lambda_cluster
            )
            MMR_SELECTED.inc(len(selected_local))
            representatives: list[RepresentativeSentence] = []
            cluster_article_ids: list[str] = []

            def _push_sentence(
                sentence_idx: int,
                *,
                allow_reuse: bool = False,
                _cluster_id: int = cluster_id,
                _representatives: list[RepresentativeSentence] = representatives,
                _cluster_article_ids: list[str] = cluster_article_ids,
            ) -> int:
                sentence = sentences[sentence_idx]
                if not allow_reuse and sentence.article_id in used_articles:
                    return 0
                # Filter out invalid representative text (too short, code fragments, stack traces)
                if not self._is_valid_representative_text(sentence.text):
                    return 0
                pos = len(_representatives)
                _representatives.append(
                    RepresentativeSentence(
                        text=sentence.text,
                        lang=sentence.lang,
                        embedding_ref=f"e/{_cluster_id}/{pos}",
                        reasons=["centrality", "mmr-diversity"],
                        source=RepresentativeSource(
                            source_id=sentence.article_id,
                            url=sentence.url,
                            paragraph_idx=sentence.paragraph_idx,
                        ),
                    )
                )
                _cluster_article_ids.append(sentence.article_id)
                if not allow_reuse:
                    used_articles.add(sentence.article_id)
                return sentence.tokens_estimate

            for local_idx in selected_local:
                sentence_idx = indices[local_idx]
                tokens_added = _push_sentence(sentence_idx)
                if tokens_added:
                    budget_tokens += tokens_added
                    all_rep_indices.append(sentence_idx)
                    if len(representatives) >= max_sentences_per_cluster:
                        break

            if len(representatives) < max_sentences_per_cluster:
                for sentence_idx in indices:
                    tokens_added = _push_sentence(sentence_idx)
                    if tokens_added:
                        budget_tokens += tokens_added
                        all_rep_indices.append(sentence_idx)
                        if len(representatives) >= max_sentences_per_cluster:
                            break

            if not representatives and indices:
                # Fallback: try to find any valid sentence from the cluster
                for fallback_idx in indices:
                    tokens_added = _push_sentence(fallback_idx, allow_reuse=True)
                    if tokens_added:
                        budget_tokens += tokens_added
                        all_rep_indices.append(fallback_idx)
                        break

            # avg_sim was already calculated above for lambda adjustment
            # Reuse it here for ClusterStats
            clusters.append(
                EvidenceCluster(
                    cluster_id=int(cluster_id),
                    size=len(indices),
                    label=ClusterLabel(top_terms=label_terms),
                    representatives=representatives,
                    supporting_ids=self._dedup_preserve_order(cluster_article_ids),
                    stats=ClusterStats(
                        avg_sim=avg_sim,
                        token_count=sum(sentences[idx].tokens_estimate for idx in indices),
                    ),
                )
            )
        return clusters, budget_tokens, all_rep_indices

    def _select_genre_highlights(
        self,
        sentences: Sequence[SentenceRecord],
        embeddings: np.ndarray,
        rep_indices: list[int],
        mmr_lambda: float,
    ) -> list[RepresentativeSentence]:
        """Select top sentences across all clusters for a genre-level summary."""
        if not rep_indices:
            return []

        rep_embeddings = embeddings[rep_indices]

        # Calculate avg_sim for representative pool and derive adaptive lambda
        avg_sim = self._avg_pairwise_cosine_sim(rep_embeddings)
        lambda_genre = self._lambda_from_avg_sim(avg_sim, mmr_lambda)

        # Apply MMR on the pool of representatives with adaptive lambda
        selected_local_indices = selectors.mmr_select(
            rep_embeddings, k=self.settings.max_genre_sentences, lambda_param=lambda_genre
        )

        highlights: list[RepresentativeSentence] = []
        for local_idx in selected_local_indices:
            original_idx = rep_indices[local_idx]
            sentence = sentences[original_idx]
            # Filter out invalid representative text (too short, code fragments, stack traces)
            if not self._is_valid_representative_text(sentence.text):
                continue
            highlights.append(
                RepresentativeSentence(
                    text=sentence.text,
                    lang=sentence.lang,
                    embedding_ref=None,  # Not inside a cluster
                    reasons=["genre-highlight", "mmr-diversity"],
                    source=RepresentativeSource(
                        source_id=sentence.article_id,
                        url=sentence.url,
                        paragraph_idx=sentence.paragraph_idx,
                    ),
                )
            )
        return highlights

    def _dedup_preserve_order(self, values: list[str]) -> list[str]:
        seen: set[str] = set()
        ordered: list[str] = []
        for value in values:
            if value in seen:
                continue
            seen.add(value)
            ordered.append(value)
        return ordered

    def _adjust_dedup_threshold(
        self,
        base_threshold: float,
        metadata: CorpusMetadata | None,
        genre: str,
    ) -> float:
        """
        Adjust deduplication threshold based on genre-specific settings and classifier statistics.

        Priority order:
        1. Request base_threshold (from EvidenceRequest.constraints.dedup_threshold)
        2. Genre-specific override from Settings.genre_dedup_thresholds (if exists)
        3. Classifier-based adjustment (existing logic)
        4. Clamp to [0.0, 0.99]

        Args:
            base_threshold: Base threshold from request constraints
            metadata: Optional corpus metadata with classifier statistics
            genre: Genre name for lookup in genre_dedup_thresholds

        Returns:
            Adjusted threshold value in [0.0, 0.99]
        """
        threshold = base_threshold

        # Step 2: Apply genre-specific override if available
        genre_thresholds = self.settings.genre_dedup_thresholds_dict
        if genre in genre_thresholds:
            threshold = genre_thresholds[genre]
            _LOGGER.debug(
                "Using genre-specific dedup threshold",
                genre=genre,
                threshold=threshold,
                base_threshold=base_threshold,
            )

        # Step 3: Apply classifier-based adjustment (only if genre override didn't apply)
        if metadata and metadata.classifier and genre not in genre_thresholds:
            stats = metadata.classifier
            if stats.avg_confidence < _LOW_CLASSIFIER_CONFIDENCE:
                threshold = min(0.97, threshold + 0.03)
            elif (
                stats.avg_confidence > _HIGH_CLASSIFIER_CONFIDENCE
                and stats.coverage_ratio > _HIGH_CLASSIFIER_COVERAGE
            ):
                threshold = max(0.82, threshold - 0.04)

        # Step 4: Clamp to valid range
        return float(min(max(threshold, 0.0), 0.99))
