import { onDestroy } from "svelte";
import { getJobProgress } from "#lib/api/client/dashboard.js";
import type { JobProgressEvent, TimeWindow } from "#lib/schema/dashboard.js";
import { TIME_WINDOWS } from "#lib/schema/dashboard.js";

interface UseJobProgressOptions {
	/** User ID for filtering user-specific jobs */
	userId?: string;
	/** Initial time window (default: 24h) */
	initialWindow?: TimeWindow;
	/** Auto-polling interval in ms (default: 5000ms, 0 to disable) */
	pollInterval?: number;
}

/**
 * Hook for fetching and managing job progress data.
 * Supports automatic polling for real-time updates.
 */
export function useJobProgress(options: UseJobProgressOptions = {}) {
	const { userId, initialWindow = "24h", pollInterval = 5000 } = options;

	let data = $state<JobProgressEvent | null>(null);
	let loading = $state(false);
	let error = $state<string | null>(null);
	let currentWindow = $state<TimeWindow>(initialWindow);
	let isPolling = $state(false);
	let pollTimeoutId: ReturnType<typeof setTimeout> | null = null;
	let newestRequest = 0;

	async function load() {
		const request = ++newestRequest;
		try {
			const response = await getJobProgress(fetch, {
				userId,
				windowSeconds: TIME_WINDOWS[currentWindow],
				limit: 50,
			});
			if (request !== newestRequest) return;
			data = response;
			error = null;
		} catch (err) {
			if (request !== newestRequest) return;
			error =
				err instanceof Error ? err.message : "Failed to fetch job progress";
			console.error("useJobProgress error:", err);
		} finally {
			if (request === newestRequest) loading = false;
		}
	}

	function fetchData(window: TimeWindow = currentWindow) {
		currentWindow = window;
		loading = true;
		error = null;
		return load();
	}

	function setWindow(window: TimeWindow) {
		if (window !== currentWindow) {
			void fetchData(window);
		}
	}

	function startPolling() {
		if (pollInterval <= 0 || isPolling) return;

		isPolling = true;

		const poll = async () => {
			if (!isPolling) return;

			await load();

			if (isPolling) {
				pollTimeoutId = setTimeout(poll, pollInterval);
			}
		};

		pollTimeoutId = setTimeout(poll, pollInterval);
	}

	function stopPolling() {
		isPolling = false;
		if (pollTimeoutId) {
			clearTimeout(pollTimeoutId);
			pollTimeoutId = null;
		}
	}

	function refresh() {
		return fetchData();
	}

	// Cleanup on destroy
	onDestroy(() => {
		stopPolling();
	});

	return {
		get data() {
			return data;
		},
		get loading() {
			return loading;
		},
		get error() {
			return error;
		},
		get currentWindow() {
			return currentWindow;
		},
		get isPolling() {
			return isPolling;
		},
		fetchData,
		setWindow,
		startPolling,
		stopPolling,
		refresh,
	};
}
