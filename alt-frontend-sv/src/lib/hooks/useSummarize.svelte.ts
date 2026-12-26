/**
 * Reusable summarize hook for streaming AI summarization.
 */

import {
	createClientTransport,
	streamSummarizeWithAbortAdapter,
} from "#lib/connect/index.js";
import { isTransientError } from "#lib/utils/errorClassification.js";

export type SummarizeButtonState = "idle" | "loading" | "error" | "success";

export interface UseSummarize {
	readonly summary: string | null;
	readonly isSummarizing: boolean;
	readonly summaryError: string | null;
	readonly buttonState: SummarizeButtonState;
	summarize(
		feedUrl: string,
		articleId?: string,
		title?: string,
		forceRefresh?: boolean,
	): void;
	seed(initialSummary: string | null): void;
	abort(): void;
	reset(): void;
}

export function useSummarize(): UseSummarize {
	let isSummarizing = $state(false);
	let summary = $state<string | null>(null);
	let summaryError = $state<string | null>(null);
	let abortController = $state<AbortController | null>(null);
	let retryCount = $state(0);
	let retryTimer: ReturnType<typeof setTimeout> | null = null;

	const buttonState = $derived.by(() => {
		if (isSummarizing) return "loading" as const;
		if (summaryError) return "error" as const;
		if (summary) return "success" as const;
		return "idle" as const;
	});

	function summarize(
		feedUrl: string,
		articleId?: string,
		title?: string,
		forceRefresh = false,
		isRetry = false,
	) {
		// Cancel previous request
		abort();

		isSummarizing = true;
		summaryError = null;
		summary = "";
		if (!isRetry) {
			retryCount = 0;
		}

		try {
			const transport = createClientTransport();
			abortController = streamSummarizeWithAbortAdapter(
				transport,
				{
					feedUrl,
					articleId,
					title,
					forceRefresh,
				},
				(chunk: string) => {
					summary = (summary || "") + chunk;
				},
				{},
				(_result) => {
					isSummarizing = false;
					abortController = null;
				},
				(error) => {
					// Ignore abort/cancel errors (user navigation)
					if (error.name === "AbortError") {
						isSummarizing = false;
						abortController = null;
						return;
					}
					if (
						error.message?.includes("abort") ||
						error.message?.includes("cancel")
					) {
						isSummarizing = false;
						abortController = null;
						return;
					}

					// Auto-retry for transient errors (1 attempt only)
					if (isTransientError(error) && retryCount < 1) {
						retryCount++;
						abortController = null;
						if (retryTimer !== null) {
							clearTimeout(retryTimer);
						}
						retryTimer = setTimeout(() => {
							retryTimer = null;
							isSummarizing = false;
							summarize(feedUrl, articleId, title, forceRefresh, true);
						}, 500);
						return;
					}

					summaryError = error.message || "Failed to generate summary";
					isSummarizing = false;
					abortController = null;
				},
			);
		} catch (err) {
			if (err instanceof Error) {
				if (err.name === "AbortError") return;
				if (err.message.includes("abort") || err.message.includes("cancel"))
					return;
			}
			summaryError =
				err instanceof Error ? err.message : "Failed to generate summary";
			isSummarizing = false;
			abortController = null;
		}
	}

	function abort() {
		if (retryTimer !== null) {
			clearTimeout(retryTimer);
			retryTimer = null;
		}
		if (abortController) {
			abortController.abort();
			abortController = null;
		}
	}

	function seed(initialSummary: string | null) {
		abort();
		isSummarizing = false;
		summaryError = null;
		retryCount = 0;
		summary = initialSummary?.trim() || null;
	}

	function reset() {
		abort();
		isSummarizing = false;
		summary = null;
		summaryError = null;
		retryCount = 0;
	}

	return {
		get summary() {
			return summary;
		},
		get isSummarizing() {
			return isSummarizing;
		},
		get summaryError() {
			return summaryError;
		},
		get buttonState() {
			return buttonState;
		},
		summarize,
		seed,
		abort,
		reset,
	};
}
