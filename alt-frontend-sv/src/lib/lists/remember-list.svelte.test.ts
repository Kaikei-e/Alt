import { flushSync } from "svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

interface Snapshot {
	capture: () => unknown;
	restore: (saved: unknown) => void;
}
type Navigated = (navigation: { type: string; shallow: boolean }) => void;

const router = vi.hoisted(() => ({
	registered: [] as unknown[],
	navigated: [] as unknown[],
}));

vi.mock("$app/navigation", () => ({
	snapshot: (value: unknown) => router.registered.push(value),
	afterNavigate: (value: unknown) => router.navigated.push(value),
}));

import { rememberList } from "./remember-list.js";

const MINUTE = 60_000;

describe("rememberList", () => {
	const put = vi.fn();
	const scrollTo = vi.fn();
	let rows: string[] = [];

	/** Draws the list again, the way a visit to its screen does. */
	function visit(type: string, saved?: unknown, shallow = false) {
		router.registered.length = 0;
		router.navigated.length = 0;
		rememberList("rows", () => (rows.length ? { rows } : null), put);
		const screen = router.registered[0] as Snapshot;
		const navigated = router.navigated[0] as Navigated;
		navigated({ type, shallow });
		if (saved !== undefined) screen.restore(saved);
		return { screen, navigated };
	}

	beforeEach(() => {
		vi.useFakeTimers({
			toFake: ["Date"],
			now: new Date("2026-11-20T09:00:00Z"),
		});
		put.mockReset();
		scrollTo.mockReset();
		vi.spyOn(window, "scrollTo").mockImplementation(scrollTo);
		vi.spyOn(window, "scrollY", "get").mockReturnValue(4200);
		rows = ["one", "two"];
	});

	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	async function drawn() {
		flushSync();
		await Promise.resolve();
	}

	it("puts the list and the place back when the reader comes back", async () => {
		const saved = visit("link").screen.capture();
		visit("popstate", saved);
		expect(put).toHaveBeenCalledExactlyOnceWith({ rows: ["one", "two"] });
		await expect.poll(() => scrollTo.mock.calls).toEqual([[0, 4200]]);
	});

	it("starts over when the list was left more than 30 minutes ago", async () => {
		const saved = visit("link").screen.capture();
		vi.setSystemTime(Date.now() + 30 * MINUTE + 1);
		visit("popstate", saved);
		await drawn();
		expect(put).not.toHaveBeenCalled();
		expect(scrollTo).not.toHaveBeenCalled();
	});

	it("starts over after a reload", () => {
		const saved = visit("link").screen.capture();
		visit("enter", saved);
		expect(put).not.toHaveBeenCalled();
	});

	it("leaves the list alone when an article opened over it is closed", () => {
		const saved = visit("link").screen.capture();
		const { screen, navigated } = visit("popstate", saved);
		put.mockReset();

		const beforeArticle = screen.capture();
		navigated({ type: "popstate", shallow: true });
		screen.restore(beforeArticle);
		expect(put).not.toHaveBeenCalled();
	});

	it("keeps nothing of a screen that has no list", () => {
		rows = [];
		const saved = visit("link").screen.capture();
		expect(saved).toBeNull();
		visit("popstate", saved);
		expect(put).not.toHaveBeenCalled();
	});
});
