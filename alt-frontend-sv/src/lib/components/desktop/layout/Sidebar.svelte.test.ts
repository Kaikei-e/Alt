import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { pageState } = vi.hoisted(() => {
	type Data = { userRole?: string; absentStacks?: string[] };
	const value: { url: URL; data: Data } = {
		url: new URL("http://localhost/home"),
		data: { userRole: "user" },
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
			set data(next: Data) {
				value.data = next;
			},
		},
	};
});

vi.mock("$app/state", () => ({ page: pageState }));

import Sidebar from "./Sidebar.svelte";

describe("Desktop Sidebar", () => {
	beforeEach(() => {
		pageState.url = new URL("http://localhost/today");
		pageState.data = { userRole: "user" };
	});

	const links = () =>
		[...document.querySelectorAll("aside a")].map((a) => a.textContent?.trim());
	const link = (name: string) => page.getByRole("link", { name, exact: true });

	it("is a flat list under the product name, with nothing to open by hand", async () => {
		await render(Sidebar);

		await expect.element(page.getByText("Alt", { exact: true })).toBeVisible();
		expect(links()).toEqual([
			"Today",
			"Gallery",
			"Library",
			"Themes",
			"Search",
			"3-Day Recap",
			"Ask Augur",
			"Acolyte Reports",
			"Statistics",
			"Settings",
		]);
		expect(
			page
				.getByRole("button")
				.elements()
				.map((b) => b.textContent?.trim()),
		).toEqual(["Log out"]);
		await expect.element(link("Library")).toHaveAttribute("href", "/feeds");
		await expect.element(link("Themes")).toHaveAttribute("href", "/knowledge");
	});

	it("marks where the reader is", async () => {
		await render(Sidebar);

		await expect.element(link("Today")).toHaveAttribute("aria-current", "page");
		await expect.element(link("Themes")).not.toHaveAttribute("aria-current");
	});

	it("shows under the current destination the screens that belong to it", async () => {
		pageState.url = new URL("http://localhost/feeds/favorites");
		await render(Sidebar);

		await expect
			.element(link("Favorites"))
			.toHaveAttribute("aria-current", "page");
		await expect.element(link("Library")).not.toHaveAttribute("aria-current");
		expect(links()).toEqual(
			expect.arrayContaining(["Viewed", "Tag Trail", "Tag Verse"]),
		);
		expect(links()).not.toContain("Takeaways");
	});

	it("keeps Themes current on a theme", async () => {
		pageState.url = new URL(
			"http://localhost/knowledge/themes/01938e82-7c00-7a7b-9b10-000000000001",
		);
		await render(Sidebar);

		await expect
			.element(link("Themes"))
			.toHaveAttribute("aria-current", "page");
		await expect.element(link("Takeaways")).toBeVisible();
	});

	it("reaches both settings screens", async () => {
		pageState.url = new URL("http://localhost/settings/notifications");
		await render(Sidebar);

		await expect
			.element(link("Feeds"))
			.toHaveAttribute("href", "/settings/feeds");
		await expect
			.element(link("Notifications"))
			.toHaveAttribute("aria-current", "page");
	});

	it.each([
		[false, []],
		[true, ["System Monitor", "Knowledge Home"]],
	])(
		"shows the operator screens when isAdmin is %s",
		async (isAdmin, shown) => {
			pageState.url = new URL("http://localhost/stats");
			await render(Sidebar, { props: { isAdmin } });

			expect(
				links().filter((l) => /System Monitor|Knowledge Home/.test(l ?? "")),
			).toEqual(shown);
			await expect.element(link("Job Status")).toBeVisible();
		},
	);

	it("leaves out the screens of stacks that are not set up", async () => {
		pageState.data = {
			userRole: "user",
			absentStacks: ["rag", "recap", "acolyte"],
		};
		const { container } = await render(Sidebar);

		await expect.element(link("Today")).toBeVisible();
		const hrefs = [...container.querySelectorAll("a")].map((a) =>
			a.getAttribute("href"),
		);
		expect(hrefs).toContain("/dashboard");
		expect(
			hrefs.filter((href) => /^\/(augur|recap|acolyte)/.test(href ?? "")),
		).toEqual([]);
	});
});
