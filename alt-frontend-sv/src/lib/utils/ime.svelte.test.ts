// The Enter that confirms a Japanese conversion must not send. Safari does not mark it `isComposing`, only with the legacy key code 229.
import { flushSync } from "svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { pageState, send } = vi.hoisted(() => ({
	pageState: { data: {}, params: {}, url: new URL("http://localhost/") },
	send: vi.fn(),
}));

vi.mock("$app/state", () => ({ page: pageState }));
vi.mock("$app/navigation", () => ({
	afterNavigate: vi.fn(),
	goto: vi.fn(),
	snapshot: vi.fn(),
}));
vi.mock("#lib/connect/index.js", () => {
	const stream = () => {
		send();
		return new AbortController();
	};
	return {
		createClientTransport: vi.fn(() => ({})),
		streamAugurChat: stream,
		streamMorningLetterChat: stream,
	};
});
vi.mock("#lib/connect/global_search.js", () => ({
	searchEverything: async () => {
		send();
		return { query: "", searchedAt: "", degradedSections: [] };
	},
}));
vi.mock("#lib/api/client/feeds.js", async (importOriginal) => ({
	...(await importOriginal<typeof import("#lib/api/client/feeds.js")>()),
	searchFeedsClient: async () => {
		send();
		return { results: [], error: null, next_cursor: null, has_more: false };
	},
}));

import AugurChat from "#lib/components/desktop/augur/AugurChat.svelte";
import FeedSourceExcludeFilter from "#lib/components/desktop/feeds/FeedSourceExcludeFilter.svelte";
import DesktopLetterChat from "#lib/components/desktop/morning-letter/MorningLetterChat.svelte";
import MobileLetterChat from "#lib/components/mobile/morning-letter/MorningLetterChat.svelte";
import FeedSearch from "../../routes/(app)/feeds/search/+page.svelte";
import Search from "../../routes/(app)/search/+page.svelte";

const DESK = 1280;
const PHONE = 393;

const FIELDS = [
	["Ask Augur", AugurChat, DESK],
	["the morning letter on a desktop", DesktopLetterChat, DESK],
	["the morning letter on a phone", MobileLetterChat, PHONE],
	["/search", Search, DESK],
	["/feeds/search on a desktop", FeedSearch, DESK],
	["/feeds/search on a phone", FeedSearch, PHONE],
] as const;

function pressEnter(field: Element, mark: object) {
	field.dispatchEvent(
		new KeyboardEvent("keydown", {
			key: "Enter",
			bubbles: true,
			cancelable: true,
			...mark,
		}),
	);
}

describe.each(FIELDS)("Enter in %s", (_name, Field, width) => {
	beforeEach(async () => {
		send.mockClear();
		await page.viewport(width, 800);
	});

	it("sends nothing while a conversion is being confirmed, then sends once", async () => {
		const { container } = await render(Field as typeof AugurChat);
		container.querySelector<HTMLElement>(".disclosure-toggle")?.click();
		flushSync();
		const field = container.querySelector("textarea, input") as HTMLElement;
		const box = page.elementLocator(field);
		await box.fill("半導体の動き");

		pressEnter(field, { isComposing: true });
		pressEnter(field, { keyCode: 229 });
		await new Promise((resolve) => setTimeout(resolve, 100));
		expect(send).not.toHaveBeenCalled();
		await expect.element(box).toHaveValue("半導体の動き");

		pressEnter(field, { keyCode: 13 });
		await expect.poll(() => send.mock.calls.length).toBe(1);
	});
});

it("keeps the highlighted source while a conversion is being confirmed, then excludes it", async () => {
	const onExclude = vi.fn();
	const { container } = await render(FeedSourceExcludeFilter, {
		sources: [
			{
				id: "link-1",
				url: "https://news.example/rss",
				title: "",
				isSubscribed: true,
				createdAt: "",
			},
		],
		excludedFeedLinkIds: [],
		onExclude,
		onClearExclusion: vi.fn(),
	});
	const field = container.querySelector("input") as HTMLElement;
	await page.elementLocator(field).fill("news");
	field.dispatchEvent(
		new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }),
	);

	pressEnter(field, { isComposing: true });
	pressEnter(field, { keyCode: 229 });
	expect(onExclude).not.toHaveBeenCalled();

	pressEnter(field, { keyCode: 13 });
	expect(onExclude).toHaveBeenCalledExactlyOnceWith(["link-1"]);
});
