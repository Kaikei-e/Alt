import { createRawSnippet } from "svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { mockPage, refreshAll, mockNavigating } = vi.hoisted(() => ({
	mockPage: {
		url: new URL("http://localhost/home"),
		params: {},
		state: {},
		data: {} as { absentStacks?: string[] },
	},
	refreshAll: vi.fn(),
	mockNavigating: {
		type: "goto" as "goto" | null,
		shallow: true,
		from: null,
		to: null,
		delta: null,
		willUnload: false,
		complete: Promise.resolve(),
	},
}));

vi.mock("$app/state", () => ({
	get navigating() {
		return mockNavigating;
	},
	page: mockPage,
}));

vi.mock("$app/navigation", () => ({
	afterNavigate: vi.fn(),
	beforeNavigate: vi.fn(),
	goto: vi.fn().mockResolvedValue(undefined),
	pushState: vi.fn(),
	replaceState: vi.fn(),
	refreshAll,
}));

vi.mock("#lib/stores/loading.svelte.js", () => ({
	getLoadingStore: () => ({ isDesktopLoading: false }),
}));

import Layout from "./+layout.svelte";

const children = createRawSnippet(() => ({
	render: () => `<div data-testid="layout-child">Child Content</div>`,
}));

describe("(app) +layout.svelte navigation loader", () => {
	beforeEach(() => {
		mockNavigating.type = "goto";
		mockNavigating.shallow = true;
	});

	it("does not render SystemLoader when navigating is shallow", async () => {
		mockNavigating.shallow = true;
		const { container } = await render(Layout, { props: { children } });

		expect(container.querySelector('[data-testid="system-loader"]')).toBeNull();
	});

	it("renders SystemLoader when navigating is not shallow", async () => {
		mockNavigating.shallow = false;
		const { container } = await render(Layout, { props: { children } });

		expect(
			container.querySelector('[data-testid="system-loader"]'),
		).not.toBeNull();
		await expect.element(page.getByTestId("system-loader")).toBeInTheDocument();
	});
});

describe("(app) +layout.svelte on a screen whose stack is not set up", () => {
	beforeEach(() => {
		mockNavigating.type = null;
		mockPage.data = { absentStacks: ["rag", "recap", "acolyte"] };
		refreshAll.mockReset().mockResolvedValue(undefined);
	});

	for (const [path, name, stack] of [
		["/augur", "Ask Augur", "rag"],
		["/augur/conv-1", "Ask Augur", "rag"],
		["/recap/cards", "Recap", "recap"],
		["/knowledge/themes/theme-1", "Themes", "recap"],
		["/acolyte/new", "Acolyte Reports", "acolyte"],
	] as const) {
		it(`names the stack to add instead of opening ${path}`, async () => {
			mockPage.url = new URL(`http://localhost${path}`);
			await render(Layout, { props: { children } });

			await expect.element(page.getByRole("heading", { name })).toBeVisible();
			await expect
				.element(page.getByText("not set up on this server"))
				.toBeVisible();
			await expect
				.element(page.getByText(`./bin/altctl up ${stack}`))
				.toBeVisible();
			expect(page.getByTestId("layout-child").elements()).toHaveLength(0);
		});
	}

	it("looks again on request", async () => {
		mockPage.url = new URL("http://localhost/augur");
		await render(Layout, { props: { children } });

		await page.getByRole("button", { name: "Check again" }).click();

		expect(refreshAll).toHaveBeenCalledTimes(1);
	});

	it("opens every other screen, and that one once its stack is there", async () => {
		mockPage.url = new URL("http://localhost/knowledge");
		const first = await render(Layout, { props: { children } });
		await expect.element(page.getByTestId("layout-child")).toBeVisible();
		await first.unmount();

		mockPage.url = new URL("http://localhost/augur");
		mockPage.data = { absentStacks: ["recap"] };
		await render(Layout, { props: { children } });
		await expect.element(page.getByTestId("layout-child")).toBeVisible();
	});
});
