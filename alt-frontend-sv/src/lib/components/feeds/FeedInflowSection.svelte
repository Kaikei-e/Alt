<script lang="ts">
import { ConnectError } from "@connectrpc/connect";
import { tick } from "svelte";
import type {
	ConnectFeedSource,
	FeedInflowStatItem,
} from "#lib/connect/feeds.js";
import type { FeedLink } from "#lib/schema/feedLink.js";
import Button from "#lib/ui/Button.svelte";
import Confirm from "#lib/ui/Confirm.svelte";
import Notice from "#lib/ui/Notice.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Status from "#lib/ui/Status.svelte";
import TextField from "#lib/ui/TextField.svelte";
import {
	DAILY_CAP_MAX,
	DAILY_CAP_MIN,
	type FeedInflowSortKey,
	formatDailyCap,
	formatInflowCount,
	formatReadRate,
	parseDailyCapInput,
	parseFeedUrlParts,
	resolveFeedDisplayName,
	sortFeedInflowStats,
} from "./feed-inflow.js";

interface Props {
	stats: readonly FeedInflowStatItem[];
	feedLinks: readonly FeedLink[];
	/** `null` while it is not known what is followed. */
	subscriptions?: readonly ConnectFeedSource[] | null;
	/** What a phone shows of each row; a desktop shows all of it. */
	view?: "all" | "feeds" | "inflow";
	/** Called when a cap is opened for editing. */
	onedit?: () => void;
	onSubscribe?: (feedLinkId: string) => void;
	onUnsubscribe?: (feedLinkId: string) => void;
	/** The row that is asking to be confirmed. */
	confirmingId?: string | null;
	/** What could not be done to a row, by feed, said on that row. */
	failures?: Record<string, string>;
	/** Rows are ordered again when this changes, as when a sort is chosen. */
	revision?: number;
	busyIds?: ReadonlySet<string>;
	onConfirm?: () => void;
	onCancel?: () => void;
	isLoading: boolean;
	error: string | null;
	onRetry: () => void;
	onSaveCap: (
		feedLinkId: string,
		dailyCap?: number,
	) => Promise<number | undefined>;
	onCapCommitted?: (feedLinkId: string, dailyCap?: number) => void;
}

const {
	stats,
	feedLinks,
	subscriptions = null,
	isLoading,
	error,
	onRetry,
	onSaveCap,
	onCapCommitted,
	view = "all",
	onedit,
	onSubscribe,
	onUnsubscribe,
	confirmingId = null,
	failures = {},
	revision = 0,
	busyIds = new Set(),
	onConfirm,
	onCancel,
}: Props = $props();

// Worst first is the default: a feed that stopped working is what brings a reader here.
let sortBy = $state<FeedInflowSortKey | "needs-look">("needs-look");
let query = $state("");
let listEl = $state<HTMLElement | null>(null);
let editingFeedId = $state<string | null>(null);
let draftCap = $state("");
let pendingCaps = $state<Record<string, number | null>>({});
let confirmedCaps = $state<Record<string, number | null>>({});
let savingIds = $state<Set<string>>(new Set());
let rowErrors = $state<Record<string, string>>({});

$effect(() => {
	// Reset local committed overrides whenever fresh server stats arrive.
	stats;
	confirmedCaps = {};
});

const feedLinksById = $derived(
	new Map<string, FeedLink>(feedLinks.map((link) => [link.id, link])),
);

const subscriptionsById = $derived(
	new Map<string, ConnectFeedSource>(
		(subscriptions ?? []).map((sub) => [sub.id, sub]),
	),
);

function getDisplayName(stat: FeedInflowStatItem): string {
	return resolveFeedDisplayName(stat, feedLinksById, subscriptionsById);
}

function getEffectiveCap(stat: FeedInflowStatItem): number | undefined {
	if (Object.hasOwn(pendingCaps, stat.feedLinkId)) {
		const v = pendingCaps[stat.feedLinkId];
		return v === null ? undefined : v;
	}
	if (Object.hasOwn(confirmedCaps, stat.feedLinkId)) {
		const v = confirmedCaps[stat.feedLinkId];
		return v === null ? undefined : v;
	}
	return stat.dailyCap;
}

const HEALTH = {
	healthy: { tone: "ok", label: "OK" },
	warning: { tone: "warn", label: "Failing" },
	error: { tone: "bad", label: "Failed" },
	inactive: { tone: "none", label: "Off" },
	unknown: { tone: "none", label: "Not checked" },
} as const;

const counted = $derived(new Set(stats.map((stat) => stat.feedLinkId)));

// Every registered feed has a row, with or without reading figures.
const everyFeed = $derived([
	...stats,
	...feedLinks
		.filter((link) => !counted.has(link.id))
		.map((link) => ({
			feedLinkId: link.id,
			url: link.url,
			dailyCap: undefined,
			inflowCount: 0,
			readCount: 0,
			openedCountLegacy: 0,
			readRate: 0,
		})),
]);

function needsLook(stat: FeedInflowStatItem): number {
	// A feed the reader has left is nothing to act on.
	if (subscriptions && !subscriptionsById.get(stat.feedLinkId)?.isSubscribed)
		return 0;
	const status = feedLinksById.get(stat.feedLinkId)?.healthStatus;
	return status === "warning" || status === "error" || status === "inactive"
		? 1
		: 0;
}

const ranked = $derived(
	sortBy === "needs-look"
		? sortFeedInflowStats(everyFeed, "name", getDisplayName).sort(
				(a, b) => needsLook(b) - needsLook(a),
			)
		: sortFeedInflowStats(everyFeed, sortBy, getDisplayName),
);

// Following or leaving a feed changes its rank; moving the row then would carry the screen off with it.
let kept = { key: "", ids: [] as string[] };
const ordered = $derived.by(() => {
	const key = `${sortBy}:${revision}`;
	const at = new Map(
		key === kept.key ? kept.ids.map((id, index) => [id, index]) : [],
	);
	const rows = ranked
		.filter((stat) => at.has(stat.feedLinkId))
		.sort((a, b) => (at.get(a.feedLinkId) ?? 0) - (at.get(b.feedLinkId) ?? 0));
	for (const [index, stat] of ranked.entries()) {
		if (!at.has(stat.feedLinkId)) rows.splice(index, 0, stat);
	}
	kept = { key, ids: rows.map((stat) => stat.feedLinkId) };
	return rows;
});

const sortedStats = $derived(
	ordered.filter((stat) =>
		getDisplayName(stat).toLowerCase().includes(query.trim().toLowerCase()),
	),
);

// The button and the field take each other's place, so the focus moves with them.
async function focusCap(feedLinkId: string, testId: string) {
	await tick();
	listEl
		?.querySelector<HTMLElement>(
			`[data-feed-link-id="${feedLinkId}"] [data-testid="${testId}"]`,
		)
		?.focus();
}

// A failure may land below the screen, or behind the tab bar of a phone.
function reveal(node: HTMLElement) {
	node.scrollIntoView({ block: "nearest" });
}

function startEdit(stat: FeedInflowStatItem) {
	const current = getEffectiveCap(stat);
	editingFeedId = stat.feedLinkId;
	draftCap = current !== undefined ? String(current) : "";
	const nextErrors = { ...rowErrors };
	delete nextErrors[stat.feedLinkId];
	rowErrors = nextErrors;
	void focusCap(stat.feedLinkId, "inflow-cap-input");
}

function cancelEdit() {
	if (editingFeedId) {
		const nextErrors = { ...rowErrors };
		delete nextErrors[editingFeedId];
		rowErrors = nextErrors;
		void focusCap(editingFeedId, "inflow-cap-edit");
	}
	editingFeedId = null;
	draftCap = "";
}

async function applyCapChange(feedLinkId: string, nextCap?: number) {
	if (savingIds.has(feedLinkId)) return;

	const nextPending = { ...pendingCaps, [feedLinkId]: nextCap ?? null };
	pendingCaps = nextPending;

	const nextErrors = { ...rowErrors };
	delete nextErrors[feedLinkId];
	rowErrors = nextErrors;

	editingFeedId = null;
	draftCap = "";
	savingIds = new Set([...savingIds, feedLinkId]);
	void focusCap(feedLinkId, "inflow-cap-edit");

	try {
		const savedCap = await onSaveCap(feedLinkId, nextCap);
		confirmedCaps = { ...confirmedCaps, [feedLinkId]: savedCap ?? null };
		onCapCommitted?.(feedLinkId, savedCap);
	} catch (err) {
		const reason =
			err instanceof Error ? ConnectError.from(err).rawMessage : "";
		const message = `Could not update the daily cap. ${reason}`.trim();
		rowErrors = { ...rowErrors, [feedLinkId]: message };
	} finally {
		const cleanedPending = { ...pendingCaps };
		delete cleanedPending[feedLinkId];
		pendingCaps = cleanedPending;

		const nextSaving = new Set(savingIds);
		nextSaving.delete(feedLinkId);
		savingIds = nextSaving;
	}
}

async function handleSave(feedLinkId: string) {
	const parsed = parseDailyCapInput(String(draftCap));
	if (!parsed.ok) {
		rowErrors = { ...rowErrors, [feedLinkId]: parsed.error };
		return;
	}
	await applyCapChange(feedLinkId, parsed.value);
}

async function handleClear(feedLinkId: string) {
	await applyCapChange(feedLinkId, undefined);
}
</script>

<section class="feeds" data-view={view} aria-labelledby="feed-inflow-heading">
	<h2 id="feed-inflow-heading" class="sr-only">Your feeds and their last 30 days</h2>

	{#if everyFeed.length > 0}
		<div class="controls">
			<div class="find">
				<TextField label="Find a feed" placeholder="Name or address" bind:value={query} />
			</div>
			<div class="a-field sort">
				<label for="feed-inflow-sort">Sort</label>
				<select
					id="feed-inflow-sort"
					class="a-input"
					bind:value={sortBy}
					data-testid="inflow-sort-select"
				>
					<option value="needs-look">Needs a look first</option>
					<option value="name">Name</option>
					<option value="most-inflow">Most inflow</option>
					<option value="lowest-read-rate">Lowest read rate</option>
				</select>
			</div>
		</div>
	{/if}

	{#if isLoading && stats.length === 0}
		<StateBlock state="loading" label="Loading reading figures" testId="inflow-loading" />
	{:else if error}
		<div data-testid="inflow-error">
			<Notice tone="bad">
				Could not load reading figures.
				{#snippet action()}
					<Button variant="quiet" data-testid="inflow-retry" onclick={onRetry}>Retry</Button>
				{/snippet}
			</Notice>
		</div>
	{/if}

	{#if everyFeed.length === 0}
		{#if !isLoading && !error}
			<p class="t-body slate none" data-testid="inflow-empty">
				<b>No feeds yet.</b> Add one above.
			</p>
		{/if}
	{:else if sortedStats.length === 0}
		<p class="t-body slate none">No feed matches that.</p>
	{:else}
		<div class="head t-micro slate" aria-hidden="true">
			<span>State</span>
			<span>Feed</span>
			<span class="wide-only">Last result</span>
			<span class="r">In, 30 d</span>
			<span class="r">Read</span>
			<span class="r">Read rate</span>
			<span>Daily cap</span>
		</div>

		<ul data-testid="inflow-list" bind:this={listEl}>
			{#each sortedStats as stat (stat.feedLinkId)}
				{@const id = stat.feedLinkId}
				{@const displayName = getDisplayName(stat)}
				{@const urlParts = parseFeedUrlParts(displayName)}
				{@const link = feedLinksById.get(id)}
				{@const health = link && HEALTH[link.healthStatus]}
				{@const followed = subscriptions === null ? undefined : subscriptionsById.get(id)?.isSubscribed === true}
				{@const effectiveCap = getEffectiveCap(stat)}
				{@const isEditing = editingFeedId === id}
				{@const rowError = rowErrors[id]}
				{@const hasFigures = counted.has(id)}
				<li class="row" data-testid="inflow-row" data-feed-link-id={id}>
					<span class="state">
						{#if health}<Status tone={health.tone} label={health.label} />{/if}
					</span>
					<p class="name" title={displayName}>
						<span class="t-ui">{urlParts.host}</span>
						{#if urlParts.pathAndQuery}
							<span class="path t-meta slate">{urlParts.pathAndQuery}</span>
						{/if}
					</p>
					<div class="result t-meta slate">
						{#if link && link.consecutiveFailures > 0}
							<p>
								{link.consecutiveFailures}
								{link.consecutiveFailures === 1 ? "failure" : "failures in a row"}
							</p>
							{#if link.lastFailureReason}
								<details>
									<summary>Details</summary>
									<p>{link.lastFailureReason}</p>
								</details>
							{/if}
						{/if}
					</div>

					{#if hasFigures}
						<dl class="figures t-meta">
							<div>
								<dt>In</dt>
								<dd data-testid="inflow-count">{formatInflowCount(stat.inflowCount)}</dd>
							</div>
							<div>
								<dt>Read</dt>
								<dd data-testid="inflow-read-count">{formatInflowCount(stat.readCount)}</dd>
							</div>
							<div>
								<dt>Read rate</dt>
								<dd data-testid="inflow-read-rate">
									{formatReadRate(stat.inflowCount, stat.readRate)}
								</dd>
							</div>
							{#if stat.openedCountLegacy > 0}
								<p class="legacy slate" data-testid="inflow-legacy-opened">
									Opened (older): {formatInflowCount(stat.openedCountLegacy)}
								</p>
							{/if}
						</dl>
					{/if}

					<div class={["cap", isEditing && "is-editing"]}>
						{#if isEditing}
							<form
								novalidate
								onsubmit={(event) => {
									event.preventDefault();
									void handleSave(id);
								}}
							>
								<input
									type="number"
									min={DAILY_CAP_MIN}
									max={DAILY_CAP_MAX}
									step="1"
									inputmode="numeric"
									aria-label="Daily cap for {displayName}"
									placeholder="1–500"
									bind:value={draftCap}
									disabled={savingIds.has(id)}
									class="a-input"
									data-testid="inflow-cap-input"
								/>
								<Button variant="quiet" type="submit" data-testid="inflow-cap-save">Save</Button>
								<Button variant="quiet" data-testid="inflow-cap-clear" onclick={() => void handleClear(id)}>No cap</Button>
								<Button variant="quiet" onclick={cancelEdit}>Cancel</Button>
							</form>
						{:else if hasFigures}
							<Button
								variant="quiet"
								data-testid="inflow-cap-edit"
								aria-label="Daily cap for {displayName}: {formatDailyCap(effectiveCap)}"
								onclick={() => {
									onedit?.();
									startEdit(stat);
								}}
							>
								<span><span class="narrow-only">{"Daily cap: "}</span><span data-testid="inflow-cap-value">{formatDailyCap(effectiveCap)}</span></span>
							</Button>
						{/if}
						{#if rowError}
							<p class="row-error t-meta" role="alert" {@attach reveal}>{rowError}</p>
						{/if}
					</div>

					<div class="acts">
						{#if link && followed === false}
							<Button
								variant="quiet"
								aria-label="Subscribe to feed"
								data-feed-action
								busy={busyIds.has(id)}
								onclick={() => onSubscribe?.(id)}
							>
								Subscribe
							</Button>
						{:else if link && confirmingId !== id}
							<Button
								variant="quiet"
								aria-label="Unsubscribe from feed"
								data-feed-action
								onclick={() => onUnsubscribe?.(id)}
							>
								Unsubscribe
							</Button>
						{/if}
					</div>

					{#if failures[id]}
						<p class="row-error t-meta" role="alert" {@attach reveal}>{failures[id]}</p>
					{/if}

					{#if confirmingId === id}
						<div class="ask">
							<Confirm
								title="Unsubscribe from this feed?"
								text="Its articles will no longer appear in your feeds. The source stays in this list, and you can subscribe again at any time."
								confirmLabel="Unsubscribe"
								busy={busyIds.has(id)}
								returnTo={() => listEl?.querySelector<HTMLElement>(`[data-feed-link-id="${id}"] [data-feed-action]`)}
								onconfirm={() => onConfirm?.()}
								oncancel={() => onCancel?.()}
							/>
						</div>
					{/if}
				</li>
			{/each}
		</ul>
		<p class="t-meta slate help">
			A cap limits how many articles from a feed reach Swipe and Gallery each day. Search still finds the rest.
		</p>
	{/if}
</section>

<style>
	.controls {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		gap: var(--space-4);
		padding: var(--space-4) 0;
	}
	.find {
		display: none;
	}
	.sort {
		flex: 1;
	}
	.head {
		display: none;
	}
	.none,
	.help {
		padding: var(--space-4) 0;
	}
	ul {
		border-top: var(--rule-head) solid var(--alt-charcoal);
	}
	.row {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		column-gap: var(--space-4);
		align-items: center;
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.name {
		grid-area: 1 / 1;
		overflow-wrap: anywhere;
	}
	.name > span {
		display: block;
	}
	.name > .path {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
	}
	.feeds {
		container-type: inline-size;
	}
	.state {
		grid-area: 1 / 2;
		justify-self: end;
	}
	.result,
	.figures,
	.ask {
		grid-column: 1 / -1;
	}
	.cap {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-4);
	}
	.cap form {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-4);
	}
	.cap input {
		width: 6rem;
		min-height: var(--target-min);
	}
	.cap {
		grid-column: 1;
	}
	.cap.is-editing {
		grid-column: 1 / -1;
	}
	.acts {
		display: flex;
		justify-content: flex-end;
		grid-column: 2;
	}
	.figures {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1) var(--space-4);
		font-variant-numeric: tabular-nums;
	}
	.figures > div {
		display: flex;
		gap: var(--space-1);
	}
	.figures dt {
		color: var(--alt-slate);
	}
	.legacy {
		flex-basis: 100%;
	}
	details > summary {
		min-height: var(--target-min);
		align-content: center;
	}
	details > p {
		overflow-wrap: anywhere;
	}
	.row-error {
		flex-basis: 100%;
		grid-column: 1 / -1;
		color: var(--alt-error);
		scroll-margin-bottom: var(--bottom-nav);
		overflow-wrap: anywhere;
	}

	@media (width < 64rem) {
		.feeds[data-view="feeds"] :is(.figures, .sort) {
			display: none;
		}
		.feeds[data-view="inflow"] :is(.state, .result, .acts) {
			display: none;
		}
	}

	@media (width >= 64rem) {
		.find {
			display: block;
			width: 16rem;
		}
		.sort {
			flex: 0 0 15rem;
		}
		.narrow-only {
			display: none;
		}
		.head,
		.row {
			display: grid;
			grid-template-columns: 6rem minmax(0, 1fr) repeat(3, 3.5rem) 6rem 6.5rem;
			column-gap: var(--space-3);
		}
		.head {
			padding-bottom: var(--space-2);
			align-items: end;
		}
		.head .r {
			text-align: right;
		}
		.head .wide-only {
			display: none;
		}
		.state {
			grid-area: 1 / 1;
			justify-self: start;
		}
		.name {
			grid-area: 1 / 2;
		}
		.result {
			grid-area: 2 / 2;
		}
		.figures {
			display: grid;
			grid-area: 1 / 3 / 2 / 6;
			grid-template-columns: repeat(3, 3.5rem);
			column-gap: var(--space-3);
			text-align: right;
		}
		.figures > div {
			display: block;
		}
		.figures dt {
			position: absolute;
			width: 1px;
			height: 1px;
			overflow: hidden;
			clip-path: inset(50%);
		}
		.legacy {
			grid-column: 1 / -1;
		}
		.cap {
			grid-area: 1 / 6;
		}
		.cap.is-editing {
			grid-area: 3 / 1 / 4 / -1;
		}
		.acts {
			grid-area: 1 / 7;
		}
		.ask {
			grid-row: 4;
		}
	}

	/* The last result takes a column of its own only where names keep their room. */
	@container (width >= 56rem) {
		.head,
		.row {
			grid-template-columns: 6rem minmax(0, 1fr) minmax(0, 1fr) repeat(3, 4.5rem) 7rem 7rem;
		}
		.head .wide-only {
			display: block;
		}
		.result {
			grid-area: 1 / 3;
		}
		.figures {
			grid-area: 1 / 4 / 2 / 7;
			grid-template-columns: repeat(3, 4.5rem);
		}
		.cap {
			grid-area: 1 / 7;
		}
		.acts {
			grid-area: 1 / 8;
		}
	}
</style>
