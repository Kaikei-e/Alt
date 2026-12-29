import { Layers } from "@lucide/svelte";
import { describe, expect, it } from "vitest";
import {
	getVisibleMobileMenuSections,
	MOBILE_MENU_SECTIONS,
	NAV_TABS,
} from "./navigation";

describe("NAV_TABS", () => {
	it("has exactly 5 tabs", () => {
		expect(NAV_TABS).toHaveLength(5);
	});

	it("has Today, Swipe, Gallery, Themes, Menu in order", () => {
		expect(NAV_TABS.map((t) => t.label)).toEqual([
			"Today",
			"Swipe",
			"Gallery",
			"Themes",
			"Menu",
		]);
	});

	it("maps labels to expected hrefs", () => {
		expect(NAV_TABS.map((t) => t.href)).toEqual([
			"/today",
			"/feeds/swipe/visual-preview",
			"/feeds/visual-preview",
			"/knowledge",
			"/menu",
		]);
	});

	it("assigns an icon component to every tab", () => {
		for (const tab of NAV_TABS) {
			expect(tab.icon).toBeDefined();
		}
	});

	it("uses Layers icon for Swipe tab", () => {
		const swipeTab = NAV_TABS.find((t) => t.label === "Swipe");
		expect(swipeTab?.icon).toBe(Layers);
	});
});

describe("MOBILE_MENU_SECTIONS", () => {
	it.each(["/feeds/tag-verse", "/dashboard"])(
		"says that %s, which sends a phone to Today, is for the desktop",
		(href) => {
			const item = MOBILE_MENU_SECTIONS.flatMap((s) => s.items).find(
				(i) => i.href === href,
			);
			expect(item?.badge).toBe("Desktop");
		},
	);

	it("exposes non-empty sections", () => {
		expect(MOBILE_MENU_SECTIONS.length).toBeGreaterThan(0);
		for (const section of MOBILE_MENU_SECTIONS) {
			expect(section.items.length).toBeGreaterThan(0);
		}
	});

	it("includes Search and Augur in Menu and omits primary tabs and retired Home/Trail", () => {
		const hrefs = MOBILE_MENU_SECTIONS.flatMap((s) =>
			s.items.map((i) => i.href),
		);
		expect(hrefs).toContain("/search");
		expect(hrefs).toContain("/augur");
		expect(hrefs).not.toContain("/home");
		expect(hrefs).not.toContain("/knowledge");
		expect(hrefs).not.toContain("/knowledge/trail");
		expect(hrefs).not.toContain("/feeds/swipe/visual-preview");
		expect(hrefs).not.toContain("/feeds/visual-preview");
		expect(hrefs).not.toContain("/today");
		expect(hrefs).not.toContain("/feeds/swipe");
		expect(hrefs).toContain("/recap");
		expect(hrefs).toContain("/recap/morning-letter");
		expect(hrefs).not.toContain("/recap/evening-pulse");
		expect(hrefs).toContain("/recap/job-status");
		expect(hrefs).toContain("/feeds");
		expect(hrefs).toContain("/feeds/favorites");
		expect(hrefs).toContain("/feeds/viewed");
		expect(hrefs).toContain("/feeds/tag-trail");
		expect(hrefs).toContain("/acolyte");
		expect(hrefs).toContain("/augur/history");
		expect(hrefs).toContain("/stats");
		expect(hrefs).toContain("/settings/feeds");
		expect(hrefs).toContain("/admin/monitor");
	});

	it("does not duplicate primary tab destinations", () => {
		const tabHrefs = new Set(NAV_TABS.map((t) => t.href));
		const menuHrefs = MOBILE_MENU_SECTIONS.flatMap((s) =>
			s.items.map((i) => i.href),
		);
		for (const href of menuHrefs) {
			expect(tabHrefs.has(href)).toBe(false);
		}
	});

	it("has no duplicate hrefs across all menu items", () => {
		const menuHrefs = MOBILE_MENU_SECTIONS.flatMap((s) =>
			s.items.map((i) => i.href),
		);
		expect(new Set(menuHrefs).size).toBe(menuHrefs.length);
	});

	it("does not surface the retired Knowledge Loop route anywhere in the menu", () => {
		const menuHrefs = MOBILE_MENU_SECTIONS.flatMap((s) =>
			s.items.map((i) => i.href),
		);
		expect(menuHrefs).not.toContain("/loop");
	});
});

describe("getVisibleMobileMenuSections", () => {
	it("hides requiresAdmin items when not admin", () => {
		const sections = getVisibleMobileMenuSections(false);
		const adminItems = sections
			.flatMap((s) => s.items)
			.filter((i) => i.requiresAdmin);
		expect(adminItems).toHaveLength(0);
	});

	it("reveals requiresAdmin items when admin", () => {
		const visible = getVisibleMobileMenuSections(true);
		const all = MOBILE_MENU_SECTIONS.flatMap((s) => s.items);
		const visibleAll = visible.flatMap((s) => s.items);
		expect(visibleAll).toHaveLength(all.length);
	});

	it("drops sections that become empty after filtering", () => {
		const nonAdmin = getVisibleMobileMenuSections(false);
		for (const section of nonAdmin) {
			expect(section.items.length).toBeGreaterThan(0);
		}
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
		expect(
			getVisibleMobileMenuSections(true, ["recap"]).map((s) => s.title),
		).not.toContain("Recap");
	});
});
