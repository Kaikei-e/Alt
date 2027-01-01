/**
 * Headless composable for Global Federated Search.
 * Follows the useKnowledgeHome.svelte.ts Runes pattern.
 */

import {
	type GlobalSearchOptions,
	type GlobalSearchResult,
	searchEverything,
} from "#lib/connect/global_search.js";
import { createClientTransport } from "#lib/connect/index.js";
import { createLatestRequest } from "#lib/lists/latest-request.js";

export function useGlobalSearch() {
	const latest = createLatestRequest();
	let query = $state("");
	let loading = $state(false);
	let error = $state<Error | null>(null);
	let result = $state<GlobalSearchResult | null>(null);
	let answered = "";

	const hasResults = $derived(
		result !== null &&
			((result.articleSection?.hits?.length ?? 0) > 0 ||
				(result.recapSection?.hits?.length ?? 0) > 0 ||
				(result.tagSection?.hits?.length ?? 0) > 0),
	);

	const degradedSections = $derived(result?.degradedSections ?? []);

	const search = async (q: string, options?: GlobalSearchOptions) => {
		const trimmed = q.trim();
		if (!trimmed) return;

		const isCurrent = latest.next();
		try {
			query = trimmed;
			loading = true;
			error = null;
			const transport = createClientTransport();
			const searchResult = await searchEverything(transport, trimmed, options);
			if (!isCurrent()) return;
			result = searchResult;
			answered = trimmed;
		} catch (err) {
			if (!isCurrent()) return;
			error = err instanceof Error ? err : new Error("Unknown error");
			if (answered !== trimmed) result = null;
		} finally {
			if (isCurrent()) loading = false;
		}
	};

	const clear = () => {
		latest.next();
		query = "";
		result = null;
		answered = "";
		error = null;
		loading = false;
	};

	return {
		get query() {
			return query;
		},
		get loading() {
			return loading;
		},
		get error() {
			return error;
		},
		get result() {
			return result;
		},
		get hasResults() {
			return hasResults;
		},
		get degradedSections() {
			return degradedSections;
		},
		search,
		clear,
	};
}
