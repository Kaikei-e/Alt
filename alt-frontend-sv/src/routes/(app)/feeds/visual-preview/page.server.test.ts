import { beforeEach, describe, expect, it, vi } from "vitest";

const mockGetFeedsWithCursor = vi.fn();

vi.mock("#lib/server/feed-api.js", () => ({
	getFeedsWithCursor: (...args: unknown[]) => mockGetFeedsWithCursor(...args),
}));

import { load } from "./+page.server.js";

describe("/feeds/visual-preview +page.server.ts", () => {
	beforeEach(() => {
		mockGetFeedsWithCursor.mockReset();
	});

	it("does not issue an unused GetUnreadFeeds call on route load", async () => {
		const result = await load({
			request: new Request("http://localhost/feeds/visual-preview"),
			locals: { backendToken: "token" },
			fetch: vi.fn(),
		} as unknown as Parameters<typeof load>[0]);

		expect(result).toEqual({ initialFeeds: [] });
		expect(mockGetFeedsWithCursor).not.toHaveBeenCalled();
	});
});
