<script lang="ts">
import { Code, ConnectError } from "@connectrpc/connect";
import { onMount } from "svelte";
import { getFeedsWithCursorClient } from "#lib/api/client/feeds.js";
import RecapSummaryWidget from "#lib/components/desktop/dashboard/RecapSummaryWidget.svelte";
import StatsBarWidget from "#lib/components/desktop/dashboard/StatsBarWidget.svelte";
import UnreadFeedsWidget from "#lib/components/desktop/dashboard/UnreadFeedsWidget.svelte";
import { createClientTransport, getThreeDayRecap } from "#lib/connect/index.js";
import { useFeedStats } from "#lib/hooks/useFeedStats.svelte.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import type { RecapSummary } from "#lib/schema/recap.js";
import { formatScreenDate } from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";

const stats = useFeedStats();

// Feed state
let feeds = $state<RenderFeed[]>([]);
let feedsLoading = $state(true);
let feedsError = $state<Error | null>(null);

// Recap state
let recapData = $state<RecapSummary | null>(null);
let recapLoading = $state(true);
let recapError = $state<Error | null>(null);

function loadFeeds() {
	feedsLoading = true;
	feedsError = null;
	getFeedsWithCursorClient(undefined, 5)
		.then((result) => {
			feeds = result.data ?? [];
		})
		.catch((err) => {
			feedsError = err as Error;
		})
		.finally(() => {
			feedsLoading = false;
		});
}

function loadRecap() {
	recapLoading = true;
	recapError = null;
	getThreeDayRecap(createClientTransport())
		.then((data) => {
			recapData = data;
		})
		.catch((err) => {
			if (err instanceof ConnectError && err.code === Code.NotFound) {
				recapData = null;
				return;
			}
			recapError = err as Error;
		})
		.finally(() => {
			recapLoading = false;
		});
}

onMount(() => {
	loadFeeds();
	loadRecap();
});
</script>

<svelte:head>
	<title>Daily Pulse - Alt</title>
</svelte:head>

<div class="a-page">
	<ScreenHeader title="Daily Pulse" summary={formatScreenDate()} />

	<div class="pulse">
		<div class="first">
			<RecapSummaryWidget
				{recapData}
				isLoading={recapLoading}
				error={recapError}
				onRetry={loadRecap}
			/>
		</div>
		<div class="then">
			<UnreadFeedsWidget
				{feeds}
				isLoading={feedsLoading}
				error={feedsError}
				onRetry={loadFeeds}
			/>
			<StatsBarWidget
				feedAmount={stats.feedAmount}
				totalArticlesAmount={stats.totalArticlesAmount}
				unsummarizedArticlesAmount={stats.unsummarizedArticlesAmount}
				isConnected={stats.isConnected}
				hasReceivedStats={stats.hasReceivedStats}
				retryCount={stats.retryCount}
				onReconnect={stats.reconnect}
			/>
		</div>
	</div>
</div>

<style>
	@media (width >= 64rem) {
		.pulse {
			display: grid;
			grid-template-columns: minmax(0, 1.55fr) minmax(0, 1fr);
			column-gap: var(--space-10);
			align-items: start;
		}

		.then {
			align-self: stretch;
			padding-left: var(--space-7);
			border-left: var(--rule-row) solid var(--surface-border);
		}

		.then > :global(:first-child) {
			margin-top: var(--space-5);
			padding-top: 0;
			border-top: 0;
		}
	}
</style>
