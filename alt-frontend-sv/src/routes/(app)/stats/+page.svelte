<script lang="ts">
import { onMount, tick } from "svelte";
import {
	getDetailedFeedStatsClient,
	getUnreadCountClient,
} from "#lib/api/client/feeds.js";
import TrendChart from "#lib/components/desktop/stats/TrendChart.svelte";
import { listRSSFeedLinks } from "#lib/connect/rss.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import { useFeedStats } from "#lib/hooks/useFeedStats.svelte.js";
import { useTrendStats } from "#lib/hooks/useTrendStats.svelte.js";
import type { TimeWindow, TrendDataPoint } from "#lib/schema/stats.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import Button from "#lib/ui/Button.svelte";
import Figure from "#lib/ui/Figure.svelte";
import {
	formatCount,
	formatDate,
	formatTime,
	pluralize,
} from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Section from "#lib/ui/Section.svelte";
import Segmented from "#lib/ui/Segmented.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Status from "#lib/ui/Status.svelte";

const WINDOWS = [
	{ value: "4h" as TimeWindow, label: "4 h", spans: 4 },
	{ value: "24h" as TimeWindow, label: "24 h", spans: 24 },
	{ value: "3d" as TimeWindow, label: "3 d", spans: 3 },
	{ value: "7d" as TimeWindow, label: "7 d", spans: 7 },
];
type Key = "articles" | "summarized" | "feed_activity";

const stats = useFeedStats();
const trends = useTrendStats();

let figures = $state<{
	feeds: number;
	articles: number;
	unsummarized: number;
}>();
let figuresFailed = $state(false);
let unread = $state<number>();
let unreadFailed = $state(false);
let failingSources = $state(0);
let sourcesFailed = $state(false);
// A failure stays on screen until the next answer, so that its Retry keeps the focus.
let figuresBusy = $state(false);
let unreadBusy = $state(false);
let sourcesBusy = $state(false);
let trendsBusy = $state(false);
let reconnecting = $state(false);

let figuresArea = $state<HTMLElement>();
let trendsHeading = $state<HTMLElement | null>(null);
let connectionArea = $state<HTMLElement>();

/** A button that succeeded is gone; its focus goes to what it brought. */
async function keepFocus(target: HTMLElement | null | undefined) {
	await tick();
	if (document.activeElement === document.body) {
		target?.focus({ preventScroll: true });
	}
}

async function loadFigures(retried = false) {
	figuresBusy = true;
	try {
		const answer = await getDetailedFeedStatsClient();
		// A counter the stream has already delivered is newer than this answer.
		figures ??= {
			feeds: answer.feed_amount.amount,
			articles: answer.total_articles.amount,
			unsummarized: answer.unsummarized_articles.amount,
		};
		figuresFailed = false;
		if (retried) void keepFocus(figuresArea);
	} catch (error) {
		console.error("Could not load figures", error);
		figuresFailed = true;
	} finally {
		figuresBusy = false;
	}
}

async function loadUnread(retried = false) {
	unreadBusy = true;
	try {
		unread = (await getUnreadCountClient()).count;
		unreadFailed = false;
		if (retried) void keepFocus(figuresArea);
	} catch (error) {
		console.error("Could not load the unread count", error);
		unreadFailed = true;
	} finally {
		unreadBusy = false;
	}
}

async function loadSources(retried = false) {
	sourcesBusy = true;
	try {
		const { links } = await listRSSFeedLinks(createClientTransport());
		failingSources = links.filter((link) =>
			["warning", "error", "inactive"].includes(link.healthStatus),
		).length;
		sourcesFailed = false;
		if (retried) void keepFocus(figuresArea);
	} catch (error) {
		console.error("Could not check the feed sources", error);
		sourcesFailed = true;
	} finally {
		sourcesBusy = false;
	}
}

async function retryTrends() {
	trendsBusy = true;
	await trends.fetchData(trends.currentWindow);
	trendsBusy = false;
	void keepFocus(trendsHeading);
}

function reconnect() {
	stats.reconnect();
	reconnecting = true;
}

onMount(() => {
	void loadFigures();
	void loadUnread();
	void loadSources();
	void trends.fetchData("24h");
});

$effect(() => {
	if (!stats.hasReceivedStats) return;
	figures = {
		feeds: stats.feedAmount,
		articles: stats.totalArticlesAmount,
		unsummarized: stats.unsummarizedArticlesAmount,
	};
});

// The hook says connected before the new connection has delivered anything.
const live = $derived(stats.isConnected && stats.hasReceivedStats);
let seen = $state(false);
$effect(() => {
	if (stats.hasReceivedStats) seen = true;
});
const lost = $derived(!live && (seen || stats.retryCount > 0));
$effect(() => {
	if (!reconnecting) return;
	if (live) {
		reconnecting = false;
		void keepFocus(connectionArea);
	} else if (stats.retryCount > 0) {
		reconnecting = false;
	}
});
const broken = $derived(Boolean(trends.error) || trendsBusy);

const retryFigures = () => {
	reconnect();
	void loadFigures(true);
};

const granularity = $derived(
	trends.data?.granularity ??
		(trends.currentWindow === "4h" || trends.currentWindow === "24h"
			? "hourly"
			: "daily"),
);
const per = $derived(granularity === "hourly" ? "hour" : "day");

// The server leaves out a bucket in which nothing happened.
const buckets = $derived.by(() => {
	const data = trends.data?.data_points ?? [];
	if (data.length === 0) return [];
	const step = granularity === "hourly" ? 3_600_000 : 86_400_000;
	const found = new Map(data.map((p) => [Date.parse(p.timestamp), p]));
	const first = Math.min(...found.keys());
	const last = Math.max(...found.keys());
	return Array.from(
		{ length: Math.round((last - first) / step) + 1 },
		(_, i): TrendDataPoint =>
			found.get(first + i * step) ?? {
				timestamp: new Date(first + i * step).toISOString(),
				articles: 0,
				summarized: 0,
				feed_activity: 0,
			},
	);
});

const series = $derived((key: Key) =>
	buckets.map((p) => ({ timestamp: p.timestamp, value: p[key] })),
);

const newest = $derived(buckets.at(-1));

const when = $derived.by(() => {
	if (!newest) return "";
	const at = new Date(newest.timestamp);
	if (granularity === "hourly") {
		const current = Date.now() - at.getTime() < 3_600_000;
		return `${current ? "since" : "in the hour from"} ${formatTime(at)}`;
	}
	const today = new Date().toISOString().slice(0, 10);
	return newest.timestamp.slice(0, 10) === today
		? "today"
		: `on ${formatDate(new Date(at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate()))}`;
});

// The sum covers the window exactly, so the empty buckets are counted in.
const note = $derived((key: Key) => {
	if (key === "summarized" && newest && newest.summarized > newest.articles) {
		return `${when}, more than arrived`;
	}
	const spans =
		WINDOWS.find((w) => w.value === trends.currentWindow)?.spans ?? 1;
	const sum = buckets.reduce((total, p) => total + p[key], 0);
	const article = per === "hour" ? "an" : "a";
	return `${when}, ${formatCount(Math.round(sum / spans))} ${article} ${per} on average`;
});

const charts = $derived(
	[
		{ key: "articles" as Key, title: `Articles per ${per}` },
		{ key: "summarized" as Key, title: `Summarized per ${per}` },
		{ key: "feed_activity" as Key, title: `New feed entries per ${per}` },
	].slice(0, isDesktop() && !broken ? 3 : 1),
);
</script>

<svelte:head>
	<title>Statistics - Alt</title>
</svelte:head>

{#snippet connection()}
	<span class="connection" tabindex="-1" bind:this={connectionArea}>
		<Status
			tone={live ? "ok" : lost ? "warn" : "none"}
			label={live ? "Live" : lost ? "Offline" : "Connecting"}
		/>
		{#if reconnecting || (lost && stats.retryCount > 0)}
			<Button variant="quiet" busy={reconnecting} onclick={reconnect}>Retry</Button>
		{/if}
	</span>
{/snippet}

{#snippet windows()}
	<div class="windows">
		<Segmented
			label="Time window"
			options={WINDOWS}
			value={trends.currentWindow}
			onchange={(window) => trends.setWindow(window)}
		/>
	</div>
{/snippet}

<div class="a-page">
	<ScreenHeader plain title="Statistics" action={connection} />

	<div tabindex="-1" bind:this={figuresArea}>
	{#if figures}
		<div class="figures">
			<div data-testid="stat-total-articles">
				<Figure label="Articles" value={formatCount(figures.articles)} />
			</div>
			<div data-testid="stat-total-feeds">
				<Figure label="Feed entries" value={formatCount(figures.feeds)} />
			</div>
			<div data-testid="stat-unsummarized">
				<Figure label="Unsummarized" value={formatCount(figures.unsummarized)} />
			</div>
			{#if unread !== undefined}
				<div data-testid="stat-unread-count">
					<Figure label="Unread today" value={formatCount(unread)} />
				</div>
			{/if}
		</div>
	{:else if figuresFailed}
		<StateBlock
			state="error"
			title="Could not load figures."
			busy={figuresBusy}
			onretry={retryFigures}
		/>
	{:else}
		<StateBlock state="loading" label="Loading figures" />
	{/if}
	{#if failingSources > 0}
		<p class="sources">
			<Status
				tone="warn"
				label="{pluralize(failingSources, "source")} {failingSources === 1 ? "needs" : "need"} a look"
			/>
		</p>
	{/if}
	</div>

	{#if unreadFailed}
		<Notice tone="warn">
			Could not load the unread count.
			{#snippet action()}
				<Button variant="quiet" busy={unreadBusy} onclick={() => loadUnread(true)}>Retry</Button>
			{/snippet}
		</Notice>
	{/if}
	{#if sourcesFailed}
		<Notice tone="warn">
			Could not check the feed sources.
			{#snippet action()}
				<Button variant="quiet" busy={sourcesBusy} onclick={() => loadSources(true)}>Retry</Button>
			{/snippet}
		</Notice>
	{/if}

	{#if isDesktop()}{@render windows()}{/if}

	{#each charts as chart, i (chart.key)}
		<Section title={chart.title} bind:heading={() => (i === 0 ? trendsHeading : null), (el) => {
			if (i === 0) trendsHeading = el;
		}}>
			{#if i === 0 && !isDesktop()}{@render windows()}{/if}
			{#if broken}
				<StateBlock
					state="error"
					title="Could not load trends."
					busy={trendsBusy}
					onretry={retryTrends}
				/>
			{:else if trends.loading || !trends.data}
				<StateBlock state="loading" label="Loading trends" />
			{:else if !newest}
				<StateBlock state="empty" title="Nothing arrived in this window." />
			{:else}
				<TrendChart
					label={chart.title}
					points={series(chart.key)}
					{granularity}
					bars={!isDesktop()}
					latest={{ value: newest[chart.key], note: note(chart.key) }}
				/>
			{/if}
		</Section>
	{/each}
</div>

<style>
	.connection {
		display: flex;
		align-items: baseline;
		gap: var(--space-3);
	}
	.figures {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--space-5) var(--space-5);
		margin-top: var(--space-5);
	}
	.sources {
		margin-top: var(--space-3);
	}
	.windows {
		margin-top: var(--space-3);
	}
	@media (width >= 64rem) {
		.figures {
			grid-template-columns: repeat(4, minmax(0, 1fr));
		}
		.windows {
			max-width: 320px;
			margin-top: var(--space-7);
		}
	}
</style>
