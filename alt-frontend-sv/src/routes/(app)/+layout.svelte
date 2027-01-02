<script lang="ts">
import { onMount, type Snippet } from "svelte";
import ResponsiveLayout from "#lib/components/layout/ResponsiveLayout.svelte";
import SessionEndedNotice from "#lib/components/layout/SessionEndedNotice.svelte";
import StackNotSetUp from "#lib/components/layout/StackNotSetUp.svelte";
import { SystemLoader } from "#lib/components/ui/system-loader/index.js";
import { absentFeatureAt } from "#lib/config/optional-stacks.js";
import ArticleReaderOverlay from "#lib/reader/ArticleReaderOverlay.svelte";
import { registerReadingLifecycle } from "#lib/reading/instrumentation.js";
import { getLoadingStore } from "#lib/stores/loading.svelte.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import { navigating, page } from "$app/state";

let { children }: { children: Snippet } = $props();

const loadingStore = getLoadingStore();

onMount(() => registerReadingLifecycle());

// Buttons and pictures import these only when they need them, and after a deploy the files are gone.
onMount(() => {
	void Promise.allSettled([
		import("#lib/connect/articles.js"),
		import("#lib/connect/rss.js"),
		import("#lib/connect/feeds/ogImages.js"),
	]);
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

const absentFeature = $derived(
	absentFeatureAt(page.url.pathname, page.data?.absentStacks),
);
</script>

<svelte:head>
	{#if absentFeature}<title>{absentFeature.name} - Alt</title>{/if}
</svelte:head>

{#if showLoader}
	<SystemLoader />
{/if}

<ResponsiveLayout>
	{#if absentFeature}
		<div class="a-page">
			<ScreenHeader title={absentFeature.name} />
			<StackNotSetUp stack={absentFeature.stack} name={absentFeature.name} />
		</div>
	{:else}
		{@render children()}
	{/if}
</ResponsiveLayout>

<ArticleReaderOverlay />

<SessionEndedNotice />
