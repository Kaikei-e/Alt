/**
 * Reusable translate hook for streaming AI article translation.
 */

import {
	createClientTransport,
	streamTranslateWithAbortAdapter,
} from "#lib/connect/index.js";
import { isTransientError } from "#lib/utils/errorClassification.js";

export type TranslateButtonState = "idle" | "loading" | "error" | "success";

export interface UseTranslate {
	readonly translation: string | null;
	readonly isTranslating: boolean;
	readonly isPartial: boolean;
	readonly translationError: string | null;
	readonly showTranslation: boolean;
	readonly targetLanguage: string;
	readonly buttonState: TranslateButtonState;
	translate(
		feedUrl: string,
		articleId?: string,
		title?: string,
		targetLanguage?: string,
		forceRefresh?: boolean,
	): void;
	toggleView(): void;
	abort(): void;
	reset(): void;
}

export function useTranslate(): UseTranslate {
	let isTranslating = $state(false);
	let isPartial = $state(false);
	let translation = $state<string | null>(null);
	let translationError = $state<string | null>(null);
	let showTranslation = $state(false);
	let targetLanguage = $state("ja");
	let abortController = $state<AbortController | null>(null);
	let retryCount = $state(0);
	let retryTimer: ReturnType<typeof setTimeout> | null = null;

	const buttonState = $derived.by(() => {
		if (isTranslating) return "loading" as const;
		if (translationError) return "error" as const;
		if (translation) return "success" as const;
		return "idle" as const;
	});

	function translate(
		feedUrl: string,
		articleId?: string,
		title?: string,
		lang = "ja",
		forceRefresh = false,
		isRetry = false,
	) {
		abort();

		isTranslating = true;
		isPartial = false;
		translationError = null;
		translation = "";
		targetLanguage = lang;
		showTranslation = true;
		if (!isRetry) {
			retryCount = 0;
		}

		try {
			const transport = createClientTransport();
			abortController = streamTranslateWithAbortAdapter(
				transport,
				{
					feedUrl,
					articleId,
					title,
					targetLanguage: lang,
					forceRefresh,
				},
				(chunk: string) => {
					translation = (translation || "") + chunk;
				},
				{},
				(result) => {
					isPartial = result.isTruncated;
					isTranslating = false;
					abortController = null;
				},
				(error) => {
					if (error.name === "AbortError") {
						isTranslating = false;
						abortController = null;
						return;
					}

					if (isTransientError(error) && retryCount < 1) {
						retryCount++;
						abortController = null;
						if (retryTimer !== null) {
							clearTimeout(retryTimer);
						}
						retryTimer = setTimeout(() => {
							retryTimer = null;
							isTranslating = false;
							translate(feedUrl, articleId, title, lang, forceRefresh, true);
						}, 500);
						return;
					}

					translationError = error.message || "Failed to translate article";
					isTranslating = false;
					abortController = null;
				},
			);
		} catch (err) {
			translationError =
				err instanceof Error ? err.message : "Failed to translate article";
			isTranslating = false;
			abortController = null;
		}
	}

	function toggleView() {
		if (translation || isTranslating || translationError) {
			showTranslation = !showTranslation;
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

	function reset() {
		abort();
		isTranslating = false;
		isPartial = false;
		translation = null;
		translationError = null;
		showTranslation = false;
		targetLanguage = "ja";
		retryCount = 0;
	}

	return {
		get translation() {
			return translation;
		},
		get isTranslating() {
			return isTranslating;
		},
		get isPartial() {
			return isPartial;
		},
		get translationError() {
			return translationError;
		},
		get showTranslation() {
			return showTranslation;
		},
		get targetLanguage() {
			return targetLanguage;
		},
		get buttonState() {
			return buttonState;
		},
		translate,
		toggleView,
		abort,
		reset,
	};
}
