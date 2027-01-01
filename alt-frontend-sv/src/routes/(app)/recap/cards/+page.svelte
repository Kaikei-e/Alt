<script lang="ts">
import { Code, ConnectError } from "@connectrpc/connect";
import { onMount, tick } from "svelte";
import {
	RecapTopicCard,
	SurfaceStatusBanner,
} from "#lib/components/recap/index.js";
import {
	createClientTransport,
	getTopicCards,
	type TopicCardsResponse,
} from "#lib/connect/index.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatDate, formatTime, pluralize } from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { evaluateSurfaceStatus } from "#lib/utils/surface-status.js";
import { browser } from "$app/env";
import {
	determineCardsPageState,
	formatJobWindow,
	getCardsEmptyMessage,
} from "./cards-state";

let recapCardsData = $state<TopicCardsResponse | null>(null);
let isLoading = $state(true);
let error = $state<Error | null>(null);
let isRetrying = $state(false);
let root: HTMLElement;
const pageState = $derived(
	determineCardsPageState({ isLoading, error, data: recapCardsData }),
);

const sortedCards = $derived(
	recapCardsData?.cards
		? [...recapCardsData.cards].sort((a, b) => a.rank - b.rank)
		: [],
);

const covered = $derived(
	recapCardsData?.job && sortedCards.length > 0
		? [
				formatJobWindow(recapCardsData.job.from, recapCardsData.job.to),
				pluralize(sortedCards.length, "topic"),
			]
				.filter(Boolean)
				.join(" · ")
		: undefined,
);
const updated = $derived.by(() => {
	const at =
		recapCardsData?.surfaceStatus?.generatedAt || recapCardsData?.job?.kickedAt;
	if (!at) return "";
	const day = formatDate(at);
	return day === formatDate(new Date())
		? formatTime(at)
		: `${day}, ${formatTime(at)}`;
});

const surfaceEvaluation = $derived(
	evaluateSurfaceStatus(recapCardsData?.surfaceStatus),
);
const hasStatusBanner = $derived(
	Boolean(surfaceEvaluation.statusNotice) ||
		surfaceEvaluation.degradationNotices.length > 0,
);

// A retry leaves the failure up, so that its button keeps the focus.
async function fetchCards() {
	if (!isRetrying) {
		isLoading = true;
		error = null;
	}
	try {
		recapCardsData = await getTopicCards(createClientTransport());
		error = null;
	} catch (err) {
		recapCardsData = null;
		error =
			err instanceof ConnectError && err.code === Code.NotFound
				? null
				: err instanceof Error
					? err
					: new Error("Failed to load topic cards");
	} finally {
		isLoading = false;
	}
}

async function handleRetry() {
	isRetrying = true;
	await fetchCards();
	isRetrying = false;
	await tick();
	if (error) return;
	const target =
		root.querySelector<HTMLElement>("article h2") ??
		root.querySelector<HTMLElement>("h1");
	if (target) target.tabIndex = -1;
	target?.focus();
}

onMount(() => {
	if (browser) {
		void fetchCards();
	}
});
</script>

<svelte:head>
	<title>Topic Cards - Alt</title>
</svelte:head>

<div bind:this={root} class="a-page">
	<BackHeader label="3-Day Recap" href="/recap">
		{#snippet aside()}
			{#if updated}
				<span class="t-meta slate" data-testid="recap-cards-freshness">Updated {updated}</span>
			{/if}
		{/snippet}
	</BackHeader>

	<div data-testid={covered ? "recap-cards-window" : undefined}>
		<ScreenHeader title="Topic Cards" summary={covered} />
	</div>

	{#snippet statusBanner()}
		<SurfaceStatusBanner
			surfaceStatus={recapCardsData?.surfaceStatus}
			degradedTestId="recap-cards-degraded"
		/>
	{/snippet}

	{#if pageState === "loading"}
		<StateBlock state="loading" label="Loading topic cards" testId="recap-cards-skeleton" />
	{:else if pageState === "error"}
		<StateBlock state="error" title="Could not load the topic cards." testId="recap-cards-error">
			{#snippet actions()}
				<Button variant="secondary" busy={isRetrying} busyLabel="Retrying" onclick={handleRetry}>
					Retry
				</Button>
			{/snippet}
		</StateBlock>
	{:else if pageState === "empty"}
		{#if hasStatusBanner}
			{@render statusBanner()}
		{:else}
			<StateBlock
				state="empty"
				title="No topic cards yet."
				text={getCardsEmptyMessage(Boolean(recapCardsData?.job))}
				testId="recap-cards-empty"
			/>
		{/if}
	{:else}
		{@render statusBanner()}
		<div class="cards" data-testid="recap-cards-list">
			{#each sortedCards as card (card.id)}
				<RecapTopicCard {card} />
			{/each}
		</div>
	{/if}
</div>

<style>
	.cards {
		max-width: var(--measure);
	}
</style>
