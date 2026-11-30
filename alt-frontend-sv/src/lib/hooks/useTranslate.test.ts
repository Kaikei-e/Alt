import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamTranslateWithAbortAdapter: vi.fn(),
}));

vi.mock("#lib/utils/errorClassification.js", () => ({
	isTransientError: vi.fn(() => false),
}));

import {
	createClientTransport,
	streamTranslateWithAbortAdapter,
} from "#lib/connect/index.js";
import { isTransientError } from "#lib/utils/errorClassification.js";
import { useTranslate } from "./useTranslate.svelte";

function captureAdapterCallbacks() {
	const calls = vi.mocked(streamTranslateWithAbortAdapter).mock.calls;
	const lastCall = calls[calls.length - 1];
	if (!lastCall) {
		throw new Error("expected streamTranslateWithAbortAdapter call");
	}
	return {
		transport: lastCall[0],
		options: lastCall[1],
		updateState: lastCall[2] as (text: string) => void,
		rendererOptions: lastCall[3],
		onComplete: lastCall[4] as (result: unknown) => void,
		onError: lastCall[5] as (error: Error) => void,
	};
}

describe("useTranslate", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(streamTranslateWithAbortAdapter).mockReturnValue(
			new AbortController(),
		);
	});

	it("starts in idle state with original view active", () => {
		const t = useTranslate();
		expect(t.translation).toBeNull();
		expect(t.isTranslating).toBe(false);
		expect(t.translationError).toBeNull();
		expect(t.showTranslation).toBe(false);
		expect(t.targetLanguage).toBe("ja");
		expect(t.buttonState).toBe("idle");
	});

	it("streams translation into view and transitions idle -> loading -> success", () => {
		const t = useTranslate();
		t.translate("https://example.com/article", "art-1", "Article Title");

		expect(createClientTransport).toHaveBeenCalled();
		expect(t.isTranslating).toBe(true);
		expect(t.showTranslation).toBe(true);
		expect(t.buttonState).toBe("loading");
		expect(streamTranslateWithAbortAdapter).toHaveBeenCalledWith(
			expect.anything(),
			{
				feedUrl: "https://example.com/article",
				articleId: "art-1",
				title: "Article Title",
				targetLanguage: "ja",
				forceRefresh: false,
			},
			expect.any(Function),
			{},
			expect.any(Function),
			expect.any(Function),
		);

		const { updateState, onComplete } = captureAdapterCallbacks();
		updateState("最初の段落です。\n\n");
		updateState("二番目の段落です。");
		onComplete({ articleId: "art-1", wasCached: false });

		expect(t.isTranslating).toBe(false);
		expect(t.buttonState).toBe("success");
		expect(t.translation).toBe("最初の段落です。\n\n二番目の段落です。");
	});

	it("toggles between translated and original view without restarting stream", () => {
		const t = useTranslate();
		t.translate("https://example.com/article", "art-1");
		const { updateState, onComplete } = captureAdapterCallbacks();
		updateState("翻訳済み本文");
		onComplete({ articleId: "art-1", wasCached: false });

		expect(t.showTranslation).toBe(true);
		t.toggleView();
		expect(t.showTranslation).toBe(false);
		t.toggleView();
		expect(t.showTranslation).toBe(true);
		expect(streamTranslateWithAbortAdapter).toHaveBeenCalledTimes(1);
	});

	it("passes forceRefresh=true on explicit re-translation", () => {
		const t = useTranslate();
		t.translate("https://example.com/article", "art-1", "Title", "ja", true);

		expect(streamTranslateWithAbortAdapter).toHaveBeenCalledWith(
			expect.anything(),
			expect.objectContaining({ forceRefresh: true, targetLanguage: "ja" }),
			expect.any(Function),
			{},
			expect.any(Function),
			expect.any(Function),
		);
	});

	it("retries once on transient error and surfaces error on permanent failure", () => {
		vi.useFakeTimers();
		try {
			vi.mocked(isTransientError).mockReturnValueOnce(true);
			const t = useTranslate();
			t.translate("https://example.com/article", "art-1");

			const first = captureAdapterCallbacks();
			first.onError(new Error("temporary network drop"));
			vi.advanceTimersByTime(500);

			expect(streamTranslateWithAbortAdapter).toHaveBeenCalledTimes(2);

			const second = captureAdapterCallbacks();
			second.onError(new Error("Translation failed"));
			expect(t.isTranslating).toBe(false);
			expect(t.buttonState).toBe("error");
			expect(t.translationError).toBe("Translation failed");
		} finally {
			vi.useRealTimers();
		}
	});

	it("aborts in-flight stream and clears all state on reset()", () => {
		const ac = new AbortController();
		const abortSpy = vi.spyOn(ac, "abort");
		vi.mocked(streamTranslateWithAbortAdapter).mockReturnValue(ac);

		const t = useTranslate();
		t.translate("https://example.com/article", "art-1");
		t.reset();

		expect(abortSpy).toHaveBeenCalledTimes(1);
		expect(t.translation).toBeNull();
		expect(t.isTranslating).toBe(false);
		expect(t.translationError).toBeNull();
		expect(t.showTranslation).toBe(false);
		expect(t.buttonState).toBe("idle");
	});
});
