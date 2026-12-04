import { describe, expect, it } from "vitest";
import { isFrontendPath, matchFrontendPath } from "./frontendPath";
import { params } from "./index";

describe("frontendPath param matcher", () => {
	describe("edge-routed non-frontend prefixes (excluded)", () => {
		it.each([
			"ory",
			"ory/",
			"ory/self-service/registration/browser",
			"ory/self-service/login/browser",
			"ory/self-service/logout",
			"ory/sessions/whoami",
			"api/v1/sse",
			"api/v1/sse/",
			"api/v1/sse/stream",
			"v1/images/proxy",
			"v1/images/proxy/",
			"v1/images/proxy/sig/aHR0cHM6Ly9leGFtcGxlLmNvbQ",
		])("rejects %s so SvelteKit falls back to native navigation", (input) => {
			expect(isFrontendPath(input)).toBe(false);
			expect(matchFrontendPath(input)).toBeUndefined();

			const result = params.frontendPath["~standard"].validate(input);
			expect(result).toHaveProperty("issues");
		});
	});

	describe("frontend catch-all paths (matched -> 404)", () => {
		it.each([
			"nonexistent",
			"a/b/c/d",
			"orytest",
			"story",
			"history",
			"api/v1/sse-other",
			"api/v1/other",
			"v1/images/proxy-other",
			"v1/images",
			"",
		])("accepts %s so the catch-all route renders 404", (input) => {
			expect(isFrontendPath(input)).toBe(true);
			expect(matchFrontendPath(input)).toBe(input);

			const result = params.frontendPath["~standard"].validate(input);
			expect(result).toEqual({ value: input });
		});
	});
});
