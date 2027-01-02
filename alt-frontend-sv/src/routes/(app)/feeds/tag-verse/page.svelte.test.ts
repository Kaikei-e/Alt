import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { fetchTagCloud } from "#lib/connect/index.js";
import { goto } from "$app/navigation";

const nav = vi.hoisted(() => ({
	came: undefined as
		| ((navigation: { type: string; shallow: boolean }) => void)
		| undefined,
	kept: undefined as
		| { capture: () => unknown; restore: (saved: unknown) => void }
		| undefined,
}));

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	afterNavigate: (callback: typeof nav.came) => {
		nav.came = callback;
	},
	snapshot: (options: typeof nav.kept) => {
		nav.kept = options;
	},
}));

// The desktop branch mounts a WebGL scene through Threlte, whose dev tooling
// pulls a build of tweakpane this bundler cannot resolve — the import error
// takes the whole file down before a test runs. Nothing here asserts on the
// scene; a no-op component is exactly what a Svelte 5 client component is.
vi.mock("#lib/components/desktop/tag-verse/TagVerseScreen.svelte", () => ({
	default: () => {},
}));

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	fetchTagCloud: vi.fn().mockResolvedValue({
		tags: [
			{
				tagName: "wasm",
				articleCount: 24,
				clusterId: 1,
				positionX: 0,
				positionY: 0,
				positionZ: 0,
			},
		],
		edges: [],
	}),
}));

import Page from "./+page.svelte";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

/** The media query listener fires off a browser event, so yield a frame. */
async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 50));
}

describe("Tag Verse page", () => {
	const tag = () => page.getByRole("link", { name: "wasm, 24 articles" });

	it("lists the tags on a phone instead of sending the reader away", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle();

		await expect.element(tag()).toBeVisible();
		expect(goto).not.toHaveBeenCalled();
	});

	it("goes between the list and the wide screen as the window turns", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await expect.element(tag()).toBeVisible();

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();
		expect(tag().elements()).toHaveLength(0);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await expect.element(tag()).toBeVisible();
		expect(goto).not.toHaveBeenCalled();
	});
});

describe("Tag Verse page keeps what the reader had", () => {
	const filter = () => page.getByLabelText("Find a tag");
	const tag = () => page.getByRole("link", { name: "wasm, 24 articles" });

	beforeEach(async () => {
		vi.mocked(fetchTagCloud).mockClear();
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
	});

	it("keeps the filter and asks for the tags once across a turn and back", async () => {
		await render(Page);
		await filter().fill("was");

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();
		await page.viewport(PORTRAIT.width, PORTRAIT.height);

		await expect.element(filter()).toHaveValue("was");
		expect(fetchTagCloud).toHaveBeenCalledTimes(1);
	});

	it("brings the filter back on the way back from a tag", async () => {
		const first = await render(Page);
		await filter().fill("was");
		const saved = nav.kept?.capture();
		await first.unmount();

		await render(Page);
		await expect.element(tag()).toBeVisible();
		nav.came?.({ type: "popstate", shallow: false });
		nav.kept?.restore(saved);

		await expect.element(filter()).toHaveValue("was");
	});
});
