import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import {
	GlobalSearchService,
	SearchEverythingResponseSchema,
} from "#lib/gen/alt/search/v2/global_search_pb.js";
import { searchEverything } from "./global_search";

describe("article hits", () => {
	it("keep their publication date, and none when the server knows none", async () => {
		const transport = createRouterTransport(({ service }) => {
			service(GlobalSearchService, {
				searchEverything: () =>
					create(SearchEverythingResponseSchema, {
						articleSection: {
							hits: [
								{ id: "dated", publishedAt: "2026-04-18T09:00:00Z" },
								{ id: "undated" },
							],
						},
					}),
			});
		});

		const { articleSection } = await searchEverything(transport, "library");

		expect(articleSection?.hits.map((hit) => hit.publishedAt)).toEqual([
			"2026-04-18T09:00:00Z",
			undefined,
		]);
	});
});
