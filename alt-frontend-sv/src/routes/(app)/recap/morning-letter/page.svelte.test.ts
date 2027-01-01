import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { MorningLetterDocument } from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

const { pageState } = vi.hoisted(() => {
	const value: {
		url: URL;
		data: {
			letter: MorningLetterDocument | null;
			requestedDate: string | null;
			error: string | null;
			absentStacks?: string[];
		};
	} = {
		url: new URL("http://localhost/recap/morning-letter"),
		data: {
			letter: null,
			requestedDate: null,
			error: null,
		},
	};
	return {
		pageState: {
			get url() {
				return value.url;
			},
			set url(next: URL) {
				value.url = next;
			},
			get data() {
				return value.data;
			},
			set data(next: typeof value.data) {
				value.data = next;
			},
		},
	};
});

vi.mock("$app/state", () => ({ page: pageState }));

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamMorningLetterChat: vi.fn(() => ({ abort: vi.fn() })),
}));

let currentLetterState = $state({
	letter: null as MorningLetterDocument | null,
	sources: [],
	enrichments: [],
	letterLoading: false,
	sourcesLoading: false,
	enrichmentsLoading: false,
	error: null as Error | null,
	regenerating: false,
	regenerateCooldownMsg: null as string | null,
	showEdition: vi.fn(),
	fetchLetter: vi.fn(),
	fetchByDate: vi.fn(),
	regenerate: vi.fn(),
});

vi.mock("#lib/hooks/useMorningLetter.svelte.js", () => ({
	useMorningLetter: () => currentLetterState,
}));

import "../../../layout.css";
import Page from "./+page.svelte";

function makeLetter(
	overrides: Record<string, unknown> = {},
): MorningLetterDocument {
	return {
		$typeName: "alt.morning_letter.v2.MorningLetterDocument",
		id: "letter-001",
		targetDate: "2026-04-07",
		editionTimezone: "Asia/Tokyo",
		isDegraded: false,
		schemaVersion: 1,
		generationRevision: 1,
		model: "gemma4-e4b",
		createdAt: {
			$typeName: "google.protobuf.Timestamp",
			seconds: BigInt(1700000000),
			nanos: 0,
		},
		etag: '"rev-1"',
		body: {
			$typeName: "alt.morning_letter.v2.MorningLetterBody",
			lead: "Key developments across AI and web engineering.",
			generatedAt: {
				$typeName: "google.protobuf.Timestamp",
				seconds: BigInt(1700000000),
				nanos: 0,
			},
			sourceRecapWindowDays: 3,
			throughLine: "Inference efficiency and browser standards converge.",
			sections: [],
		},
		surfaceStatus: {
			$typeName: "alt.recap.v2.RecapSurfaceStatus",
			generatedAt: "2026-04-07T06:00:00Z",
			windowStart: "2026-04-04T06:00:00Z",
			windowEnd: "2026-04-07T06:00:00Z",
			isStale: false,
			staleAfter: "2026-04-07T09:00:00Z",
			degradationReasons: [],
		},
		...overrides,
	} as unknown as MorningLetterDocument;
}

describe("Morning Letter page freshness and wording", () => {
	beforeEach(async () => {
		await page.viewport(1024, 768);
		pageState.data = { letter: null, requestedDate: null, error: null };
		currentLetterState.letter = makeLetter();
	});

	it("names the screen and the edition's day", async () => {
		currentLetterState.letter = makeLetter({
			surfaceStatus: {
				$typeName: "alt.recap.v2.RecapSurfaceStatus",
				generatedAt: "2026-04-07T06:00:00Z",
				windowStart: "2026-04-04T06:00:00Z",
				windowEnd: "2026-04-07T06:00:00Z",
				isStale: false,
				staleAfter: "2026-04-07T09:00:00Z",
				degradationReasons: [],
			},
		});

		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1 }))
			.toHaveTextContent("Morning Letter");
		await expect.element(page.getByText("Tue, Apr 7")).toBeVisible();
		expect(page.getByRole("alert").elements()).toHaveLength(0);
	});

	it("says what is old and why when the letter is stale", async () => {
		currentLetterState.letter = makeLetter({
			surfaceStatus: {
				$typeName: "alt.recap.v2.RecapSurfaceStatus",
				generatedAt: "2026-04-07T06:00:00Z",
				windowStart: "2026-04-04T06:00:00Z",
				windowEnd: "2026-04-07T06:00:00Z",
				isStale: true,
				staleAfter: "2026-04-07T09:00:00Z",
				degradationReasons: [
					{
						$typeName: "alt.recap.v2.RecapDegradationReason",
						code: "placeholder_output",
						detail: "",
					},
				],
			},
		});

		await render(Page);

		await expect.element(page.getByText("Tue, Apr 7")).toBeVisible();

		const alertEl = page.getByRole("alert");
		await expect.element(alertEl).toMatchTextContent("This was last updated");
		await expect
			.element(alertEl)
			.toMatchTextContent("a newer update has not completed.");
		await expect
			.element(alertEl)
			.toMatchTextContent(
				"The AI draft had empty or placeholder sections, so this letter shows extracted excerpts instead.",
			);
	});

	for (const width of [1280, 393]) {
		it(`offers questions about the letter only where they can be answered, at ${width}px`, async () => {
			await page.viewport(width, 800);
			currentLetterState.letter = makeLetter();
			currentLetterState.letterLoading = false;
			currentLetterState.error = null;
			const data = { letter: null, requestedDate: null, error: null };
			const chat = () =>
				page
					.getByRole("textbox", { name: "Ask about this letter" })
					.elements()[0] ?? null;

			pageState.data = data;
			const first = await render(Page);
			expect(chat()).not.toBeNull();
			await first.unmount();

			pageState.data = { ...data, absentStacks: ["rag"] };
			await render(Page);
			expect(chat()).toBeNull();
		});
	}

	it("keeps one thread when the screen is turned", async () => {
		await page.viewport(1280, 800);
		await render(Page);
		const box = page.getByRole("textbox", { name: "Ask about this letter" });
		await box.fill("What changed?");

		await page.viewport(393, 851);

		await expect.element(box).toHaveValue("What changed?");
	});

	it("asks right after the sources, ahead of the related stories", async () => {
		currentLetterState.enrichments = [
			{
				articleId: "a1",
				sectionKey: "overnight",
				articleTitle: "Linkers",
				tags: [],
				relatedArticles: [],
			},
		] as never;
		await render(Page);

		const at = (name: string) => page.getByRole("region", { name }).element();
		await expect.element(page.getByRole("textbox")).toBeVisible();
		expect(
			at("Develop from here").compareDocumentPosition(at("Related stories")) &
				Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
		currentLetterState.enrichments = [];
	});

	it("starts a new thread for another edition", async () => {
		await render(Page);
		const box = page.getByRole("textbox", { name: "Ask about this letter" });
		await box.fill("What changed?");
		await page.getByRole("button", { name: "Ask", exact: true }).click();
		await expect
			.element(page.getByRole("heading", { name: "What changed?" }))
			.toBeVisible();

		currentLetterState.letter = makeLetter({ id: "letter-002" });

		await expect
			.element(page.getByRole("heading", { name: "What changed?" }))
			.not.toBeInTheDocument();
	});
});
