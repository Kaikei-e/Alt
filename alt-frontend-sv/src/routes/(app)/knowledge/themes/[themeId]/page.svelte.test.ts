import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ThemePageData } from "#lib/connect/reading.js";
import type { ReaderOverlayRouteState } from "#lib/reader/types.js";

let currentPageState = $state<{ reader?: ReaderOverlayRouteState }>({});
let currentPageURL = $state(
	new URL(
		"http://localhost/knowledge/themes/01938e82-7c00-7a7b-9b10-100000000001",
	),
);
let currentParams = $state<Record<string, string>>({
	themeId: "01938e82-7c00-7a7b-9b10-100000000001",
});

const mockPushState = vi.fn(
	(url: string | URL, state: { reader?: ReaderOverlayRouteState }) => {
		currentPageState = state;
		if (url) {
			currentPageURL = new URL(String(url), "http://localhost");
		}
	},
);
const mockReplaceState = vi.fn(
	(url: string | URL, state: { reader?: ReaderOverlayRouteState }) => {
		currentPageState = state;
		if (url) {
			currentPageURL = new URL(String(url), "http://localhost");
		}
	},
);

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	beforeNavigate: vi.fn(),
	pushState: (url: string | URL, state: { reader?: ReaderOverlayRouteState }) =>
		mockPushState(url, state),
	replaceState: (
		url: string | URL,
		state: { reader?: ReaderOverlayRouteState },
	) => mockReplaceState(url, state),
}));

vi.mock("$app/state", () => ({
	page: {
		data: {},
		get state() {
			return currentPageState;
		},
		get url() {
			return currentPageURL;
		},
		get params() {
			return currentParams;
		},
	},
}));

vi.mock("#lib/connect/reading-transport.js", async (importOriginal) => ({
	...(await importOriginal<
		typeof import("#lib/connect/reading-transport.js")
	>()),
	getReadingTransport: (keepalive = false) =>
		keepalive ? "keepalive-transport" : "client-transport",
}));

vi.mock("#lib/connect/reading.js", async (importOriginal) => {
	const actual =
		await importOriginal<typeof import("#lib/connect/reading.js")>();
	return {
		...actual,
		getTheme: vi.fn(),
		recordThemeOpened: vi.fn().mockResolvedValue(undefined),
		listThemeCurations: vi.fn().mockResolvedValue([]),
		listArticleAnnotations: vi.fn().mockResolvedValue([]),
		curateThemeItem: vi.fn(),
		removeThemeCuration: vi.fn().mockResolvedValue(undefined),
	};
});

vi.mock("#lib/api/client/articles.js", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		getFeedContentOnTheFlyClient: vi.fn().mockResolvedValue({
			content: "<p>Source article body.</p>",
			article_id: "01938e82-7c00-7a7b-9b10-200000000002",
		}),
		getArticleSourceURLClient: vi
			.fn()
			.mockResolvedValue({ url: "", title: "" }),
	};
});

import {
	AnnotationStance,
	curateThemeItem,
	getTheme,
	listArticleAnnotations,
	listThemeCurations,
	recordThemeOpened,
	removeThemeCuration,
	type ThemeCurationItem,
	ThemeCurationKind,
} from "#lib/connect/reading.js";
import ArticleReaderOverlay from "#lib/reader/ArticleReaderOverlay.svelte";
import { resetReaderOverlaySessions } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import { forgetRemovals } from "#lib/reading/theme-removals.js";
import { formatDate } from "#lib/ui/format.js";
import Page from "./+page.svelte";
import "../../../../layout.css";

const THEME_ID = "01938e82-7c00-7a7b-9b10-100000000001";
const SRC_1 = "01938e82-7c00-7a7b-9b10-200000000001";
const SRC_2 = "01938e82-7c00-7a7b-9b10-200000000002";

const VERSION_2_DATA: ThemePageData = {
	themeId: THEME_ID,
	title: "Compiler Toolchains",
	version: 2,
	latestVersion: 2,
	createdAt: new Date("2026-11-18T10:00:00.000Z"),
	keyPoints: [
		{
			text: "Incremental linking cuts rebuild latency.",
			sourceArticleIds: [SRC_2, "missing-source-id"],
		},
	],
	timeline: [
		{
			date: "2026-11-15",
			text: "Initial benchmark published.",
			sourceArticleIds: [SRC_1],
		},
		{
			date: "not-a-date",
			text: "Follow-up notes without valid date.",
			sourceArticleIds: [],
		},
	],
	whatChanged: [
		{
			text: "Parallel symbol resolution landed in main.",
			sourceArticleIds: [SRC_2],
		},
	],
	openQuestions: [
		{
			text: "How do remote caches handle stale object files?",
			sourceArticleIds: [SRC_1],
		},
	],
	sources: [
		{
			articleId: SRC_1,
			title: "",
			url: "https://toolchain.example/benchmarks",
		},
		{
			articleId: SRC_2,
			title: "Linker Parallelism Notes",
			url: "https://runtime.example/linker-notes",
		},
	],
	versions: [
		{
			version: 2,
			createdAt: new Date("2026-11-18T10:00:00.000Z"),
			articleCount: 2,
		},
		{
			version: 1,
			createdAt: new Date("2026-11-16T09:00:00.000Z"),
			articleCount: 1,
		},
	],
};

const VERSION_1_DATA: ThemePageData = {
	themeId: THEME_ID,
	title: "Compiler Toolchains",
	version: 1,
	latestVersion: 2,
	createdAt: new Date("2026-11-16T09:00:00.000Z"),
	keyPoints: [
		{
			text: "Baseline single-threaded link times measured.",
			sourceArticleIds: [SRC_1],
		},
	],
	timeline: [],
	whatChanged: [],
	openQuestions: [],
	sources: [
		{
			articleId: SRC_1,
			title: "Baseline Benchmarks",
			url: "https://toolchain.example/benchmarks",
		},
	],
	versions: VERSION_2_DATA.versions,
};

async function settle(ms = 100) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("/knowledge/themes/[themeId] page", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		resetReaderOverlaySessions();
		forgetRemovals();
		currentPageState = {};
		currentPageURL = new URL(`http://localhost/knowledge/themes/${THEME_ID}`);
		currentParams = { themeId: THEME_ID };
		vi.mocked(listThemeCurations).mockResolvedValue([]);
		vi.mocked(listArticleAnnotations).mockResolvedValue([]);
		vi.mocked(removeThemeCuration).mockResolvedValue(undefined);
	});

	it("renders all sections in order, maps markers to sources, omits missing source ids, and opens reader overlay", async () => {
		vi.mocked(getTheme).mockResolvedValueOnce(VERSION_2_DATA);

		await render(Page);
		await render(ArticleReaderOverlay);
		await settle();

		const backLink = page.getByRole("link", { name: "Themes" });
		await expect.element(backLink).toHaveAttribute("href", "/knowledge");
		await expect
			.element(
				page.getByRole("heading", { level: 1, name: "Compiler Toolchains" }),
			)
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("theme-meta"))
			.toHaveTextContent(`Version 2 · ${formatDate(VERSION_2_DATA.createdAt)}`);
		await expect
			.element(page.getByText("Built from 2 articles you have read"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("theme-older-notice"))
			.not.toBeInTheDocument();

		const headings = page
			.getByRole("heading", { level: 2 })
			.elements()
			.map((el) => el.textContent?.trim());
		expect(headings).toEqual([
			"What changed",
			"Key points",
			"Timeline",
			"Open questions",
			"Sources",
			"Versions",
		]);

		// Marker 2 (SRC_2) ends the sentence it supports; the missing source id gets none.
		const keyPointsSection = page.getByTestId("theme-section-key-points");
		const keyPointMarkerButtons = keyPointsSection
			.getByTestId("theme-marker-row")
			.getByRole("button")
			.elements();
		expect(keyPointMarkerButtons.map((el) => el.textContent?.trim())).toEqual([
			"2",
		]);
		expect(keyPointMarkerButtons[0]?.closest("p")?.textContent).toContain(
			"Incremental linking cuts rebuild latency.",
		);

		// Timeline formats valid YYYY-MM-DD dates compactly and omits unparseable dates + empty marker rows
		const timelineSection = page.getByTestId("theme-section-timeline");
		await expect
			.element(timelineSection.getByText(formatDate(new Date(2026, 10, 15))))
			.toBeInTheDocument();
		expect(timelineSection.getByText("2026-11-15").elements()).toHaveLength(0);
		expect(timelineSection.getByText("not-a-date").elements()).toHaveLength(0);
		expect(
			timelineSection.getByTestId("theme-marker-row").elements(),
		).toHaveLength(1);

		// Sources: first item falls back to URL host when title is empty
		const sourcesSection = page.getByTestId("theme-section-sources");
		expect(
			sourcesSection
				.getByRole("listitem")
				.elements()
				.map((el) => el.textContent?.replace(/\s+/g, " ").trim()),
		).toEqual([
			"1 toolchain.example",
			"2 Linker Parallelism Notes runtime.example",
		]);

		// Tapping marker [2] via its accessible name opens reader overlay at source 2
		await keyPointsSection
			.getByRole("button", { name: "Open source 2: Linker Parallelism Notes" })
			.click();
		await expect.element(page.getByTestId("reader-overlay")).toBeVisible();
		expect(currentPageURL.pathname).toBe(`/articles/${SRC_2}`);
		expect(currentPageState.reader?.surface).toBe(ReadingSurface.THEME_PAGE);
		expect(recordThemeOpened).toHaveBeenCalledTimes(1);
		expect(recordThemeOpened).toHaveBeenCalledWith(
			"keepalive-transport",
			THEME_ID,
			2,
		);
	});

	it("omits empty sections, hides Versions when only one version exists, and shows older-version notice", async () => {
		currentPageURL = new URL(
			`http://localhost/knowledge/themes/${THEME_ID}?version=1`,
		);
		const singleVersion = VERSION_1_DATA.versions.slice(1, 2);
		vi.mocked(getTheme).mockResolvedValueOnce({
			...VERSION_1_DATA,
			versions: singleVersion,
		});

		await render(Page);
		await settle();

		const notice = page.getByTestId("theme-older-notice");
		await expect.element(notice).toBeInTheDocument();
		await expect
			.element(notice)
			.toMatchTextContent("You are reading an older version.");
		await expect
			.element(notice.getByRole("link", { name: "Latest" }))
			.toHaveAttribute("href", `/knowledge/themes/${THEME_ID}`);

		await expect
			.element(page.getByTestId("theme-section-key-points"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("theme-section-timeline"))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByTestId("theme-section-what-changed"))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByTestId("theme-section-open-questions"))
			.toMatchTextContent("No open questions yet.");
		await expect
			.element(page.getByTestId("theme-section-versions"))
			.not.toBeInTheDocument();
	});

	it("says what it is waiting for while the theme loads", async () => {
		vi.mocked(getTheme).mockReturnValueOnce(new Promise(() => {}));
		await render(Page);

		await expect
			.element(page.getByTestId("theme-loading").getByRole("status"))
			.toMatchTextContent("Loading this theme…");
	});

	it("lists the versions with the one on screen first named as such", async () => {
		vi.mocked(getTheme).mockResolvedValueOnce(VERSION_2_DATA);
		await render(Page);

		const rows = page
			.getByTestId("theme-section-versions")
			.getByRole("listitem");
		await expect.element(rows.first()).toBeVisible();
		await expect
			.element(rows.first())
			.toMatchTextContent(
				`Version 2, this one${formatDate(VERSION_2_DATA.createdAt)} · 2 articles`,
			);
		await expect
			.element(rows.nth(1).getByRole("link", { name: /Version 1/ }))
			.toHaveAttribute("href", `/knowledge/themes/${THEME_ID}?version=1`);
	});

	it("shows three sources until the rest are asked for, and opens any of them by number", async () => {
		const sources = [1, 2, 3, 4, 5].map((n) => ({
			articleId: `01938e82-7c00-7a7b-9b10-20000000000${n}`,
			title: `Source article ${n}`,
			url: `https://toolchain.example/${n}`,
		}));
		vi.mocked(getTheme).mockResolvedValueOnce({
			...VERSION_2_DATA,
			sources,
			whatChanged: [
				{
					text: "The fifth source added a case.",
					sourceArticleIds: [sources[4]?.articleId ?? ""],
				},
			],
		});
		await render(Page);
		await render(ArticleReaderOverlay);

		const section = page.getByTestId("theme-section-sources");
		await expect.element(section.getByRole("listitem").nth(2)).toBeVisible();
		expect(section.getByRole("listitem").elements()).toHaveLength(3);
		const all = section.getByRole("button", { name: "All 5" });
		await expect.element(all).toHaveAttribute("aria-expanded", "false");
		await all.click();
		expect(section.getByRole("listitem").elements()).toHaveLength(5);

		await page
			.getByTestId("theme-section-what-changed")
			.getByRole("button", { name: "Open source 5: Source article 5" })
			.click();
		await expect
			.element(page.getByTestId("reader-overlay"))
			.toMatchTextContent("Source article 5");
	});

	it("sets questions, sources and versions beside the text on a wide screen", async () => {
		await page.viewport(1280, 800);
		vi.mocked(getTheme).mockResolvedValueOnce(VERSION_2_DATA);
		await render(Page);

		const text = page.getByTestId("theme-section-what-changed");
		await expect.element(text).toBeVisible();
		const left = text.element().getBoundingClientRect();
		for (const id of ["open-questions", "sources"]) {
			const side = page
				.getByTestId(`theme-section-${id}`)
				.element()
				.getBoundingClientRect();
			expect(side.left).toBeGreaterThan(left.right);
		}
		await page.viewport(414, 896);
	});

	it("calls recordThemeOpened once per theme+version and again when version changes", async () => {
		vi.mocked(getTheme)
			.mockResolvedValueOnce(VERSION_2_DATA)
			.mockResolvedValueOnce(VERSION_1_DATA);

		await render(Page);
		await settle();

		expect(recordThemeOpened).toHaveBeenCalledTimes(1);
		expect(recordThemeOpened).toHaveBeenNthCalledWith(
			1,
			"keepalive-transport",
			THEME_ID,
			2,
		);

		// Switching query param to ?version=1 reloads and records version 1
		currentPageURL = new URL(
			`http://localhost/knowledge/themes/${THEME_ID}?version=1`,
		);
		await settle();

		expect(getTheme).toHaveBeenNthCalledWith(
			2,
			"client-transport",
			THEME_ID,
			1,
		);
		expect(recordThemeOpened).toHaveBeenCalledTimes(2);
		expect(recordThemeOpened).toHaveBeenNthCalledWith(
			2,
			"keepalive-transport",
			THEME_ID,
			1,
		);
	});

	it("renders not-found state on Connect Code.NotFound with link back to /knowledge", async () => {
		vi.mocked(getTheme).mockRejectedValueOnce(
			new ConnectError("theme not found", Code.NotFound),
		);

		await render(Page);
		await settle();

		await expect
			.element(page.getByTestId("theme-not-found"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("This theme does not exist."))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Themes" }))
			.toHaveAttribute("href", "/knowledge");
		expect(recordThemeOpened).not.toHaveBeenCalled();
	});

	it("renders error state and retries on Retry click", async () => {
		vi.mocked(getTheme)
			.mockRejectedValueOnce(new Error("Temporary error"))
			.mockResolvedValueOnce(VERSION_2_DATA);

		await render(Page);
		await settle();

		await expect.element(page.getByTestId("theme-error")).toBeInTheDocument();
		await expect
			.element(page.getByText("Could not load this theme."))
			.toBeVisible();
		await page.getByRole("button", { name: "Retry" }).click();
		await settle();
		await expect.element(page.getByRole("heading", { level: 1 })).toHaveFocus();

		await expect
			.element(
				page.getByRole("heading", { level: 1, name: "Compiler Toolchains" }),
			)
			.toBeInTheDocument();
	});

	it("supports pinning key points, adding user questions, resolving open questions, and rendering source takeaways and promoted insights", async () => {
		vi.mocked(getTheme).mockResolvedValueOnce(VERSION_2_DATA);
		vi.mocked(listThemeCurations).mockResolvedValueOnce([
			{
				curationId: "cur-augur-1",
				themeId: THEME_ID,
				kind: ThemeCurationKind.PROMOTE_AUGUR_INSIGHT,
				targetHash: "",
				targetText: "Why did rebuild latency drop?",
				userNote: "Parallel symbol tables removed lock contention.",
				augurConversationId: "conv-77",
				createdAt: new Date("2026-11-19T12:00:00Z"),
			},
		]);
		vi.mocked(listArticleAnnotations).mockResolvedValueOnce([
			{
				annotationId: "ann-1",
				articleId: SRC_2,
				stance: AnnotationStance.INSIGHT,
				excerpt: "Parallel symbol merging scales linearly up to 16 cores.",
				note: "Check our CI runner core count.",
				createdAt: new Date("2026-11-19T10:00:00Z"),
			},
		]);
		vi.mocked(curateThemeItem).mockResolvedValueOnce({
			curationId: "cur-pin-1",
			themeId: THEME_ID,
			kind: ThemeCurationKind.PIN_KEY_POINT,
			targetHash: "hash-kp-1",
			targetText: "Incremental linking cuts rebuild latency.",
			userNote: "",
			augurConversationId: "",
			createdAt: new Date("2026-11-20T00:00:00Z"),
		});
		vi.mocked(curateThemeItem).mockResolvedValueOnce({
			curationId: "cur-q-1",
			themeId: THEME_ID,
			kind: ThemeCurationKind.ADD_QUESTION,
			targetHash: "",
			targetText: "Does remote caching help incremental Rust builds?",
			userNote: "",
			augurConversationId: "",
			createdAt: new Date("2026-11-20T01:00:00Z"),
		});

		await render(Page);
		await settle();

		// Promoted Augur insight & user source takeaways render
		await expect
			.element(page.getByTestId("theme-section-promoted-insights"))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText("Parallel symbol tables removed lock contention."),
			)
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Open answer" }))
			.toHaveAttribute(
				"href",
				`/augur/conv-77?themeId=${THEME_ID}&themeTitle=Compiler+Toolchains`,
			);
		await expect
			.element(page.getByTestId("theme-section-takeaways"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Check our CI runner core count."))
			.toBeInTheDocument();
		await expect
			.element(
				page
					.getByTestId("theme-section-takeaways")
					.getByTestId("takeaway-source"),
			)
			.toBeInTheDocument();

		// Open question includes Ask Augur link carrying themeId
		const askAugurLink = page
			.getByTestId("theme-section-open-questions")
			.getByRole("link", { name: "Ask Augur" });
		await expect.element(askAugurLink).toBeInTheDocument();
		expect(askAugurLink.element().getAttribute("href")).toContain(
			`themeId=${THEME_ID}`,
		);

		// Pin the key point
		await page
			.getByTestId("theme-keypoint-actions")
			.getByRole("button", { name: "Pin" })
			.click();
		await settle();
		expect(curateThemeItem).toHaveBeenCalledWith(
			"client-transport",
			expect.objectContaining({
				themeId: THEME_ID,
				kind: ThemeCurationKind.PIN_KEY_POINT,
				targetText: "Incremental linking cuts rebuild latency.",
			}),
		);
		await expect
			.element(
				page
					.getByTestId("theme-keypoint-actions")
					.getByRole("button", { name: "Unpin" }),
			)
			.toHaveFocus();
		await expect
			.element(page.getByTestId("theme-keypoint-row"))
			.toMatchTextContent("Pinned");

		// Add a user question via composer
		await page.getByTestId("theme-add-curation-toggle").click();
		await page
			.getByPlaceholder("Add an open question to explore…")
			.fill("Does remote caching help incremental Rust builds?");
		await page.getByRole("button", { name: "Save", exact: true }).click();
		await settle();

		await expect
			.element(
				page.getByText("Does remote caching help incremental Rust builds?"),
			)
			.toBeInTheDocument();
	});

	it("gives unsent texts back when the page opens again, and forgets them on Cancel", async () => {
		const composer = page.getByPlaceholder("Add an open question to explore…");
		const resolve = page.getByPlaceholder("Optional resolution note…");
		const openBoth = async () => {
			vi.mocked(getTheme).mockResolvedValueOnce(VERSION_2_DATA);
			const view = await render(Page);
			await settle();
			await page.getByTestId("theme-add-curation-toggle").click();
			await page
				.getByTestId("theme-section-open-questions")
				.getByRole("button", { name: "Resolve" })
				.first()
				.click();
			return view;
		};
		const first = await openBoth();
		await composer.fill("Does caching help?");
		await resolve.fill("Settled by the second report.");
		await first.unmount();

		const second = await openBoth();
		await expect.element(composer).toHaveValue("Does caching help?");
		await expect.element(resolve).toHaveValue("Settled by the second report.");
		await page.getByRole("button", { name: "Cancel" }).last().click();
		await page.getByRole("button", { name: "Cancel" }).click();
		await second.unmount();

		await openBoth();
		await expect.element(composer).toHaveValue("");
		await expect.element(resolve).toHaveValue("");
	});

	const OTHER_THEME = "01938e82-7c00-7a7b-9b10-100000000002";
	const OTHER_DATA: ThemePageData = {
		...VERSION_2_DATA,
		themeId: OTHER_THEME,
		title: "Build Caches",
		openQuestions: [
			{ text: "Who evicts a shared cache?", sourceArticleIds: [SRC_1] },
		],
	};
	const composer = () =>
		page.getByPlaceholder("Add an open question to explore…");
	const resolveNote = () => page.getByPlaceholder("Optional resolution note…");
	const openResolve = () =>
		page
			.getByTestId("theme-section-open-questions")
			.getByRole("button", { name: "Resolve" })
			.click();
	const goToTheme = async (themeId: string) => {
		currentParams = { themeId };
		await settle();
	};

	it("keeps unsent texts with their theme when the reader moves to another one and back", async () => {
		vi.mocked(getTheme).mockImplementation(async (_transport, id) =>
			id === THEME_ID ? VERSION_2_DATA : OTHER_DATA,
		);
		await render(Page);
		await settle();
		await page.getByTestId("theme-add-curation-toggle").click();
		await composer().fill("Does caching help?");
		await openResolve();
		await resolveNote().fill("Settled by the second report.");

		await goToTheme(OTHER_THEME);
		await page.getByTestId("theme-add-curation-toggle").click();
		await openResolve();
		await expect.element(composer()).toHaveValue("");
		await expect.element(resolveNote()).toHaveValue("");
		await composer().fill("Is eviction fair?");

		await goToTheme(THEME_ID);
		await page.getByTestId("theme-add-curation-toggle").click();
		await openResolve();
		await expect.element(composer()).toHaveValue("Does caching help?");
		await expect
			.element(resolveNote())
			.toHaveValue("Settled by the second report.");
	});

	it("keeps an unsent text when the reader opens an older version of the same theme", async () => {
		vi.mocked(getTheme).mockResolvedValue(VERSION_2_DATA);
		await render(Page);
		await settle();
		await page.getByTestId("theme-add-curation-toggle").click();
		await composer().fill("Does caching help?");

		currentPageURL = new URL(
			`http://localhost/knowledge/themes/${THEME_ID}?version=1`,
		);
		await settle();
		await page.getByTestId("theme-add-curation-toggle").click();

		await expect.element(composer()).toHaveValue("Does caching help?");
	});

	it("leaves the text of the theme on the screen alone when the one before it is saved late", async () => {
		vi.mocked(getTheme).mockImplementation(async (_transport, id) =>
			id === THEME_ID ? VERSION_2_DATA : OTHER_DATA,
		);
		let saved: (item: ThemeCurationItem) => void = () => {};
		vi.mocked(curateThemeItem).mockReturnValueOnce(
			new Promise((resolve) => {
				saved = resolve;
			}),
		);
		await render(Page);
		await settle();
		await page.getByTestId("theme-add-curation-toggle").click();
		await composer().fill("Does caching help?");
		await page.getByRole("button", { name: "Save", exact: true }).click();

		await goToTheme(OTHER_THEME);
		await page.getByTestId("theme-add-curation-toggle").click();
		await composer().fill("Is eviction fair?");
		saved({
			curationId: "01938e82-7c00-7a7b-9b10-300000000001",
			themeId: THEME_ID,
			kind: ThemeCurationKind.ADD_QUESTION,
			targetHash: "",
			targetText: "Does caching help?",
			userNote: "",
			augurConversationId: "",
			createdAt: new Date("2026-11-20T00:00:00Z"),
		});
		await settle();

		await expect.element(composer()).toHaveValue("Is eviction fair?");
		await expect
			.element(page.getByText("Does caching help?"))
			.not.toBeInTheDocument();

		await goToTheme(THEME_ID);
		await page.getByTestId("theme-add-curation-toggle").click();
		await expect.element(composer()).toHaveValue("");
	});

	it("leaves the resolve note on the screen alone when the one before it is saved late", async () => {
		vi.mocked(getTheme).mockImplementation(async (_transport, id) =>
			id === THEME_ID ? VERSION_2_DATA : OTHER_DATA,
		);
		let saved: (item: ThemeCurationItem) => void = () => {};
		vi.mocked(curateThemeItem).mockReturnValueOnce(
			new Promise((resolve) => {
				saved = resolve;
			}),
		);
		await render(Page);
		await settle();
		await openResolve();
		await resolveNote().fill("Settled by the second report.");
		await page.getByRole("button", { name: "Mark resolved" }).click();

		await goToTheme(OTHER_THEME);
		await openResolve();
		await resolveNote().fill("The oldest entry goes first.");
		saved({
			curationId: "01938e82-7c00-7a7b-9b10-300000000002",
			themeId: THEME_ID,
			kind: ThemeCurationKind.RESOLVE_QUESTION,
			targetHash: "",
			targetText: "How do remote caches handle stale object files?",
			userNote: "Settled by the second report.",
			augurConversationId: "",
			createdAt: new Date("2026-11-20T00:00:00Z"),
		});
		await settle();

		await expect
			.element(resolveNote())
			.toHaveValue("The oldest entry goes first.");

		await goToTheme(THEME_ID);
		await openResolve();
		await expect.element(resolveNote()).toHaveValue("");
	});

	const curation = (
		kind: ThemeCurationKind,
		over: Partial<ThemeCurationItem> = {},
	): ThemeCurationItem => ({
		curationId: "01938e82-7c00-7a7b-9b10-300000000009",
		themeId: THEME_ID,
		kind,
		targetHash: "",
		targetText: "Does caching help?",
		userNote: "",
		augurConversationId: "",
		createdAt: new Date("2026-11-20T00:00:00Z"),
		...over,
	});
	const openWith = async (...items: ThemeCurationItem[]) => {
		vi.mocked(getTheme).mockResolvedValue(VERSION_2_DATA);
		vi.mocked(listThemeCurations).mockResolvedValueOnce(items);
		await render(Page);
		await settle();
	};
	const section = (id: string) => page.getByTestId(`theme-section-${id}`);

	it("offers to add a question where the questions are, and gives the focus back", async () => {
		await openWith();
		const add = section("open-questions").getByRole("button", {
			name: "Add yours",
		});
		await add.click();
		await expect.element(composer()).toHaveFocus();
		await page.getByRole("button", { name: "Cancel" }).click();
		await expect.element(composer()).not.toBeInTheDocument();
		await expect.element(add).toHaveFocus();
	});

	it("shows the reader's own question as theirs, with its actions", async () => {
		await openWith(curation(ThemeCurationKind.ADD_QUESTION));
		// The reader's own questions come first.
		const own = section("open-questions")
			.getByTestId("theme-open-question-row")
			.first();

		await expect.element(own).toMatchTextContent(/Yours\s*· saved/);
		await expect
			.element(own.getByRole("button", { name: "Resolve" }))
			.toBeVisible();
		await expect
			.element(own.getByRole("link", { name: "Ask Augur" }))
			.toBeVisible();
		await expect
			.element(own.getByRole("button", { name: "Remove" }))
			.toBeVisible();
	});

	const NOTE_ID = "01938e82-7c00-7a7b-9b10-300000000009";
	const noteA = () => curation(ThemeCurationKind.ADD_SEED_NOTE);
	const noteB = () =>
		curation(ThemeCurationKind.ADD_SEED_NOTE, {
			curationId: "01938e82-7c00-7a7b-9b10-300000000010",
			targetText: "Measure on cold runners.",
		});
	const removeFirstNote = () =>
		section("seed-notes")
			.getByRole("button", { name: "Remove" })
			.first()
			.click();
	const removed = () => page.getByText("Does caching help?");
	const sentOnce = (transport = "client-transport") => {
		expect(removeThemeCuration).toHaveBeenCalledTimes(1);
		expect(removeThemeCuration).toHaveBeenCalledWith(transport, NOTE_ID);
	};

	it.each([
		{
			kind: ThemeCurationKind.ADD_QUESTION,
			id: "open-questions",
			message: "Question removed",
		},
		{
			kind: ThemeCurationKind.ADD_SEED_NOTE,
			id: "seed-notes",
			message: "Note removed",
		},
		{
			kind: ThemeCurationKind.PROMOTE_AUGUR_INSIGHT,
			id: "promoted-insights",
			message: "Saved answer removed",
		},
	])(
		"sends nothing while Undo is there: $message",
		async ({ kind, id, message }) => {
			await openWith(curation(kind));

			await section(id).getByRole("button", { name: "Remove" }).click();
			await expect.element(page.getByText(message)).toBeVisible();
			await expect.element(removed()).not.toBeInTheDocument();
			// The section stays for a question; the others leave with their last row, so the title takes the focus.
			const landing =
				kind === ThemeCurationKind.ADD_QUESTION
					? section(id).getByRole("heading", { level: 2 })
					: page.getByRole("heading", { level: 1 });
			await expect.element(landing).toHaveFocus();

			await page.getByRole("button", { name: "Undo" }).click();

			await expect.element(removed()).toBeVisible();
			expect(removeThemeCuration).not.toHaveBeenCalled();
			expect(curateThemeItem).not.toHaveBeenCalled();
		},
	);

	it("sends the removal once Undo's time is over", {
		timeout: 15000,
	}, async () => {
		await openWith(noteA());
		await removeFirstNote();
		expect(removeThemeCuration).not.toHaveBeenCalled();

		await expect
			.poll(() => vi.mocked(removeThemeCuration).mock.calls.length, {
				timeout: 9000,
			})
			.toBe(1);
		sentOnce();
		await expect
			.element(page.getByRole("button", { name: "Undo" }))
			.not.toBeInTheDocument();
		await expect.element(removed()).not.toBeInTheDocument();
	});

	it("sends the earlier removal at the next one, and ignores a second tap", async () => {
		await openWith(noteA(), noteB());
		// Pressed in the page itself: a slow runner would put more than the hold between two locator clicks.
		const press = () =>
			(
				section("seed-notes")
					.getByRole("button", { name: "Remove" })
					.first()
					.element() as HTMLElement
			).click();
		press();
		await settle(20);
		// The next row has just moved up under the finger.
		press();
		await settle(20);
		expect(removeThemeCuration).not.toHaveBeenCalled();
		await expect
			.element(page.getByText("Measure on cold runners."))
			.toBeVisible();

		await settle(600);
		await removeFirstNote();

		await expect.element(removed()).not.toBeInTheDocument();
		await expect
			.element(page.getByText("Measure on cold runners."))
			.not.toBeInTheDocument();
		sentOnce();
		await page.getByRole("button", { name: "Undo" }).click();
		await expect
			.element(page.getByText("Measure on cold runners."))
			.toBeVisible();
		sentOnce();
	});

	it.each([
		{
			when: "the tab is hidden",
			leave: () => {
				const state = vi
					.spyOn(document, "visibilityState", "get")
					.mockReturnValue("hidden");
				document.dispatchEvent(new Event("visibilitychange"));
				state.mockRestore();
			},
		},
		{
			when: "the document is left",
			leave: () => window.dispatchEvent(new PageTransitionEvent("pagehide")),
		},
	])("sends at once when $when, and withdraws Undo", async ({ leave }) => {
		await openWith(noteA());
		await removeFirstNote();

		leave();

		sentOnce("keepalive-transport");
		await expect
			.element(page.getByRole("button", { name: "Undo" }))
			.not.toBeInTheDocument();
	});

	it("sends a waiting removal when the reader leaves the screen", async () => {
		vi.mocked(getTheme).mockResolvedValue(VERSION_2_DATA);
		vi.mocked(listThemeCurations).mockResolvedValueOnce([noteA()]);
		const view = await render(Page);
		await settle();
		await removeFirstNote();

		await view.unmount();

		sentOnce("keepalive-transport");
	});

	it("sends a waiting removal when the reader moves to another theme", async () => {
		await openWith(noteA());
		await removeFirstNote();

		await goToTheme(OTHER_THEME);

		sentOnce("keepalive-transport");
	});

	it("does not hold back a removal in another section", async () => {
		await openWith(
			noteA(),
			curation(ThemeCurationKind.ADD_QUESTION, {
				curationId: "01938e82-7c00-7a7b-9b10-300000000011",
				targetText: "Who evicts?",
			}),
		);
		await removeFirstNote();
		await section("open-questions")
			.getByRole("button", { name: "Remove" })
			.click();

		await expect.element(page.getByText("Who evicts?")).not.toBeInTheDocument();
		sentOnce();
	});

	it("keeps a removed row away when the screen is opened again at once", async () => {
		vi.mocked(getTheme).mockResolvedValue(VERSION_2_DATA);
		// The server's list lags behind the removal.
		vi.mocked(listThemeCurations).mockResolvedValue([noteA()]);
		const first = await render(Page);
		await settle();
		await removeFirstNote();
		await first.unmount();

		await render(Page);
		await settle();

		sentOnce("keepalive-transport");
		await expect.element(removed()).not.toBeInTheDocument();
	});

	it("puts the row back and says so where it was when sending fails", async () => {
		vi.mocked(removeThemeCuration).mockRejectedValueOnce(
			new Error("unavailable"),
		);
		await openWith(noteA(), noteB());
		await removeFirstNote();
		await settle(600);
		await removeFirstNote();

		await expect.element(removed()).toBeVisible();
		await expect
			.element(section("seed-notes").getByTestId("theme-curation-error"))
			.toMatchTextContent("Could not remove that. It is still saved.");
	});

	it("shows the row that could not be removed, after the version has changed", async () => {
		let fail: (reason: Error) => void = () => {};
		vi.mocked(removeThemeCuration).mockReturnValueOnce(
			new Promise((_resolve, reject) => {
				fail = reject;
			}),
		);
		await openWith(noteA());
		await removeFirstNote();
		currentPageURL = new URL(
			`http://localhost/knowledge/themes/${THEME_ID}?version=1`,
		);
		await settle();
		await expect.element(removed()).not.toBeInTheDocument();

		fail(new Error("unavailable"));

		await expect.element(removed()).toBeVisible();
		await expect
			.element(section("seed-notes").getByTestId("theme-curation-error"))
			.toMatchTextContent("Could not remove that. It is still saved.");
	});

	it("keeps a row that is waiting to be removed hidden when the list is read again", async () => {
		vi.mocked(listArticleAnnotations).mockRejectedValueOnce(
			new Error("unavailable"),
		);
		vi.mocked(listThemeCurations).mockResolvedValue([noteA()]);
		vi.mocked(getTheme).mockResolvedValue(VERSION_2_DATA);
		await render(Page);
		await settle();
		await removeFirstNote();

		await page
			.getByTestId("theme-reader-items-error")
			.getByRole("button", { name: "Retry" })
			.click();
		await settle();

		expect(listThemeCurations).toHaveBeenCalledTimes(2);
		await expect.element(removed()).not.toBeInTheDocument();
		expect(removeThemeCuration).not.toHaveBeenCalled();
	});

	const NO_QUESTIONS = { ...VERSION_2_DATA, openQuestions: [] };

	it("does not say there are no questions before it has read them", async () => {
		vi.mocked(getTheme).mockResolvedValue(NO_QUESTIONS);
		vi.mocked(listThemeCurations).mockReturnValueOnce(new Promise(() => {}));
		await render(Page);

		await expect
			.element(section("open-questions"))
			.toMatchTextContent("Loading your questions");
		await expect
			.element(section("open-questions"))
			.not.toMatchTextContent("No open questions yet.");
	});

	it("does not say there are no questions when reading them failed", async () => {
		vi.mocked(getTheme).mockResolvedValue(NO_QUESTIONS);
		vi.mocked(listThemeCurations).mockRejectedValueOnce(
			new Error("unavailable"),
		);
		await render(Page);

		await expect
			.element(section("open-questions"))
			.toMatchTextContent("Could not load your questions.");
		await expect
			.element(section("open-questions"))
			.not.toMatchTextContent("No open questions yet.");
	});

	it("keeps a citation clear of the actions under its sentence", async () => {
		vi.mocked(getTheme).mockResolvedValue({
			...VERSION_2_DATA,
			keyPoints: [{ text: "Yes.", sourceArticleIds: [SRC_1] }],
		});
		await render(Page);
		const row = page.getByTestId("theme-keypoint-row");
		const cite = row.getByRole("button", { name: /^Open source 1/ });
		await expect.element(cite).toBeVisible();

		const box = cite.element().getBoundingClientRect();
		const pin = row
			.getByRole("button", { name: "Pin" })
			.element()
			.getBoundingClientRect();
		expect(box.bottom).toBeLessThanOrEqual(pin.top);
		expect(
			document.elementFromPoint(box.left + box.width / 2, box.bottom - 2),
		).toBe(cite.element());
	});

	it("opens the dismissed points right under the heading", async () => {
		await openWith(
			curation(ThemeCurationKind.DISMISS_KEY_POINT, {
				targetText: "Incremental linking cuts rebuild latency.",
			}),
		);
		const points = section("key-points");
		await points.getByRole("button", { name: "1 dismissed" }).click();

		const list = points.getByTestId("theme-dismissed-list").element();
		expect(list.previousElementSibling?.querySelector("h2")?.textContent).toBe(
			"Key points",
		);
	});

	it("tells the resolution from the question and dates it", async () => {
		await openWith(
			curation(ThemeCurationKind.RESOLVE_QUESTION, {
				targetText: "How do remote caches handle stale object files?",
				userNote: "By content hash.",
			}),
		);
		const questions = section("open-questions");

		await expect
			.element(
				questions.getByText(`Resolved ${formatDate(new Date("2026-11-20"))}`),
			)
			.toBeVisible();
		const note = questions.getByText("By content hash.").element();
		expect(note.classList.contains("t-ui")).toBe(true);
		expect(getComputedStyle(note).fontWeight).toBe("400");
	});

	it("keeps a timeline date with its year on one line", async () => {
		vi.mocked(getTheme).mockResolvedValue({
			...VERSION_2_DATA,
			timeline: [{ date: "2025-11-18", text: "Older.", sourceArticleIds: [] }],
		});
		await render(Page);
		const date = section("timeline").getByText("Nov 18, 2025");
		await expect.element(date).toBeVisible();

		const style = getComputedStyle(date.element());
		expect(date.element().getBoundingClientRect().height).toBeLessThan(
			Number.parseFloat(style.lineHeight) * 1.5,
		);
	});

	it("keeps the focus near a key point that is dismissed and brought back", async () => {
		await openWith();
		const points = section("key-points");
		vi.mocked(curateThemeItem).mockResolvedValueOnce(
			curation(ThemeCurationKind.DISMISS_KEY_POINT, {
				targetText: "Incremental linking cuts rebuild latency.",
			}),
		);

		await points.getByRole("button", { name: "Dismiss" }).click();
		const dismissed = points.getByRole("button", { name: "1 dismissed" });
		await expect.element(dismissed).toHaveFocus();
		await dismissed.click();
		await points.getByRole("button", { name: "Restore" }).click();

		await expect
			.element(points.getByRole("button", { name: "Pin" }))
			.toHaveFocus();
	});

	it("keeps the focus on a question as it is resolved and reopened", async () => {
		await openWith();
		const questions = section("open-questions");
		vi.mocked(curateThemeItem).mockResolvedValueOnce(
			curation(ThemeCurationKind.RESOLVE_QUESTION, {
				targetText: "How do remote caches handle stale object files?",
				userNote: "By content hash.",
			}),
		);

		await questions.getByRole("button", { name: "Resolve" }).click();
		await expect.element(resolveNote()).toHaveFocus();
		await page.getByRole("button", { name: "Mark resolved" }).click();

		const reopen = questions.getByRole("button", { name: "Reopen" });
		await expect.element(reopen).toHaveFocus();
		await expect.element(questions).toMatchTextContent("Resolved");
		await expect.element(questions).toMatchTextContent("By content hash.");
		await reopen.click();
		await expect
			.element(questions.getByRole("button", { name: "Resolve" }))
			.toHaveFocus();
	});

	describe.each([
		{
			action: "Pin",
			start: () =>
				page
					.getByTestId("theme-keypoint-actions")
					.getByRole("button", { name: "Pin" })
					.click(),
		},
		{
			action: "Dismiss",
			start: () =>
				page
					.getByTestId("theme-keypoint-actions")
					.getByRole("button", { name: "Dismiss" })
					.click(),
		},
		{
			action: "an added question",
			start: async () => {
				await page.getByTestId("theme-add-curation-toggle").click();
				await composer().fill("Does caching help?");
				await page.getByRole("button", { name: "Save", exact: true }).click();
			},
		},
		{
			action: "a resolved question",
			start: async () => {
				await openResolve();
				await page.getByRole("button", { name: "Mark resolved" }).click();
			},
		},
	])("when $action fails", ({ start }) => {
		async function failLate(move: () => Promise<void>) {
			vi.mocked(getTheme).mockImplementation(async (_transport, id) =>
				id === THEME_ID ? VERSION_2_DATA : OTHER_DATA,
			);
			let fail: (reason: Error) => void = () => {};
			vi.mocked(curateThemeItem).mockReturnValueOnce(
				new Promise((_resolve, reject) => {
					fail = reject;
				}),
			);
			await render(Page);
			await settle();
			await start();
			await move();
			fail(new Error("unavailable"));
			await settle();
		}

		it("says so on the theme it happened on", async () => {
			await failLate(async () => {});
			await expect
				.element(page.getByTestId("theme-curation-error"))
				.toMatchTextContent(/Could not .*\./);
		});

		it("does not blame the theme the reader moved to", async () => {
			await failLate(() => goToTheme(OTHER_THEME));
			await expect
				.element(page.getByRole("heading", { name: "Build Caches" }))
				.toBeVisible();
			await expect
				.element(page.getByTestId("theme-curation-error"))
				.not.toBeInTheDocument();
		});
	});

	it.each([
		{ name: "pins, questions and notes", list: listThemeCurations },
		{ name: "article takeaways", list: listArticleAnnotations },
	])(
		"says that $name did not load instead of showing none, and reads them again on Retry",
		async ({ list }) => {
			vi.mocked(getTheme).mockResolvedValue(VERSION_2_DATA);
			vi.mocked(list).mockRejectedValueOnce(new Error("unavailable"));
			await render(Page);
			await settle();

			const failure = page.getByTestId("theme-reader-items-error");
			await expect.element(failure).toBeVisible();
			await expect
				.element(page.getByRole("heading", { name: "Compiler Toolchains" }))
				.toBeVisible();

			await failure.getByRole("button", { name: "Retry" }).click();
			await expect.element(failure).not.toBeInTheDocument();
			await expect
				.element(page.getByRole("heading", { level: 1 }))
				.toHaveFocus();
			expect(getTheme).toHaveBeenCalledTimes(1);
			expect(list).toHaveBeenCalledTimes(2);
		},
	);
});
