import { tick, untrack } from "svelte";
import { SvelteMap, SvelteSet } from "svelte/reactivity";
import {
	getArticleSourceURLClient,
	getFeedContentOnTheFlyClient,
} from "#lib/api/client/articles.js";
import {
	isQueueSuccessOutcome,
	QueueArticleOutcome,
} from "#lib/connect/reading.js";
import { useSummarize } from "#lib/hooks/useSummarize.svelte.js";
import { createSummarySpeech } from "#lib/hooks/useSummarySpeech.svelte.js";
import { useTranslate } from "#lib/hooks/useTranslate.svelte.js";
import {
	attachElementReadingSession,
	attachWindowReadingSession,
	type ElementScrollTarget,
	flushReadingEvents,
	type ReadingSurface,
	recordArticleOpened,
} from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { isUuid } from "#lib/reading/reading-events.js";
import {
	type ArticleContentPhase,
	CONTENT_PENDING_LABEL,
	CONTENT_RETRYING_LABEL,
	EMPTY_CONTENT_ERROR,
	foregroundRetryDelayMs,
} from "#lib/utils/articleContentState.js";
import { articlePrefetcher } from "#lib/utils/articlePrefetcher.js";
import { articleContentErrorMessage } from "#lib/utils/errorClassification.js";
import { safeArticleHref } from "#lib/utils/safeHref.js";

interface ReaderScrollContainer extends ElementScrollTarget {
	scrollTop: number;
}

export interface CreateArticleReaderOptions {
	getArticleId: () => string | null | undefined;
	getUrl: () => string | null | undefined;
	getTitle: () => string | null | undefined;
	getInitialSummary?: () => string | null | undefined;
	getSurface: () => ReadingSurface;
	getAutoSummarize?: () => boolean;
	getScrollContainer?: () => ReaderScrollContainer | null | undefined;
	getUsePrefetchCache?: () => boolean;
	onArticleIdResolved?: (articleId: string, url: string) => void;
	getOnArticlesRead?: () => ((articleIds: string[]) => void) | undefined;
}

const JAPANESE_CHARACTER =
	/[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}ー]/gu;

const queueFullMessage = (cap: number) =>
	`Read today is full (${cap}). Read or remove one first.`;

export function createArticleReader(options: CreateArticleReaderOptions) {
	const suppliedArticleId = $derived(options.getArticleId()?.trim() || null);
	const rawUrl = $derived(safeArticleHref(options.getUrl()));
	const rawTitle = $derived(options.getTitle()?.trim() || null);

	let resolvedUrl = $state<string | null>(null);
	let resolvedTitle = $state<string | null>(null);
	let resolveRequestedFor: string | null = null;

	const articleUrl = $derived(rawUrl ?? resolvedUrl);
	const articleTitle = $derived(rawTitle ?? resolvedTitle);

	let contentPhase = $state<ArticleContentPhase>("idle");
	let articleContent = $state<string | null>(null);
	let fetchedArticleId = $state<string | null>(null);
	let contentSummaryUnavailable = $state(false);
	let loadedForKey = $state<string | null>(null);
	let contentError = $state<string | null>(null);
	let articleBodyEl = $state<HTMLDivElement | null>(null);
	let endSentinelEl = $state<HTMLDivElement | null>(null);
	let activeReadingCleanup: (() => void) | undefined;

	let previousLoadKey: string | null = null;
	let previousSuppliedId: string | null = null;
	let foregroundRetrySpent = false;
	let contentRetryTimer: ReturnType<typeof setTimeout> | null = null;
	let contentToken = 0;
	let openedEmittedFor: string | null = null;
	let queueRefreshAttempted = false;
	const togglingQueueIds = new SvelteSet<string>();
	const queueErrors = new SvelteMap<string, string>();
	let isDestroyed = false;
	let summaryBlockEl = $state<HTMLElement | null>(null);
	let isAwaitingSummary = $state(false);
	let isSummaryOffScreen = $state(false);
	const readingPosition = { original: 0, translation: 0 };

	const summarizer = useSummarize();
	const translator = useTranslate();
	const speech = createSummarySpeech();
	const summaryUnavailable = $derived(
		contentSummaryUnavailable || summarizer.summaryUnavailable,
	);

	const effectiveArticleId = $derived(
		suppliedArticleId || fetchedArticleId || null,
	);
	const readingEventArticleId = $derived(
		isUuid(suppliedArticleId)
			? suppliedArticleId
			: isUuid(fetchedArticleId)
				? fetchedArticleId
				: null,
	);
	const isQueued = $derived(
		readTodayQueue.isQueued(effectiveArticleId) ||
			readTodayQueue.isQueued(articleUrl),
	);
	const isTogglingQueue = $derived(
		effectiveArticleId !== null && togglingQueueIds.has(effectiveArticleId),
	);
	const queueError = $derived(
		effectiveArticleId ? (queueErrors.get(effectiveArticleId) ?? null) : null,
	);
	const canToggleQueue = $derived(
		Boolean(effectiveArticleId) && !isTogglingQueue,
	);
	const currentLoadKey = $derived(
		articleUrl ?? (suppliedArticleId ? `id:${suppliedArticleId}` : null),
	);
	const isFetching = $derived(
		contentPhase === "pending" || contentPhase === "retrying",
	);
	const hasLoadedArticleBody = $derived(
		Boolean(
			effectiveArticleId &&
				articleContent &&
				loadedForKey &&
				loadedForKey === currentLoadKey,
		),
	);
	const pendingLabel = $derived(
		contentPhase === "retrying"
			? CONTENT_RETRYING_LABEL
			: CONTENT_PENDING_LABEL,
	);

	const fetchButtonState = $derived.by(() => {
		if (isFetching) return "loading" as const;
		if (contentPhase === "failed") return "error" as const;
		if (articleContent) return "success" as const;
		return "idle" as const;
	});

	const sourceHost = $derived.by(() => {
		if (!articleUrl) return "";
		try {
			return new URL(articleUrl).host;
		} catch {
			return "";
		}
	});

	const mastheadKicker = $derived(
		sourceHost ? sourceHost.toUpperCase() : "ARTICLE",
	);
	const mastheadTitle = $derived(articleTitle ?? "Article");

	const readingTimeMinutes = $derived.by<number | null>(() => {
		if (!articleContent) return null;
		const text = articleContent.replace(/<[^>]+>/g, " ");
		// Japanese puts no spaces between words, so it is counted by character.
		const characters = text.match(JAPANESE_CHARACTER)?.length ?? 0;
		const words = text
			.replace(JAPANESE_CHARACTER, " ")
			.split(/\s+/)
			.filter((token) => /[\p{L}\p{N}]/u.test(token)).length;
		if (characters + words === 0) return null;
		return Math.max(1, Math.round(characters / 500 + words / 240));
	});

	const canPlaySpeech = $derived(
		!summarizer.isSummarizing &&
			!summarizer.summaryError &&
			Boolean(summarizer.summary?.trim()),
	);

	const speechStatusText = $derived.by(() => {
		switch (speech.state) {
			case "loading":
				return "Preparing audio…";
			case "playing":
				return "Playing";
			case "unavailable":
				return "Speech unavailable";
			case "error":
				return "Couldn't play the summary. Try again.";
			default:
				return "";
		}
	});

	const fetchAriaLabel = $derived.by(() => {
		switch (fetchButtonState) {
			case "loading":
				return "Fetching article";
			case "error":
				return "Retry fetch";
			case "success":
				return "Re-fetch article";
			default:
				return "Fetch article";
		}
	});

	const summarizeAriaLabel = $derived.by(() => {
		switch (summarizer.buttonState) {
			case "loading":
				return "Summarizing";
			case "error":
				return "Retry summarize";
			case "success":
				return "Re-summarize";
			default:
				return "Summarize with AI";
		}
	});

	const translateAriaLabel = $derived.by(() => {
		switch (translator.buttonState) {
			case "loading":
				return "Translating";
			case "error":
				return "Retry translate";
			case "success":
				return translator.showTranslation
					? "Show original"
					: "Show translation";
			default:
				return "Translate";
		}
	});

	function resetReaderState(seedInitial = false) {
		contentToken++;
		if (contentRetryTimer) {
			clearTimeout(contentRetryTimer);
			contentRetryTimer = null;
		}
		speech.stop();
		summarizer.reset();
		translator.reset();
		if (seedInitial) {
			const initialSummary = untrack(
				() => options.getInitialSummary?.()?.trim() || null,
			);
			if (initialSummary) {
				summarizer.seed(initialSummary);
			}
		}
		articleContent = null;
		fetchedArticleId = null;
		contentSummaryUnavailable = false;
		loadedForKey = null;
		contentError = null;
		contentPhase = "idle";
		foregroundRetrySpent = false;
		openedEmittedFor = null;
		isAwaitingSummary = false;
		readingPosition.original = 0;
		readingPosition.translation = 0;
	}

	function destroy() {
		isDestroyed = true;
		const hadReadingSession = Boolean(activeReadingCleanup);
		activeReadingCleanup?.();
		activeReadingCleanup = undefined;
		if (!hadReadingSession && openedEmittedFor !== null) {
			void flushReadingEvents({ keepalive: false });
		}
		speech.stop();
		summarizer.abort();
		translator.abort();
		contentToken++;
		if (contentRetryTimer) {
			clearTimeout(contentRetryTimer);
			contentRetryTimer = null;
		}
	}

	$effect(() => {
		return () => {
			destroy();
		};
	});

	// Resolve source URL and title from articleId when either half is missing.
	$effect(() => {
		if (!suppliedArticleId) {
			resolvedUrl = null;
			resolvedTitle = null;
			resolveRequestedFor = null;
			return;
		}
		if (resolveRequestedFor !== suppliedArticleId) {
			resolvedUrl = null;
			resolvedTitle = null;
		}
		if (rawUrl && rawTitle) {
			resolveRequestedFor = suppliedArticleId;
			return;
		}
		if (resolveRequestedFor === suppliedArticleId) return;
		resolveRequestedFor = suppliedArticleId;
		let cancelled = false;
		void getArticleSourceURLClient(suppliedArticleId)
			.then((source) => {
				if (cancelled) return;
				resolvedUrl = safeArticleHref(source.url);
				resolvedTitle = source.title || null;
			})
			.catch(() => {
				// Leave null; empty state handles missing URL.
			});
		return () => {
			cancelled = true;
		};
	});

	// Reset state when switching to a different article, without wiping when
	// articleId is backfilled onto the same URL via replaceState.
	$effect(() => {
		const nextLoadKey = currentLoadKey;
		const nextSuppliedId = suppliedArticleId;

		const urlChanged = nextLoadKey !== previousLoadKey;
		const idSwitched =
			previousSuppliedId !== null &&
			nextSuppliedId !== null &&
			nextSuppliedId !== previousSuppliedId;

		previousLoadKey = nextLoadKey;
		previousSuppliedId = nextSuppliedId;

		if (urlChanged || idSwitched) {
			resetReaderState(true);
		}
	});

	function failContent(err: unknown, token: number) {
		if (token !== contentToken) return;
		contentError = articleContentErrorMessage(err);
		contentPhase = "failed";
	}

	function applyResponse(
		response: {
			content?: string;
			article_id?: string;
			summary_unavailable?: boolean;
		},
		token: number,
		targetLoadKey: string | null,
		targetUrl: string,
	) {
		if (token !== contentToken) return;
		if (!response.content?.trim()) {
			failContent(EMPTY_CONTENT_ERROR, token);
			return;
		}
		articleContent = response.content;
		const resolvedId = response.article_id?.trim() || null;
		fetchedArticleId = resolvedId;
		contentSummaryUnavailable = Boolean(response.summary_unavailable);
		loadedForKey = targetLoadKey;
		contentError = null;
		contentPhase = "ready";
		if (resolvedId && resolvedId !== suppliedArticleId) {
			options.onArticleIdResolved?.(resolvedId, targetUrl);
		}
	}

	async function fetchContent(forceRefresh = false) {
		if (!articleUrl) return;

		const url = articleUrl;
		const targetLoadKey = currentLoadKey;
		const token = ++contentToken;

		if (!forceRefresh && options.getUsePrefetchCache?.() !== false) {
			const cachedContent = articlePrefetcher.getCachedContent(url);
			if (cachedContent?.trim()) {
				const cachedId = articlePrefetcher.getCachedArticleId(url);
				applyResponse(
					{
						content: cachedContent,
						article_id: cachedId ?? undefined,
						summary_unavailable:
							articlePrefetcher.getCachedSummaryUnavailable(url),
					},
					token,
					targetLoadKey,
					url,
				);
				return;
			}
		}

		loadedForKey = null;
		contentPhase = "pending";
		contentError = null;

		try {
			applyResponse(
				await getFeedContentOnTheFlyClient(url, { forceRefresh }),
				token,
				targetLoadKey,
				url,
			);
			return;
		} catch (err) {
			if (token !== contentToken) return;

			const delayMs = foregroundRetrySpent ? null : foregroundRetryDelayMs(err);
			if (delayMs === null) {
				failContent(err, token);
				return;
			}

			foregroundRetrySpent = true;
			contentPhase = "retrying";
			await new Promise<void>((resolve) => {
				if (contentRetryTimer) clearTimeout(contentRetryTimer);
				contentRetryTimer = setTimeout(() => {
					contentRetryTimer = null;
					resolve();
				}, delayMs);
			});
			if (token !== contentToken) return;

			contentPhase = "pending";
			try {
				applyResponse(
					await getFeedContentOnTheFlyClient(url, { forceRefresh }),
					token,
					targetLoadKey,
					url,
				);
			} catch (retryErr) {
				failContent(retryErr, token);
			}
		}
	}

	function handleFetch() {
		const isRefetch = fetchButtonState === "success";
		if (isRefetch) {
			speech.stop();
			summarizer.reset();
			translator.reset();
			contentSummaryUnavailable = false;
		}
		foregroundRetrySpent = false;
		void fetchContent(isRefetch);
	}

	function handleTranslate() {
		if (translator.buttonState === "success") {
			void toggleTranslationView();
			return;
		}
		if (!articleUrl) return;
		rememberReadingPosition();
		translator.translate(
			articleUrl,
			fetchedArticleId ?? suppliedArticleId ?? undefined,
			articleTitle ?? undefined,
			"ja",
			false,
		);
	}

	function handleRetranslate() {
		if (!articleUrl) return;
		translator.translate(
			articleUrl,
			fetchedArticleId ?? suppliedArticleId ?? undefined,
			articleTitle ?? undefined,
			translator.targetLanguage,
			true,
		);
	}

	function scrollTarget() {
		return options.getScrollContainer
			? options.getScrollContainer()
			: document.scrollingElement;
	}

	const shownView = () =>
		translator.showTranslation ? "translation" : "original";

	function rememberReadingPosition() {
		readingPosition[shownView()] = scrollTarget()?.scrollTop ?? 0;
	}

	async function toggleTranslationView() {
		rememberReadingPosition();
		translator.toggleView();
		const position = readingPosition[shownView()];
		await tick();
		const target = scrollTarget();
		if (target) target.scrollTop = position;
	}

	function handleSummarize() {
		if (!articleUrl || summaryUnavailable) return;
		speech.stop();
		isAwaitingSummary = true;
		summarizer.summarize(
			articleUrl,
			fetchedArticleId ?? suppliedArticleId ?? undefined,
			articleTitle ?? undefined,
			summarizer.buttonState === "success",
		);
	}

	function toggleSpeech() {
		if (speech.state === "playing" || speech.state === "loading") {
			speech.stop();
		} else if (canPlaySpeech && summarizer.summary) {
			void speech.play(summarizer.summary);
		}
	}

	function endActiveSession() {
		const hadReadingSession = Boolean(activeReadingCleanup);
		activeReadingCleanup?.();
		activeReadingCleanup = undefined;
		if (!hadReadingSession && openedEmittedFor !== null) {
			void flushReadingEvents({ keepalive: false });
		}
	}

	async function toggleReadToday() {
		const id = effectiveArticleId;
		if (!id || isTogglingQueue) return;
		togglingQueueIds.add(id);
		queueErrors.delete(id);
		const currentlyQueued = isQueued;
		const title = articleTitle;
		const reportFailure = (message: string) => {
			if (isDestroyed) {
				readTodayQueue.setPendingNotice(
					title ? `${title}: ${message}` : message,
				);
			} else {
				queueErrors.set(id, message);
			}
		};
		try {
			if (currentlyQueued) {
				await readTodayQueue.unqueue(id);
			} else {
				if (readTodayQueue.remainingSlots <= 0) {
					reportFailure(queueFullMessage(readTodayQueue.cap));
					return;
				}
				const result = await readTodayQueue.queue({
					articleId: id,
					surface: options.getSurface(),
					title: articleTitle,
					url: articleUrl,
					sourceName: sourceHost,
				});
				if (result.outcome === QueueArticleOutcome.QUEUE_FULL) {
					const cap = result.cap > 0 ? result.cap : readTodayQueue.cap;
					reportFailure(queueFullMessage(cap));
				} else if (!isQueueSuccessOutcome(result.outcome)) {
					reportFailure("Could not add to Read today.");
				}
			}
		} catch {
			reportFailure(
				currentlyQueued
					? "Could not remove from Read today."
					: "Could not add to Read today.",
			);
		} finally {
			togglingQueueIds.delete(id);
		}
	}

	// Hydrate Read today queue once when opened directly (e.g. standalone page)
	$effect(() => {
		if (queueRefreshAttempted) return;
		queueRefreshAttempted = true;
		if (!readTodayQueue.hasLoaded && !readTodayQueue.isLoading) {
			void readTodayQueue.refresh().catch(() => {});
		}
	});

	// Send reading.opened.v1 once per reader article session when a valid article UUID is known
	$effect(() => {
		const id = readingEventArticleId;
		if (!id || openedEmittedFor === id) return;
		openedEmittedFor = id;
		recordArticleOpened(
			id,
			options.getSurface(),
			options.getOnArticlesRead?.(),
		);
	});

	// Auto-fetch once per article while in idle phase.
	$effect(() => {
		if (articleUrl && contentPhase === "idle") {
			void fetchContent();
		}
	});

	// Auto-summarize when requested (e.g. ?summarize=true).
	$effect(() => {
		const autoSummarize = options.getAutoSummarize?.() ?? false;
		if (
			autoSummarize &&
			articleContent &&
			!summaryUnavailable &&
			!summarizer.isSummarizing &&
			!summarizer.summary
		) {
			handleSummarize();
		}
	});

	// The summary renders at the top of the article, out of sight of a reader who asked for it further down.
	$effect(() => {
		const el = summaryBlockEl;
		if (!isAwaitingSummary || !el) return;
		const observer = new IntersectionObserver((entries) => {
			const isSeen = entries.at(-1)?.isIntersecting ?? false;
			isSummaryOffScreen = !isSeen;
			if (isSeen) isAwaitingSummary = false;
		});
		observer.observe(el);
		return () => {
			observer.disconnect();
			isSummaryOffScreen = false;
		};
	});

	function showSummary() {
		summaryBlockEl?.scrollIntoView({ block: "start" });
	}

	// Attach reading-session instrumentation once the body and sentinel are mounted.
	$effect(() => {
		if (
			!hasLoadedArticleBody ||
			!readingEventArticleId ||
			!articleBodyEl ||
			!endSentinelEl
		) {
			return;
		}
		const usesContainer = options.getScrollContainer !== undefined;
		const scrollContainer = options.getScrollContainer?.() ?? null;
		if (usesContainer && !scrollContainer) {
			return;
		}

		const cleanup = usesContainer
			? attachElementReadingSession({
					articleId: readingEventArticleId,
					surface: options.getSurface(),
					bodyElement: articleBodyEl,
					scrollContainer,
					endSentinel: endSentinelEl,
					onReadArticleIds: options.getOnArticlesRead?.(),
				})
			: attachWindowReadingSession({
					articleId: readingEventArticleId,
					surface: options.getSurface(),
					bodyElement: articleBodyEl,
					endSentinel: endSentinelEl,
					onReadArticleIds: options.getOnArticlesRead?.(),
				});

		activeReadingCleanup = cleanup;
		return () => {
			activeReadingCleanup = undefined;
			cleanup?.();
		};
	});

	return {
		get suppliedArticleId() {
			return suppliedArticleId;
		},
		get effectiveArticleId() {
			return effectiveArticleId;
		},
		get articleUrl() {
			return articleUrl;
		},
		get articleTitle() {
			return articleTitle;
		},
		get contentPhase() {
			return contentPhase;
		},
		get articleContent() {
			return articleContent;
		},
		get fetchedArticleId() {
			return fetchedArticleId;
		},
		get contentError() {
			return contentError;
		},
		get isFetching() {
			return isFetching;
		},
		get pendingLabel() {
			return pendingLabel;
		},
		get fetchButtonState() {
			return fetchButtonState;
		},
		get fetchAriaLabel() {
			return fetchAriaLabel;
		},
		get summarizeAriaLabel() {
			return summarizeAriaLabel;
		},
		get translateAriaLabel() {
			return translateAriaLabel;
		},
		get sourceHost() {
			return sourceHost;
		},
		get mastheadKicker() {
			return mastheadKicker;
		},
		get mastheadTitle() {
			return mastheadTitle;
		},
		get readingTimeMinutes() {
			return readingTimeMinutes;
		},
		get summarizer() {
			return summarizer;
		},
		get summaryUnavailable() {
			return summaryUnavailable;
		},
		get translator() {
			return translator;
		},
		get speech() {
			return speech;
		},
		get canPlaySpeech() {
			return canPlaySpeech;
		},
		get isQueued() {
			return isQueued;
		},
		get isTogglingQueue() {
			return isTogglingQueue;
		},
		get canToggleQueue() {
			return canToggleQueue;
		},
		get queueError() {
			return queueError;
		},
		get isSummaryOffScreen() {
			return isSummaryOffScreen;
		},
		get summaryBlockEl() {
			return summaryBlockEl;
		},
		set summaryBlockEl(el: HTMLElement | null) {
			summaryBlockEl = el;
		},
		get speechStatusText() {
			return speechStatusText;
		},
		get articleBodyEl() {
			return articleBodyEl;
		},
		set articleBodyEl(el: HTMLDivElement | null) {
			articleBodyEl = el;
		},
		get endSentinelEl() {
			return endSentinelEl;
		},
		set endSentinelEl(el: HTMLDivElement | null) {
			endSentinelEl = el;
		},
		handleFetch,
		handleTranslate,
		handleRetranslate,
		toggleTranslationView,
		handleSummarize,
		showSummary,
		toggleSpeech,
		toggleReadToday,
		endActiveSession,
		destroy,
	};
}

export type ArticleReader = ReturnType<typeof createArticleReader>;
