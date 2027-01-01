import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../routes/layout.css";
import RecapTopic from "./RecapTopic.svelte";

const POINTS = [1, 2, 3, 4].map(
	(n) => `要点${n}では、${"長い説明が続く。".repeat(60)}[${n > 2 ? 9 : n}]`,
);
const GENRE = {
	genre: "software_dev",
	summary: ["止め方を切り替えられる実行環境", ...POINTS].join("\n"),
	topTerms: ["wasm", "runtime"],
	articleCount: 2,
	clusterCount: 1,
	bullets: POINTS,
	evidenceLinks: [1, 2].map((n) => ({
		articleId: `art-${n}`,
		title: `記事その${n}`,
		sourceUrl: `https://example.com/${n}`,
		publishedAt: "2026-01-02T10:00:00Z",
		lang: "ja",
	})),
	references: [1, 2].map((id) => ({
		id,
		url: `https://example.com/${id}`,
		domain: "example.com",
		articleId: `art-${id}`,
	})),
};

describe("RecapTopic", () => {
	it("leads with the headline under a readable genre and lists every source", async () => {
		await render(RecapTopic, { props: { genre: GENRE } });

		await expect
			.element(page.getByRole("heading", { level: 2 }).first())
			.toHaveTextContent("止め方を切り替えられる実行環境");
		await expect
			.element(page.getByText("Software dev · 2 articles · 1 cluster"))
			.toBeVisible();
		await expect.element(page.getByText("wasm, runtime")).toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "記事その2" }))
			.toHaveAttribute("href", "https://example.com/2");
		expect(
			page.getByRole("link", { name: "Source 1" }).elements(),
		).toHaveLength(1);
		// A marker with no source stays as the words it came as.
		expect(document.body.textContent).toContain("[9]");
	});

	it("holds the sources back until they are asked for, when it can collapse", async () => {
		await render(RecapTopic, { props: { genre: GENRE, collapsible: true } });
		expect(page.getByRole("link", { name: "記事その1" }).elements()).toEqual(
			[],
		);
		expect(page.getByRole("listitem").elements()).toHaveLength(3);

		const toggle = page.getByRole("button", { name: "See the 2 sources" });
		await toggle.click();

		await expect
			.element(page.getByRole("link", { name: "記事その1" }))
			.toBeVisible();
		await expect.element(page.getByText("要点4では")).toBeVisible();

		await page.getByRole("button", { name: "Hide sources" }).click();
		expect(page.getByRole("link", { name: "記事その1" }).elements()).toEqual(
			[],
		);
	});

	it("goes to the source a number stands for", async () => {
		await render(RecapTopic, { props: { genre: GENRE } });

		await page.getByRole("link", { name: "Source 2" }).click();

		await expect
			.poll(() => document.activeElement?.textContent)
			.toBe("記事その2");
		expect(location.hash).toBe("");
	});
});
