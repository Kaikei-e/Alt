import { describe, expect, it, vi } from "vitest";
import type { BeforeNavigate } from "$app/navigation";
import { openInNewBuild } from "./new-build";

type Overrides = Partial<Record<keyof BeforeNavigate, unknown>>;

function navigate(overrides: Overrides) {
	const cancel = vi.fn();
	const open = vi.fn();
	const navigation = {
		from: { route: { id: "/(app)/today" }, url: new URL("http://a/today") },
		to: { route: { id: "/(app)/menu" }, url: new URL("http://a/menu?x=1") },
		type: "link",
		shallow: false,
		willUnload: false,
		cancel,
		...overrides,
	} as unknown as BeforeNavigate;
	return { navigation, cancel, open };
}

describe("openInNewBuild", () => {
	it("opens the tapped screen as a new document once a newer build is out", () => {
		const { navigation, cancel, open } = navigate({});

		openInNewBuild(navigation, true, open);

		expect(open).toHaveBeenCalledExactlyOnceWith("http://a/menu?x=1");
		expect(cancel).toHaveBeenCalledTimes(1);
	});

	it.each<[string, Overrides, boolean]>([
		["the build is current", {}, false],
		["the browser is already leaving", { willUnload: true }, true],
		["an article opens over the screen", { shallow: true }, true],
		["the reader goes back", { type: "popstate" }, true],
		["there is no destination", { to: null }, true],
		[
			"the screen only changes its own query",
			{
				to: {
					route: { id: "/(app)/today" },
					url: new URL("http://a/today?x=1"),
				},
			},
			true,
		],
	])("does nothing when %s", (_name, overrides, outdated) => {
		const { navigation, cancel, open } = navigate(overrides);

		openInNewBuild(navigation, outdated, open);

		expect(open).not.toHaveBeenCalled();
		expect(cancel).not.toHaveBeenCalled();
	});
});
