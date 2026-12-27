import type { IsCurrent, LatestRequest } from "./latest-request.js";

/**
 * The pages after the first.
 *
 * A failure is kept apart from the rows and the cursor, so the list stays as it
 * was. `failed` also stops the list from asking again on its own: whatever
 * watches the bottom of the list has to stay quiet until `run` is called by the
 * reader's Retry.
 */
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
