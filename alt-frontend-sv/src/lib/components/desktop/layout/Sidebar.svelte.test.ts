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

	it("renders unified primary navigation links (Today, Themes, Gallery, Search) and omits retired Home/Trail", async () => {
		pageState.url = new URL("http://localhost/dashboard");
		await render(Sidebar);

		const todayLink = page.getByRole("link", { name: "Today" });
		await expect.element(todayLink).toBeInTheDocument();
		await expect.element(todayLink).toHaveAttribute("href", "/today");

		await expect
			.element(page.getByRole("link", { name: /Knowledge Home/i }))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Your Trail" }))
			.not.toBeInTheDocument();

		const recapToggle = page.getByRole("button", { name: "Recap" });
		await recapToggle.click();
		const morningLetterLink = page.getByRole("link", {
			name: "Morning Letter",
		});
		await expect.element(morningLetterLink).toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Evening Pulse" }))
			.not.toBeInTheDocument();

		const themesLink = page.getByRole("link", { name: "Themes" });
		await expect.element(themesLink).toBeInTheDocument();
		await expect.element(themesLink).toHaveAttribute("href", "/knowledge");

		const galleryLink = page.getByRole("link", { name: "Gallery" });
		await expect.element(galleryLink).toBeInTheDocument();
		await expect
			.element(galleryLink)
			.toHaveAttribute("href", "/feeds/visual-preview");

		const searchLink = page.getByRole("link", { name: "Search" });
		await expect.element(searchLink).toBeInTheDocument();
		await expect.element(searchLink).toHaveAttribute("href", "/search");
	});

	it("marks Today active on /today", async () => {
		pageState.url = new URL("http://localhost/today");
		await render(Sidebar);

		await expect
			.element(page.getByRole("link", { name: "Today" }))
			.toHaveAttribute("aria-current", "page");
		await expect
			.element(page.getByRole("link", { name: "Themes" }))
			.not.toHaveAttribute("aria-current", "page");
	});

	it("marks Themes active on /knowledge and /knowledge/themes/*", async () => {
		pageState.url = new URL(
			"http://localhost/knowledge/themes/01938e82-7c00-7a7b-9b10-000000000001",
		);
		await render(Sidebar);

		await expect
			.element(page.getByRole("link", { name: "Themes" }))
			.toHaveAttribute("aria-current", "page");
		await expect
			.element(page.getByRole("link", { name: "Today" }))
			.not.toHaveAttribute("aria-current", "page");
	});

	it("surfaces /settings/notifications inside the Settings section", async () => {
		await render(Sidebar);

		const settingsToggle = page.getByRole("button", { name: "Settings" });
		await expect.element(settingsToggle).toBeInTheDocument();
		await settingsToggle.click();

		const feedsLink = page.getByRole("link", { name: "Manage Feed Links" });
		await expect.element(feedsLink).toBeInTheDocument();
		await expect.element(feedsLink).toHaveAttribute("href", "/settings/feeds");

		const notificationsLink = page.getByRole("link", { name: "Notifications" });
		await expect.element(notificationsLink).toBeInTheDocument();
		await expect
			.element(notificationsLink)
			.toHaveAttribute("href", "/settings/notifications");
	});

	it("hides admin-gated links when isAdmin is false", async () => {
		await render(Sidebar, { props: { isAdmin: false } });

		await expect
			.element(page.getByRole("button", { name: "Admin" }))
			.not.toBeInTheDocument();
	});

	it("shows admin-gated links when isAdmin is true", async () => {
		await render(Sidebar, { props: { isAdmin: true } });

		const adminToggle = page.getByRole("button", { name: "Admin" });
		await expect.element(adminToggle).toBeInTheDocument();
		await adminToggle.click();

		const opsLink = page.getByRole("link", { name: "Knowledge Home Ops" });
		await expect.element(opsLink).toBeInTheDocument();
		await expect
			.element(opsLink)
			.toHaveAttribute("href", "/admin/knowledge-home");

		const monitorLink = page.getByRole("link", { name: "System Monitor" });
		await expect.element(monitorLink).toBeInTheDocument();
		await expect.element(monitorLink).toHaveAttribute("href", "/admin/monitor");
	});

	it("leaves out the screens of stacks that are not set up", async () => {
		pageState.data = {
			userRole: "user",
			absentStacks: ["rag", "recap", "acolyte"],
		};
		const { container } = await render(Sidebar);

		await expect
			.element(page.getByRole("link", { name: "Today" }))
			.toBeVisible();
		await page.getByRole("button", { name: "Recap" }).click();
		const hrefs = [...container.querySelectorAll("a")].map((a) =>
			a.getAttribute("href"),
		);
		expect(hrefs).toContain("/dashboard");
		expect(
			hrefs.filter((href) => /^\/(augur|recap|acolyte)/.test(href ?? "")),
		).toEqual([]);
		expect(page.getByRole("button", { name: "Augur" }).elements()).toEqual([]);
	});
});
