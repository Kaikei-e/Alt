<script lang="ts">
import { onMount, type Snippet } from "svelte";
import ResponsiveLayout from "#lib/components/layout/ResponsiveLayout.svelte";
import SessionEndedNotice from "#lib/components/layout/SessionEndedNotice.svelte";
import { SystemLoader } from "#lib/components/ui/system-loader/index.js";
import ArticleReaderOverlay from "#lib/reader/ArticleReaderOverlay.svelte";
import { registerReadingLifecycle } from "#lib/reading/instrumentation.js";
import { getLoadingStore } from "#lib/stores/loading.svelte.js";
import { navigating } from "$app/state";

let { children }: { children: Snippet } = $props();

const loadingStore = getLoadingStore();

onMount(() => registerReadingLifecycle());

// Buttons and pictures import these only when they need them, and after a deploy the files are gone.
onMount(() => {
	void import("#lib/connect/articles.js");
	void import("#lib/connect/rss.js");
	void import("#lib/connect/feeds/ogImages.js");
});

// Safety net: if navigation stays stuck for too long, hide the loader
const NAVIGATION_TIMEOUT_MS = 10_000;
let navigationTimedOut = $state(false);
let timeoutId: ReturnType<typeof setTimeout> | undefined;

$effect(() => {
	const isNavigating = navigating.type !== null && !navigating.shallow;
	if (isNavigating) {
		navigationTimedOut = false;
		timeoutId = setTimeout(() => {
			navigationTimedOut = true;
		}, NAVIGATION_TIMEOUT_MS);
	} else {
		navigationTimedOut = false;
		if (timeoutId) {
			clearTimeout(timeoutId);
			timeoutId = undefined;
		}
	}
	return () => {
		if (timeoutId) {
			clearTimeout(timeoutId);
			timeoutId = undefined;
		}
	};
});

// Show loader during navigation OR when page is fetching data
let showLoader = $derived(
	(navigating.type !== null && !navigating.shallow && !navigationTimedOut) ||
		loadingStore.isDesktopLoading,
);
</script>

{#if showLoader}
	<SystemLoader />
{/if}

<ResponsiveLayout>
	{@render children()}
</ResponsiveLayout>

<ArticleReaderOverlay />

<SessionEndedNotice />
