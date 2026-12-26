import type { Reroute } from "@sveltejs/kit/hooks";
import { isBuildScript } from "#lib/missing-build-script.js";

// SvelteKit answers 404 for missing files under /_app before `handle` runs, unless they are rerouted.
export const reroute: Reroute = ({ url }) =>
	isBuildScript(url.pathname) ? "/missing-build-script" : undefined;
