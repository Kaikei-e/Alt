import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import CitationChip from "./CitationChip.svelte";
import CitationRail, { type Citation } from "./CitationRail.svelte";

/**
 * Regression for Svelte each_key_duplicate: WEB (refId "") + legacy (refId "")
 * both evaluated to key "" under `??`, aborting AugurChat mount in E2E.
 */
describe("CitationRail", () => {
	it("renders WEB and legacy citations when both have empty RefID", async () => {
		const externalUrl = "https://example.test/posts/google-health-fitbit";
		const legacyBareUuid = "44444444-4444-4444-8444-444444444444";
		const citations: Citation[] = [
			{
				URL: "",
				Title: "summary",
				Kind: "SUMMARY",
				RefID: "22222222-2222-4222-8222-222222222222",
			},
			{
				URL: "",
				Title: "article",
				Kind: "ARTICLE",
				RefID: "33333333-3333-4333-8333-333333333333",
			},
			{
				URL: externalUrl,
				Title: "Reference",
				Kind: "WEB",
				RefID: "",
			},
			{
				URL: legacyBareUuid,
				Title: "legacy",
				Kind: "UNSPECIFIED",
				RefID: "",
			},
		];

		await render(CitationRail, { props: { citations } });

		await expect.element(page.getByText("summary")).toBeInTheDocument();
		await expect.element(page.getByText("article")).toBeInTheDocument();
		await expect.element(page.getByText("Reference")).toBeInTheDocument();
		await expect.element(page.getByText("legacy")).toBeInTheDocument();
	});

	it("renders related citations with empty RefID without key collision", async () => {
		const citations: Citation[] = [
			{
				URL: "",
				Title: "Direct",
				Kind: "ARTICLE",
				RefID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			},
		];
		const relatedCitations: Citation[] = [
			{ URL: "", Title: "Neighbor A", Kind: "ARTICLE", RefID: "" },
			{ URL: "", Title: "Neighbor B", Kind: "ARTICLE", RefID: "" },
		];

		await render(CitationRail, { props: { citations, relatedCitations } });

		await expect.element(page.getByText("Neighbor A")).toBeInTheDocument();
		await expect.element(page.getByText("Neighbor B")).toBeInTheDocument();
	});

	it("groups several chunks sharing one article RefID into one entry listing all [n] numbers without each_key_duplicate", async () => {
		const sharedRefId = "55555555-5555-4555-8555-555555555555";
		const sharedUrl = "https://example.test/articles/shared";
		const citations: Citation[] = Array.from({ length: 9 }, () => ({
			URL: sharedUrl,
			Title: "Synthetic Nine-Chunk Article",
			Kind: "ARTICLE" as const,
			RefID: sharedRefId,
		}));
		const onSelect = vi.fn();

		await render(CitationRail, { props: { citations, onSelect } });

		const entries = document.querySelectorAll(
			'ol[aria-labelledby="rail-citations-heading"] > li',
		);
		expect(entries).toHaveLength(1);

		const titleLink = entries[0]?.querySelector("a.item-title");
		expect(titleLink?.textContent?.trim()).toBe("Synthetic Nine-Chunk Article");
		expect(titleLink?.getAttribute("href")).toBe(`/articles/${sharedRefId}`);

		for (let n = 1; n <= 9; n++) {
			const btn = page.getByRole("button", {
				name: `Select citation ${n}`,
				exact: true,
			});
			await expect.element(btn).toBeInTheDocument();
			await expect.element(btn).toHaveTextContent(`[${n}]`);
		}

		await page
			.getByRole("button", { name: "Select citation 9", exact: true })
			.click();
		expect(onSelect).toHaveBeenCalledWith(8);
	});

	it("groups interleaved citations by RefID while preserving original [n] numbering", async () => {
		const idA = "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa";
		const idB = "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb";
		const citations: Citation[] = [
			{ URL: "", Title: "Article Alpha", Kind: "ARTICLE", RefID: idA },
			{ URL: "", Title: "Article Beta", Kind: "ARTICLE", RefID: idB },
			{
				URL: "https://example.test/alpha",
				Title: "Article Alpha",
				Kind: "ARTICLE",
				RefID: idA,
			},
			{ URL: "", Title: "Article Alpha", Kind: "ARTICLE", RefID: idA },
		];
		const onSelect = vi.fn();

		await render(CitationRail, { props: { citations, onSelect } });

		const entries = document.querySelectorAll(
			'ol[aria-labelledby="rail-citations-heading"] > li',
		);
		expect(entries).toHaveLength(2);

		expect(entries[0]?.querySelector("a.item-title")?.textContent?.trim()).toBe(
			"Article Alpha",
		);
		expect(entries[0]?.textContent).toContain("[1]");
		expect(entries[0]?.textContent).toContain("[3]");
		expect(entries[0]?.textContent).toContain("[4]");
		expect(entries[0]?.textContent).not.toContain("[2]");

		expect(entries[1]?.querySelector("a.item-title")?.textContent?.trim()).toBe(
			"Article Beta",
		);
		expect(entries[1]?.textContent).toContain("[2]");

		await page
			.getByRole("button", { name: "Select citation 4", exact: true })
			.click();
		expect(onSelect).toHaveBeenCalledWith(3);
	});

	it("groups citations sharing the same URL when RefID is missing", async () => {
		const sharedUrl = "https://example.test/posts/shared-web";
		const otherUrl = "https://example.test/posts/other-web";
		const citations: Citation[] = [
			{ URL: sharedUrl, Title: "Web Source A", Kind: "WEB", RefID: "" },
			{ URL: otherUrl, Title: "Web Source B", Kind: "WEB", RefID: "" },
			{ URL: sharedUrl, Title: "Web Source A", Kind: "WEB", RefID: "" },
		];

		await render(CitationRail, { props: { citations } });

		const entries = document.querySelectorAll(
			'ol[aria-labelledby="rail-citations-heading"] > li',
		);
		expect(entries).toHaveLength(2);

		expect(
			entries[0]?.querySelector("a.item-title")?.getAttribute("href"),
		).toBe(sharedUrl);
		expect(entries[0]?.textContent).toContain("[1]");
		expect(entries[0]?.textContent).toContain("[3]");

		expect(
			entries[1]?.querySelector("a.item-title")?.getAttribute("href"),
		).toBe(otherUrl);
		expect(entries[1]?.textContent).toContain("[2]");
	});

	it("keeps citations with both empty RefID and empty URL distinct without key collision", async () => {
		const citations: Citation[] = [
			{ URL: "", Title: "Orphan One", Kind: "UNSPECIFIED", RefID: "" },
			{ URL: "", Title: "Orphan Two", Kind: "UNSPECIFIED", RefID: "" },
		];

		await render(CitationRail, { props: { citations } });

		const entries = document.querySelectorAll(
			'ol[aria-labelledby="rail-citations-heading"] > li',
		);
		expect(entries).toHaveLength(2);
		await expect.element(page.getByText("Orphan One")).toBeInTheDocument();
		await expect.element(page.getByText("Orphan Two")).toBeInTheDocument();
	});

	it("resolves each inline CitationChip [n] to its grouped rail entry", async () => {
		const idA = "cccccccc-3333-4333-8333-cccccccccccc";
		const idB = "dddddddd-4444-4444-8444-dddddddddddd";
		const citations: Citation[] = [
			{ URL: "", Title: "Grouped Article A", Kind: "ARTICLE", RefID: idA },
			{ URL: "", Title: "Grouped Article A", Kind: "ARTICLE", RefID: idA },
			{ URL: "", Title: "Separate Article B", Kind: "ARTICLE", RefID: idB },
			{ URL: "", Title: "Grouped Article A", Kind: "ARTICLE", RefID: idA },
		];

		let selectedIndex = -1;
		const onChipSelect = (idx: number) => {
			selectedIndex = idx;
		};

		const rail = await render(CitationRail, {
			props: { citations, activeIndex: selectedIndex },
		});
		for (let i = 0; i < citations.length; i++) {
			await render(CitationChip, {
				props: { index: i, onSelect: onChipSelect },
			});
		}

		// Clicking inline chip [4] (0-based index 3) must activate grouped entry 0 (Article A).
		await page.getByRole("button", { name: "Citation 4", exact: true }).click();
		expect(selectedIndex).toBe(3);
		await rail.rerender({ citations, activeIndex: selectedIndex });

		let railItems = document.querySelectorAll(
			'ol[aria-labelledby="rail-citations-heading"] > li .rail-item',
		);
		expect(railItems).toHaveLength(2);
		expect(railItems[0]?.classList.contains("is-active")).toBe(true);
		expect(railItems[1]?.classList.contains("is-active")).toBe(false);

		// Clicking inline chip [3] (0-based index 2) must activate entry 1 (Article B).
		await page.getByRole("button", { name: "Citation 3", exact: true }).click();
		expect(selectedIndex).toBe(2);
		await rail.rerender({ citations, activeIndex: selectedIndex });

		railItems = document.querySelectorAll(
			'ol[aria-labelledby="rail-citations-heading"] > li .rail-item',
		);
		expect(railItems[0]?.classList.contains("is-active")).toBe(false);
		expect(railItems[1]?.classList.contains("is-active")).toBe(true);

		// Clicking inline chip [2] (0-based index 1) must activate grouped entry 0 (Article A).
		await page.getByRole("button", { name: "Citation 2", exact: true }).click();
		expect(selectedIndex).toBe(1);
		await rail.rerender({ citations, activeIndex: selectedIndex });

		railItems = document.querySelectorAll(
			'ol[aria-labelledby="rail-citations-heading"] > li .rail-item',
		);
		expect(railItems[0]?.classList.contains("is-active")).toBe(true);
		expect(railItems[1]?.classList.contains("is-active")).toBe(false);
	});

	it("renders related citations that share one article RefID and URL", async () => {
		const sharedRefId = "77777777-7777-4777-8777-777777777777";
		const sharedUrl = "https://example.test/articles/neighbor";
		const citations: Citation[] = [
			{
				URL: "",
				Title: "Direct source",
				Kind: "ARTICLE",
				RefID: "66666666-6666-4666-8666-666666666666",
			},
		];
		const relatedCitations: Citation[] = [
			{
				URL: sharedUrl,
				Title: "Neighbor shared one",
				Kind: "ARTICLE",
				RefID: sharedRefId,
			},
			{
				URL: sharedUrl,
				Title: "Neighbor shared two",
				Kind: "ARTICLE",
				RefID: sharedRefId,
			},
		];

		await render(CitationRail, { props: { citations, relatedCitations } });

		await expect
			.element(page.getByText("Neighbor shared one"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Neighbor shared two"))
			.toBeInTheDocument();
	});
});
