import { defineParams } from "@sveltejs/kit/params";
import { matchFrontendPath } from "./frontendPath.ts";

export const params = defineParams({
	frontendPath: matchFrontendPath,
});
