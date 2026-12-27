/** A stack the quick start leaves out, by the name `altctl up` takes. */
export type OptionalStack = "acolyte" | "rag" | "recap" | "tts";

export interface OptionalFeature {
	name: string;
	stack: OptionalStack;
	path: string;
}

const OPTIONAL_FEATURES: OptionalFeature[] = [
	{ name: "Ask Augur", stack: "rag", path: "/augur" },
	{ name: "Recap", stack: "recap", path: "/recap" },
	{ name: "Themes", stack: "recap", path: "/knowledge/themes" },
	{ name: "Acolyte Reports", stack: "acolyte", path: "/acolyte" },
];

/** The feature a path belongs to, when the stack it runs in is absent. */
export function absentFeatureAt(
	pathname: string,
	absentStacks: OptionalStack[] = [],
): OptionalFeature | undefined {
	return OPTIONAL_FEATURES.find(
		({ path, stack }) =>
			absentStacks.includes(stack) &&
			(pathname === path || pathname.startsWith(`${path}/`)),
	);
}
