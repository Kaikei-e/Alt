import type { IsCurrent, LatestRequest } from "./latest-request.js";

/** The pages after the first. A failure leaves the rows and the cursor alone, and `failed` keeps the list from asking until the reader's Retry. */
export function createLoadMore(latest: LatestRequest) {
	let loading = $state(false);
	let failed = $state(false);

	return {
		get loading() {
			return loading;
		},
		get failed() {
			return failed;
		},
		/** `fetchPage` asks `isCurrent` before it writes, and throws when the page did not arrive. */
		async run(fetchPage: (isCurrent: IsCurrent) => Promise<void>) {
			if (loading) return;
			const isCurrent = latest.current();
			loading = true;
			failed = false;
			try {
				await fetchPage(isCurrent);
			} catch (err) {
				if (!isCurrent()) return;
				console.error("Failed to load more:", err);
				failed = true;
			} finally {
				if (isCurrent()) loading = false;
			}
		},
		/** For a new question: what was on its way no longer concerns this list. */
		reset() {
			loading = false;
			failed = false;
		},
	};
}

export type LoadMore = ReturnType<typeof createLoadMore>;
