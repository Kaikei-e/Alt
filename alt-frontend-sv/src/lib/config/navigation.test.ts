import { Layers } from "@lucide/svelte";
import { describe, expect, it } from "vitest";
import {
	currentHref,
	getSidebarEntries,
	getVisibleMobileMenuSections,
	MOBILE_MENU_SECTIONS,
	NAV_TABS,
	type SidebarEntry,
} from "./navigation";

const tree = (entries: SidebarEntry[]) =>
	entries.map((e) => [
		[e.label, e.href],
		(e.children ?? []).map((c) => [c.label, c.href]),
	]);

const menu = (
	isAdmin: boolean,
	absent: Parameters<typeof getSidebarEntries>[1] = [],
) =>
	getVisibleMobileMenuSections(isAdmin, absent).map((s) => [
		s.title,
		s.items.map((i) => i.label),
	]);

const menuHrefs = MOBILE_MENU_SECTIONS.flatMap((s) =>
	s.items.map((i) => i.href),
);

describe("NAV_TABS", () => {
	it("has the five phone destinations in order", () => {
		expect(NAV_TABS.map((t) => [t.label, t.href])).toEqual([
			["Today", "/today"],
			["Swipe", "/feeds/swipe/visual-preview"],
			["Gallery", "/feeds/visual-preview"],
			["Themes", "/knowledge"],
			["Menu", "/menu"],
		]);
		expect(NAV_TABS[1]?.icon).toBe(Layers);
	});
});

describe("getSidebarEntries", () => {
	it("is a flat list of destinations, each with the screens under it", () => {
		expect(tree(getSidebarEntries(true))).toEqual([
			[["Today", "/today"], []],
			[["Gallery", "/feeds/visual-preview"], []],
			[
				["Library", "/feeds"],
				[
					["Favorites", "/feeds/favorites"],
					["Viewed", "/feeds/viewed"],
					["Tag Trail", "/feeds/tag-trail"],
					["Tag Verse", "/feeds/tag-verse"],
				],
			],
			[["Themes", "/knowledge"], [["Takeaways", "/knowledge/takeaways"]]],
			[["Search", "/search"], []],
			[
				["3-Day Recap", "/recap"],
				[
					["Topic Cards", "/recap/cards"],
					["Morning Letter", "/recap/morning-letter"],
					["Daily Pulse", "/dashboard"],
				],
			],
			[["Ask Augur", "/augur"], [["History", "/augur/history"]]],
			[["Acolyte Reports", "/acolyte"], []],
			[
				["Statistics", "/stats"],
				[
					["Job Status", "/recap/job-status"],
					["System Monitor", "/admin/monitor"],
					["Knowledge Home", "/admin/knowledge-home"],
				],
			],
			[
				["Settings", "/settings/feeds"],
				[
					["Feeds", "/settings/feeds"],
					["Notifications", "/settings/notifications"],
				],
			],
		]);
	});

	it("keeps the operator screens to admins", () => {
		const statistics = getSidebarEntries(false).find(
			(e) => e.label === "Statistics",
		);
		expect(statistics?.children?.map((c) => c.label)).toEqual(["Job Status"]);
	});

	it("lists on its own a screen whose parent stack is not set up", () => {
		expect(
			getSidebarEntries(false, ["rag", "recap", "acolyte"]).map((e) => e.label),
		).toEqual([
			"Today",
			"Gallery",
			"Library",
			"Themes",
			"Search",
			"Daily Pulse",
			"Statistics",
			"Settings",
		]);
	});
});

describe("currentHref", () => {
	it.each([
		["/today", "/today"],
		["/feeds", "/feeds"],
		["/feeds/favorites", "/feeds/favorites"],
		["/feeds/visual-preview", "/feeds/visual-preview"],
		["/feeds/search", "/search"],
		["/knowledge/themes/01938e82", "/knowledge"],
		["/knowledge/takeaways", "/knowledge/takeaways"],
		["/augur/01938e82", "/augur"],
		["/augur/history", "/augur/history"],
		["/acolyte/reports/1", "/acolyte"],
		["/settings/feeds", "/settings/feeds"],
		["/admin/monitor", "/admin/monitor"],
		["/feeds/swipe/visual-preview", undefined],
		["/articles/01938e82", undefined],
	])("places %s", (pathname, href) => {
		expect(currentHref(pathname)).toBe(href);
	});
});

describe("mobile menu", () => {
	it("is a list of destinations in four groups", () => {
		expect(menu(true)).toEqual([
			["", ["Search"]],
			["Browse", ["Library", "Favorites", "Viewed", "Tag Trail", "Tag Verse"]],
			[
				"Digest and ask",
				[
					"3-Day Recap",
					"Morning Letter",
					"Daily Pulse",
					"Ask Augur",
					"History",
					"Acolyte Reports",
				],
			],
			[
				"Alt",
				[
					"Feeds",
					"Notifications",
					"Statistics",
					"Job Status",
					"System Monitor",
					"Knowledge Home",
				],
			],
		]);
	});

	it("names each place as the sidebar does", () => {
		const names = new Map(
			getSidebarEntries(true)
				.flatMap((e) => [e, ...(e.children ?? [])])
				.map((d) => [d.href, d.label]),
		);
		for (const item of MOBILE_MENU_SECTIONS.flatMap((s) => s.items)) {
			expect(item.label).toBe(names.get(item.href));
		}
	});

	it("repeats no bottom tab and no href", () => {
		for (const tab of NAV_TABS) expect(menuHrefs).not.toContain(tab.href);
		expect(new Set(menuHrefs).size).toBe(menuHrefs.length);
	});

	it("leaves retired screens and the tag list without a tag out", () => {
		for (const href of [
			"/home",
			"/loop",
			"/knowledge/trail",
			"/articles/by-tag",
		]) {
			expect(menuHrefs).not.toContain(href);
		}
	});

	it("keeps the operator screens to admins", () => {
		const hrefs = getVisibleMobileMenuSections(false).flatMap((s) =>
			s.items.map((i) => i.href),
		);
		expect(hrefs).not.toContain("/admin/monitor");
		expect(hrefs).not.toContain("/admin/knowledge-home");
		expect(hrefs).toContain("/recap/job-status");
	});

	it("leaves out the screens of stacks that are not set up, and nothing else", () => {
		const shown = (absent: ("acolyte" | "rag" | "recap")[]) =>
			getVisibleMobileMenuSections(true, absent).flatMap((s) =>
				s.items.map((i) => i.href),
			);
		const hidden = (absent: ("acolyte" | "rag" | "recap")[]) =>
			shown([]).filter((href) => !shown(absent).includes(href));

		expect(hidden(["rag"])).toEqual(["/augur", "/augur/history"]);
		expect(hidden(["recap"])).toEqual([
			"/recap",
			"/recap/morning-letter",
			"/recap/job-status",
		]);
		expect(hidden(["acolyte"])).toEqual(["/acolyte"]);
	});
});
