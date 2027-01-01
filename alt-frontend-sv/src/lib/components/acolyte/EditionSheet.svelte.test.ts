import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

import EditionSheet from "./EditionSheet.svelte";

const versions = [
	{
		versionNo: 2,
		changeReason: "Section rerun: market_trends",
		createdAt: "2025-04-07T09:00:00Z",
		changeItems: [
			{
				fieldName: "section:market_trends",
				changeKind: "regenerated",
				oldFingerprint: "",
				newFingerprint: "a",
			},
		],
	},
	{
		versionNo: 1,
		changeReason: "Initial generation",
		createdAt: "2025-04-01T09:00:00Z",
		changeItems: [],
	},
];

describe("EditionSheet", () => {
	it("lists the editions with their dates and what changed", async () => {
		await render(EditionSheet, {
			props: { open: true, versions, onclose: vi.fn() },
		});

		const sheet = page.getByTestId("history-sheet");
		await expect.element(sheet.getByText("Editions")).toBeVisible();
		await expect
			.element(sheet.getByRole("listitem").first())
			.toMatchTextContent(
				/Edition 2.*Apr 7, 2025.*Section rerun.*Rewrote Market trends/,
			);
		await expect
			.element(sheet.getByRole("listitem").nth(1))
			.toMatchTextContent(/Edition 1.*Initial generation/);
	});

	it("closes with the sheet's own button", async () => {
		const onclose = vi.fn();
		await render(EditionSheet, {
			props: { open: true, versions: [], onclose },
		});

		await expect.element(page.getByText("No editions yet.")).toBeVisible();
		await page.getByRole("button", { name: "Close" }).click();
		expect(onclose).toHaveBeenCalled();
	});
});
