import { describe, expect, it } from "vitest";
import { MOBILE_MENU_SECTIONS } from "#lib/config/navigation.js";
import { getVisibleSections, MENU_SECTIONS } from "./menu-page";

describe("menu-page", () => {
	it("hands the menu the sections of navigation.ts", () => {
		expect(MENU_SECTIONS).toBe(MOBILE_MENU_SECTIONS);
		expect(getVisibleSections(true)).toEqual(MENU_SECTIONS);
	});
});
