import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { MOCK_VERSIONS } from "./acolyte-fixtures";
import MobileAcolyteHistorySheet from "./MobileAcolyteHistorySheet.svelte";

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

describe("MobileAcolyteHistorySheet", () => {
	it("renders Editions heading when open", async () => {
		await render(MobileAcolyteHistorySheet, {
			props: {
				open: true,
				versions: MOCK_VERSIONS,
				onClose: vi.fn(),
			},
		});

		await expect.element(page.getByText("Editions")).toBeInTheDocument();
	});

	it("renders version items with edition number", async () => {
		await render(MobileAcolyteHistorySheet, {
			props: {
				open: true,
				versions: MOCK_VERSIONS,
				onClose: vi.fn(),
			},
		});

		await expect.element(page.getByText("Ed. 2")).toBeInTheDocument();
		await expect.element(page.getByText("Ed. 1")).toBeInTheDocument();
	});

	it("renders change reason", async () => {
		await render(MobileAcolyteHistorySheet, {
			props: {
				open: true,
				versions: MOCK_VERSIONS,
				onClose: vi.fn(),
			},
		});

		await expect
			.element(page.getByText("Full pipeline run"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Initial generation"))
			.toBeInTheDocument();
	});

	it("renders change tags with field names", async () => {
		await render(MobileAcolyteHistorySheet, {
			props: {
				open: true,
				versions: MOCK_VERSIONS,
				onClose: vi.fn(),
			},
		});

		// MOCK_VERSIONS touches `overview` and `market_trends` in both editions,
		// so a field name on its own resolves to two tags (strict mode
		// violation). Assert the whole tag — change-kind icon plus field name —
		// which is what a change tag actually is and is unique per edition.
		await expect.element(page.getByText("~ overview")).toBeInTheDocument();
		await expect.element(page.getByText("↻ market_trends")).toBeInTheDocument();
		await expect.element(page.getByText("+ overview")).toBeInTheDocument();
		await expect.element(page.getByText("+ market_trends")).toBeInTheDocument();
	});

	it("shows empty state when no versions", async () => {
		await render(MobileAcolyteHistorySheet, {
			props: {
				open: true,
				versions: [],
				onClose: vi.fn(),
			},
		});

		await expect
			.element(page.getByText(/no versions recorded/i))
			.toBeInTheDocument();
	});
});
