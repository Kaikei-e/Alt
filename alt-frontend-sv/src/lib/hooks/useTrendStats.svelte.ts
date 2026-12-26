import { getTrendStats } from "#lib/api/client/stats.js";
import type { TimeWindow, TrendDataResponse } from "#lib/schema/stats.js";

/**
 * Hook for fetching and managing trend statistics data.
 * Provides reactive state that updates when the time window changes.
 */
export function useTrendStats() {
	let data = $state<TrendDataResponse | null>(null);
	let loading = $state(false);
	let error = $state<string | null>(null);
	let currentWindow = $state<TimeWindow>("24h");

	async function fetchData(window: TimeWindow) {
		currentWindow = window;
		loading = true;
		error = null;

		try {
			const response = await getTrendStats(window);
			if (window !== currentWindow) return;
			data = response;
		} catch (err) {
			if (window !== currentWindow) return;
			error = err instanceof Error ? err.message : "Failed to fetch trend data";
			console.error("useTrendStats error:", err);
		} finally {
			if (window === currentWindow) {
				loading = false;
			}
		}
	}

	function setWindow(window: TimeWindow) {
		if (window !== currentWindow) {
			void fetchData(window);
		}
	}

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
		fetchData,
		setWindow,
	};
}
