import { beforeEach, describe, expect, it, vi } from "vitest";

import { fallback } from "./+server";

function makeEvent(
	path: string,
	token: string | null = "backend-token",
	extraHeaders: Record<string, string> = {},
) {
	return {
		request: new Request(`http://localhost/api/v2/${path}`, {
			method: "POST",
			headers: { "content-type": "application/json", ...extraHeaders },
			body: "{}",
		}),
		params: { path },
		locals: { backendToken: token },
	} as unknown as Parameters<typeof fallback>[0];
}

describe("POST /api/v2/[...path]", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.stubGlobal(
			"fetch",
			vi.fn(async () => new Response("{}", { status: 200 })),
		);
	});

	// The proxy attaches a valid backend token to whatever path the caller
	// picked. Without an allowlist, a self-registered user could steer it at
	// the service-to-service RPC surface, which has no user-JWT check of its
	// own.
	//
	// ADR-000954 moved that surface: `services.backend.v1.BackendInternalService`
	// is retired and its capabilities live on `services.datahub.v1.DataHubService`
	// in alt-data-hub. The retired path stays in the table — it must remain
	// refused rather than merely unrouted — and the live one sits beside it.
	// Both gates on this hop are now allowlists: this proxy and the BFF each
	// generate their set from the same `(alt.api.v1.visibility)` proto option
	// (ADR-000955), so an east-west service is denied by construction at both
	// and can only become reachable by annotating its proto. `alt.*` is not a
	// pass: the `alt.preprocessor.v2` row is an alt-rooted name absent from the
	// generated list, and default-deny still refuses it. The assertion pins
	// that none of these is ever added by accident.
	it.each([
		"services.datahub.v1.DataHubService/CreateArticle",
		"services.datahub.v1.DataHubService/ListArticlesWithTags",
		"services.datahub.v1.DataHubService/ListRecapArticles",
		"services.backend.v1.BackendInternalService/CreateArticle",
		"services.sovereign.v1.KnowledgeSovereignService/AppendKnowledgeEvent",
		"alt.preprocessor.v2.PreProcessorService/Summarize",
		"alt.knowledge_home.v1.KnowledgeHomeAdminService/StartReproject",
	])("refuses to proxy %s", async (path) => {
		const res = await fallback(makeEvent(path));

		expect(res.status).toBe(404);
		expect(globalThis.fetch).not.toHaveBeenCalled();
	});

	it.each([
		"alt.feeds.v2.FeedService/GetFeedStats",
		"alt.articles.v2.ArticleService/GetArticle",
		"alt.knowledge_home.v1.KnowledgeHomeService/GetKnowledgeHome",
	])("proxies %s", async (path) => {
		const res = await fallback(makeEvent(path));

		expect(res.status).toBe(200);
		expect(globalThis.fetch).toHaveBeenCalledTimes(1);
	});

	it("still requires a backend token", async () => {
		const res = await fallback(
			makeEvent("alt.feeds.v2.FeedService/GetFeedStats", null),
		);

		expect(res.status).toBe(401);
		expect(globalThis.fetch).not.toHaveBeenCalled();
	});

	it("rejects Sec-Fetch-Site: cross-site when Origin header is absent", async () => {
		const res = await fallback(
			makeEvent("alt.feeds.v2.FeedService/GetFeedStats", "backend-token", {
				"Sec-Fetch-Site": "cross-site",
			}),
		);

		expect(res.status).toBe(403);
		expect(globalThis.fetch).not.toHaveBeenCalled();
	});

	it("allows Sec-Fetch-Site: same-origin when Origin header is absent", async () => {
		const res = await fallback(
			makeEvent("alt.feeds.v2.FeedService/GetFeedStats", "backend-token", {
				"Sec-Fetch-Site": "same-origin",
			}),
		);

		expect(res.status).toBe(200);
		expect(globalThis.fetch).toHaveBeenCalledTimes(1);
	});
});

// The allowlist is generated per *service* from `(alt.api.v1.visibility)`, and
// the gate reads only the service half of the path, so a new procedure on an
// already-public service is proxyable the moment its proto lands — nothing to
// regenerate, and nothing to hand-edit. Pinned because the alternative
// (discovering it as a 404 from the browser) is indistinguishable from the RPC
// not being deployed.
describe("procedures on an already-public service", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.stubGlobal(
			"fetch",
			vi.fn(async () => new Response("{}", { status: 200 })),
		);
	});

	it("proxies alt.articles.v2.ArticleService/BatchPrefetchArticleContent", async () => {
		const res = await fallback(
			makeEvent("alt.articles.v2.ArticleService/BatchPrefetchArticleContent"),
		);

		expect(res.status).toBe(200);
		expect(globalThis.fetch).toHaveBeenCalledTimes(1);
	});
});

// Bun gives up on a silent upstream after 300 s, sooner than the slowest RPCs
// send their first byte. Waiting without that limit is only safe because the
// reader leaving, or the edge giving up, still ends the request.
describe("waiting for a slow backend", () => {
	it("sets no time limit of its own and ends with the caller", async () => {
		const fetchMock = vi.fn<typeof fetch>(async () => new Response("{}"));
		vi.stubGlobal("fetch", fetchMock);
		const event = makeEvent("alt.tts.v1.TTSService/SynthesizeStream");

		await fallback(event);

		const init = fetchMock.mock.calls[0]?.[1];
		expect(init).toMatchObject({ timeout: false });
		expect(init?.signal).toBe(event.request.signal);
	});
});
