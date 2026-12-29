import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	MOCK_REPORT,
	MOCK_SECTIONS,
} from "#lib/components/mobile/acolyte/acolyte-fixtures.js";

const rpc = vi.hoisted(() => ({
	getReport: vi.fn(),
	listReportVersions: vi.fn(),
	rerunSection: vi.fn(),
	deleteReport: vi.fn(),
}));

vi.mock("#lib/connect/acolyte.js", async (importOriginal) => ({
	...(await importOriginal<typeof import("#lib/connect/acolyte.js")>()),
	...rpc,
}));

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("$app/state", () => ({
	page: {
		data: {},
		state: {},
		params: { id: "rpt-001" },
		url: new URL("http://localhost/acolyte/reports/rpt-001"),
	},
}));

import { AcolyteRpcError } from "#lib/connect/acolyte.js";
import Page from "./+page.svelte";

const ARTICLE_ID = "01938e82-7c00-7a7b-9b10-200000000001";
const QUOTE = "Line three doubled its output in the spring.";

function reportWithCitation(citation: Record<string, unknown>) {
	return {
		report: MOCK_REPORT,
		sections: [
			{
				...MOCK_SECTIONS[0],
				body: "Output doubled [S1].",
				citationsJson: JSON.stringify([
					{ claim_id: "overview-1", quote: QUOTE, ...citation },
				]),
			},
		],
	};
}

describe.each([
	{ width: 1280, height: 800 },
	{ width: 393, height: 851 },
])("/acolyte/reports/[id] at $width px", ({ width, height }) => {
	beforeEach(async () => {
		vi.clearAllMocks();
		await page.viewport(width, height);
		rpc.listReportVersions.mockResolvedValue({ versions: [] });
		rpc.getReport.mockResolvedValue({
			report: MOCK_REPORT,
			sections: MOCK_SECTIONS,
		});
	});

	const source = () => page.getByRole("listitem").filter({ hasText: QUOTE });

	it("opens a cited article in Alt and its original page apart", async () => {
		rpc.getReport.mockResolvedValue(
			reportWithCitation({
				source_type: "article",
				source_id: ARTICLE_ID,
				short_id: "S1",
				title: "Factory output report",
				url: "https://factory.example/output",
				published_at: "2026-12-03T00:00:00Z",
			}),
		);
		await render(Page);

		await expect.element(source().getByText("[S1]")).toBeVisible();
		await expect.element(source().getByText(/Dec 3, 2026/)).toBeVisible();
		await expect
			.element(source().getByRole("link", { name: "Factory output report" }))
			.toHaveAttribute("href", `/articles/${ARTICLE_ID}`);
		const original = source().getByRole("link", { name: /original/i });
		await expect
			.element(original)
			.toHaveAttribute("href", "https://factory.example/output");
		await expect.element(original).toHaveAttribute("target", "_blank");
		await expect
			.element(original)
			.toHaveAttribute("rel", "noopener noreferrer");
	});

	it("opens the article of a report written before titles were stored", async () => {
		rpc.getReport.mockResolvedValue(
			reportWithCitation({ source_type: "article", source_id: ARTICLE_ID }),
		);
		await render(Page);

		await expect.element(source().getByText("[overview-1]")).toBeVisible();
		await expect
			.element(source().getByRole("link", { name: "Open article" }))
			.toHaveAttribute("href", `/articles/${ARTICLE_ID}`);
		expect(source().getByRole("link").elements()).toHaveLength(1);
	});

	it.each([
		{
			name: "a source that is not an article",
			citation: { source_type: "memo", source_id: ARTICLE_ID },
		},
		{
			name: "an article without a usable id",
			citation: { source_type: "article", source_id: "../settings" },
		},
		{
			name: "a script in place of a link",
			citation: {
				source_type: "memo",
				source_id: "m-1",
				url: "javascript:alert(1)",
			},
		},
	])("does not link $name", async ({ citation }) => {
		rpc.getReport.mockResolvedValue(reportWithCitation(citation));
		await render(Page);

		await expect
			.element(
				source().getByText(`${citation.source_type}:${citation.source_id}`),
			)
			.toBeVisible();
		expect(source().getByRole("link").elements()).toHaveLength(0);
	});

	it("rewrites a section once however often Rerun is pressed", async () => {
		let finish: (value: { runId: string }) => void = () => {};
		rpc.rerunSection.mockReturnValue(
			new Promise((resolve) => {
				finish = resolve;
			}),
		);
		await render(Page);
		const rerun = page.getByRole("button", { name: /rerun/i });
		await expect.element(rerun).toBeEnabled();

		const button = rerun.element() as HTMLButtonElement;
		button.click();
		button.click();

		expect(rpc.rerunSection).toHaveBeenCalledTimes(1);
		await expect.element(rerun).toBeDisabled();
		await expect.element(page.getByText("Rerunning…")).toBeVisible();

		finish({ runId: "" });
		await expect.element(rerun).toBeEnabled();
		expect(rpc.getReport).toHaveBeenCalledTimes(2);
	});

	it("drops the failure of the last rerun when the next one starts", async () => {
		rpc.rerunSection.mockRejectedValueOnce(new Error("The writer is busy."));
		await render(Page);
		const rerun = page.getByRole("button", { name: /rerun/i });
		await rerun.click();
		await expect.element(page.getByText("The writer is busy.")).toBeVisible();

		rpc.rerunSection.mockResolvedValue({ runId: "" });
		await rerun.click();
		await expect.element(rerun).toBeEnabled();
		await expect
			.element(page.getByText("The writer is busy."))
			.not.toBeInTheDocument();
	});

	it("does not send the reader looking for a cancel that is not there", async () => {
		rpc.deleteReport.mockRejectedValue(
			new AcolyteRpcError("failed_precondition", "active run"),
		);
		await render(Page);
		await page.getByRole("button", { name: /^delete/i }).click();
		await page.getByRole("button", { name: "Confirm delete" }).click();

		await expect
			.element(page.getByText(/generation in progress/i))
			.toBeVisible();
		await expect.element(page.getByText(/or cancel/i)).not.toBeInTheDocument();
	});
});
