<script lang="ts">
import { ConnectError } from "@connectrpc/connect";
import { onMount, tick, untrack } from "svelte";
import * as v from "valibot";
import {
	deleteFeedLinkClient,
	getFeedInflowStatsClient,
	listFeedLinksClient,
	listSubscriptionsClient,
	registerRssFeedClient,
	setSubscriptionDailyCapClient,
	subscribeClient,
} from "#lib/api/client/index.js";
import FeedInflowSection from "#lib/components/feeds/FeedInflowSection.svelte";
import OpmlSection from "#lib/components/feeds/OpmlSection.svelte";
import type {
	ConnectFeedSource,
	FeedInflowStatItem,
} from "#lib/connect/feeds.js";
import { closeOnBack } from "#lib/panels/close-on-back.svelte.js";
import type { FeedLink } from "#lib/schema/feedLink.js";
import { feedUrlSchema } from "#lib/schema/validation/feedUrlSchema.js";
import { useToastStore } from "#lib/stores/toast.svelte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatCount } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import TextField from "#lib/ui/TextField.svelte";
import Toast from "#lib/ui/Toast.svelte";

interface PageData {
	feedLinks: FeedLink[];
	error?: string;
}

const { data }: { data: PageData } = $props();

let feedLinks = $state<FeedLink[]>(untrack(() => data.feedLinks ?? []));
let isLoadingLinks = $state(false);
let loadingError = $state<string | null>(untrack(() => data.error ?? null));
let feedUrl = $state("");
let validationError = $state<string | null>(null);
let isSubmitting = $state(false);
let failures = $state<Record<string, string>>({});
let revision = $state(0);
let confirmingId = $state<string | null>(null);
let inflowOpen = $state(false);
let urlEl = $state<HTMLInputElement | HTMLTextAreaElement | null>(null);
const toasts = useToastStore();

// Subscription state; null while unknown, so a feed is never shown as "off" by default
let subscriptions = $state<ConnectFeedSource[] | null>(null);
let subscriptionsFailed = $state(false);
let subscriptionsRequest = 0;
let isLoadingSubscriptions = false;
let togglingIds = $state<Set<string>>(new Set());

// Feed inflow stats state
let inflowStats = $state<FeedInflowStatItem[]>([]);
let isLoadingInflow = $state(true);
let inflowError = $state<string | null>(null);

// Back closes what was opened over the list.
closeOnBack(
	() => inflowOpen && !isDesktop(),
	() => {
		inflowOpen = false;
	},
);
closeOnBack(
	() => confirmingId !== null,
	() => {
		confirmingId = null;
	},
);

onMount(() => {
	// The order is decided once what it is decided by has arrived.
	void Promise.all([loadSubscriptions(), loadInflowStats()]).then(() => {
		revision++;
	});
});

async function refresh() {
	failures = {};
	await loadFeedLinks();
	revision++;
}

// The button that was pressed gives way to its opposite, so the focus has to follow.
async function focusRow(id: string) {
	await tick();
	if (document.activeElement !== document.body) return;
	document
		.querySelector<HTMLElement>(
			`[data-feed-link-id="${id}"] [data-feed-action]`,
		)
		?.focus();
}

const needLook = $derived(
	feedLinks.filter(
		(l) =>
			["warning", "error", "inactive"].includes(l.healthStatus) &&
			// A feed the reader has left is nothing to act on.
			(!subscriptions ||
				subscriptions.some((s) => s.id === l.id && s.isSubscribed)),
	).length,
);
// Nothing is counted of a list that never arrived.
const counts = $derived(
	loadingError && feedLinks.length === 0
		? ""
		: [
				`${formatCount(feedLinks.length)} ${feedLinks.length === 1 ? "feed" : "feeds"}`,
				needLook > 0 && `${formatCount(needLook)} need a look`,
			]
				.filter(Boolean)
				.join(" · "),
);

function validateUrl(url: string): string | null {
	const trimmed = url.trim();
	if (!trimmed) return "Enter the address of the feed.";

	const result = v.safeParse(feedUrlSchema, { feed_url: trimmed });
	if (!result.success) {
		return result.issues[0]?.message ?? "Invalid RSS URL.";
	}

	return null;
}

function resetForm() {
	feedUrl = "";
	validationError = null;
}

async function loadFeedLinks() {
	isLoadingLinks = true;
	loadingError = null;
	try {
		const links = await listFeedLinksClient();
		feedLinks = links;
	} catch {
		loadingError = "Could not load your feeds.";
	} finally {
		isLoadingLinks = false;
	}
}

async function loadSubscriptions() {
	const request = ++subscriptionsRequest;
	isLoadingSubscriptions = true;
	subscriptionsFailed = false;
	try {
		const loaded = await listSubscriptionsClient();
		if (request === subscriptionsRequest) subscriptions = loaded;
	} catch {
		if (request !== subscriptionsRequest) return;
		subscriptions = null;
		subscriptionsFailed = true;
	} finally {
		if (request === subscriptionsRequest) isLoadingSubscriptions = false;
	}
}

async function loadInflowStats() {
	isLoadingInflow = true;
	inflowError = null;
	try {
		const result = await getFeedInflowStatsClient();
		inflowStats = result.stats;
	} catch {
		inflowError = "Could not load reading figures.";
	} finally {
		isLoadingInflow = false;
	}
}

async function handleSaveDailyCap(
	feedLinkId: string,
	dailyCap?: number,
): Promise<number | undefined> {
	const result = await setSubscriptionDailyCapClient(feedLinkId, dailyCap);
	return result.dailyCap;
}

function handleCapCommitted(feedLinkId: string, dailyCap?: number) {
	inflowStats = inflowStats.map((stat) =>
		stat.feedLinkId === feedLinkId ? { ...stat, dailyCap } : stat,
	);
}

function setSubscriptionStatus(linkId: string, isSubscribed: boolean) {
	if (!subscriptions) return;
	const existing = subscriptions.find((s) => s.id === linkId);
	if (existing) {
		subscriptions = subscriptions.map((s) =>
			s.id === linkId ? { ...s, isSubscribed } : s,
		);
		return;
	}

	const link = feedLinks.find((item) => item.id === linkId);
	if (!link) return;

	subscriptions = [
		...subscriptions,
		{
			id: link.id,
			url: link.url,
			title: link.url,
			isSubscribed,
			createdAt: "",
		},
	];
}

async function handleSubscribe(linkId: string) {
	if (togglingIds.has(linkId)) return;

	togglingIds = new Set([...togglingIds, linkId]);
	delete failures[linkId];
	try {
		await subscribeClient(linkId);
		setSubscriptionStatus(linkId, true);
		// The list on its way may have been read before this change
		if (isLoadingSubscriptions) void loadSubscriptions();
		void loadInflowStats();
	} catch (err) {
		failures[linkId] = `Could not subscribe. ${reasonOf(err)}`;
		await loadSubscriptions();
	} finally {
		const next = new Set(togglingIds);
		next.delete(linkId);
		togglingIds = next;
		await focusRow(linkId);
	}
}

// ConnectError.message starts with the protocol's code; rawMessage is the sentence alone.
function reasonOf(err: unknown): string {
	return err instanceof Error ? ConnectError.from(err).rawMessage : "";
}

async function handleSubmit(event: Event) {
	event.preventDefault();
	const error = validateUrl(feedUrl);
	if (error) {
		validationError = error;
		return;
	}

	isSubmitting = true;

	try {
		await registerRssFeedClient(feedUrl.trim());
		toasts.push("Feed added.", "success");
		resetForm();
		await Promise.all([
			loadFeedLinks(),
			loadSubscriptions(),
			loadInflowStats(),
		]);
	} catch (err) {
		validationError = `Could not add the feed. ${reasonOf(err)}`;
		urlEl?.focus();
	} finally {
		isSubmitting = false;
	}
}

async function handleDeleteConfirmed() {
	const id = confirmingId;
	if (!id || togglingIds.has(id)) return;

	togglingIds = new Set([...togglingIds, id]);
	delete failures[id];
	try {
		await deleteFeedLinkClient(id);
		toasts.push(
			"Unsubscribed. You can subscribe again from this list.",
			"success",
		);
		await Promise.all([
			loadFeedLinks(),
			loadSubscriptions(),
			loadInflowStats(),
		]);
	} catch (err) {
		failures[id] = `Could not unsubscribe. ${reasonOf(err)}`;
	} finally {
		const next = new Set(togglingIds);
		next.delete(id);
		togglingIds = next;
		// Another row may have asked in the meantime; that question stays.
		if (confirmingId === id) confirmingId = null;
		await focusRow(id);
	}
}
</script>

<svelte:head>
	<title>Feeds - Alt</title>
</svelte:head>

<div class="a-page">
	{#if inflowOpen && !isDesktop()}
		<BackHeader label="Feeds" onback={() => (inflowOpen = false)}>
			{#snippet aside()}<span class="t-meta slate">Last 30 days</span>{/snippet}
		</BackHeader>
		<ScreenHeader title="Inflow and daily cap" />
	{:else}
		{#if !isDesktop()}
			<BackHeader label="Menu" href="/menu">
				{#snippet aside()}<span class="t-meta slate">{counts}</span>{/snippet}
			</BackHeader>
		{/if}
		<ScreenHeader title="Feeds" summary={isDesktop() ? counts : undefined} />
	{/if}

	{#if !inflowOpen || isDesktop()}
		<div class="top">
			<form class={["add", validationError && "is-wrong"]} novalidate onsubmit={handleSubmit}>
				<TextField
					label="Add a feed"
					hint="RSS or Atom. Paste the address of the feed itself."
					type="url"
					placeholder="https://example.com/feed.xml"
					bind:value={feedUrl}
					bind:element={urlEl}
					error={validationError ?? undefined}
					oninput={() => {
						validationError = null;
					}}
				/>
				<Button type="submit" busy={isSubmitting} busyLabel="Adding…">Add feed</Button>
			</form>
			<!-- Above the list, which may be hundreds of rows long. -->
			<div class="side">
				<OpmlSection
					feedCount={feedLinks.length}
					onImportComplete={() => loadFeedLinks()}
				/>
				<Button
					variant="quiet"
					aria-label="Refresh feed list"
					busy={isLoadingLinks}
					onclick={() => void refresh()}
				>
					Refresh
				</Button>
			</div>
		</div>
	{/if}

	{#if subscriptionsFailed}
		<Notice tone="bad">
			Could not load subscriptions.
			{#snippet action()}
				<Button variant="quiet" onclick={() => void loadSubscriptions()}>Retry</Button>
			{/snippet}
		</Notice>
	{/if}

	{#if loadingError}
		<StateBlock state="error" title={loadingError} onretry={() => void loadFeedLinks()} />
	{:else}
		<FeedInflowSection
			view={inflowOpen ? "inflow" : "feeds"}
			stats={inflowStats}
			{feedLinks}
			{subscriptions}
			isLoading={isLoadingInflow}
			error={inflowError}
			onRetry={loadInflowStats}
			onSaveCap={handleSaveDailyCap}
			onCapCommitted={handleCapCommitted}
			onedit={() => {
				inflowOpen = true;
			}}
			onSubscribe={(id) => void handleSubscribe(id)}
			onUnsubscribe={(id) => {
				confirmingId = id;
			}}
			{confirmingId}
			{failures}
			{revision}
			busyIds={togglingIds}
			onConfirm={() => void handleDeleteConfirmed()}
			onCancel={() => {
				confirmingId = null;
			}}
		/>
	{/if}

</div>

<Toast items={toasts.items} onDismiss={toasts.remove} />

<style>
	.add {
		display: grid;
		gap: var(--space-3);
		padding: var(--space-4) 0;
	}

	.side {
		display: grid;
	}
	.side > :global(.a-btn) {
		justify-self: start;
	}

	/* One rule between the way back and the screen's name is enough. */
	.a-page > :global(.a-back + .a-screen) {
		border-bottom: 0;
	}

	@media (width >= 64rem) {
		.top {
			display: grid;
			grid-template-columns: minmax(0, 1fr) 16rem;
			gap: var(--space-7);
			align-items: start;
		}
		.add {
			grid-template-columns: minmax(0, 36rem) max-content;
			align-items: end;
		}
		.side :global(.opml) {
			border-top: 0;
		}
		/* Out of the flow, so that the button stays level with the field. */
		.add :global(.a-field) {
			position: relative;
		}
		.add :global(.a-field__err) {
			position: absolute;
			top: 100%;
			left: 0;
			right: 0;
		}
		.add.is-wrong {
			padding-bottom: var(--space-10);
		}
	}
</style>
