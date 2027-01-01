<script lang="ts">
import { getContext, onMount, tick, untrack } from "svelte";
import { SvelteMap } from "svelte/reactivity";
import {
	listSubscriptionsClient,
	updateFeedReadStatusClient,
} from "#lib/api/client/feeds.js";
import FeedGrid from "#lib/components/desktop/feeds/FeedGrid.svelte";
import FeedSourceExcludeFilter from "#lib/components/desktop/feeds/FeedSourceExcludeFilter.svelte";
import type { FeedGridApi } from "#lib/components/desktop/feeds/feed-grid-types.js";
import LibraryDetail from "#lib/components/desktop/feeds/LibraryDetail.svelte";
import EmptyFeedState from "#lib/components/mobile/EmptyFeedState.svelte";
import FeedCard from "#lib/components/mobile/FeedCard.svelte";
import MobileFeedExcludeFilter from "#lib/components/mobile/feeds/MobileFeedExcludeFilter.svelte";
import { createDispatchSession } from "#lib/components/mobile/feeds/swipe/dispatch-session.svelte.js";
import type { ConnectFeedSource } from "#lib/connect/feeds.js";
import { keepRowInPlace } from "#lib/feeds/keep-row-in-place.js";
import { dayLabel } from "#lib/feeds/list-labels.js";
import { MARK_AS_READ_FAILED_MESSAGE } from "#lib/feeds/mark-as-read-feedback.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { rememberOnBack } from "#lib/lists/remember-list.js";
import { renderFeedToReaderItem } from "#lib/reader/mappers.js";
import {
	openReaderOverlay,
	replaceReaderOverlayItems,
} from "#lib/reader/reader-overlay.svelte.js";
import type { ReaderArticleItem } from "#lib/reader/types.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import {
	CONNECTION_RECOVERY_KEY,
	type ConnectionRecoveryStore,
} from "#lib/stores/connection-recovery.svelte.js";
import { useToastStore } from "#lib/stores/toast.svelte.js";
import { isDesktop, isMobile } from "#lib/stores/viewport.svelte.js";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Segmented from "#lib/ui/Segmented.svelte";
import Toast from "#lib/ui/Toast.svelte";
import { getEffectiveDomain } from "#lib/utils/feed-source-filter.js";
import { page } from "$app/state";

interface PageData {
	initialFeeds?: RenderFeed[];
	error?: string;
}

const { data }: { data: PageData } = $props();
const toast = useToastStore();
const connectionRecovery = getContext<ConnectionRecoveryStore | undefined>(
	CONNECTION_RECOVERY_KEY,
);

/**
 * Which wire the reader arrived at, decided once.
 *
 * The phone list only ever showed unread dispatches; the desk grid showed
 * everything, with "unread only" as a filter the reader could tick. Those are
 * two different questions asked of two different RPCs, and now that both
 * viewports share one grid, one of them has to be the starting point.
 *
 * It is read here, outside any reactive context, on purpose: a rotation must
 * not change which wire is being read. If `unreadOnly` followed the viewport,
 * turning the phone would change the data source, and the grid would answer by
 * throwing the list away and fetching page one again — the exact failure this
 * whole change exists to remove. The desk's filter is still live; it just has
 * to be a decision the reader makes, not one the accelerometer makes.
 */
const arrivedOnPhone = isMobile();

let filters = $state({
	unreadOnly: arrivedOnPhone,
	excludedFeedLinkIds: [] as string[],
});
rememberOnBack(
	"feed-filters",
	() => $state.snapshot(filters),
	(saved) => {
		filters = saved;
	},
);
let feedGridApi = $state<FeedGridApi | null>(null);
let root = $state<HTMLDivElement>();
let feedSources = $state<ConnectFeedSource[]>([]);
let isProcessingMarkAsRead = $state(false);
let isMarkingAsRead = $state(false);

/**
 * The server-rendered first screen, handed to the grid so the reader sees
 * dispatches before any client request goes out.
 *
 * `+page.server.ts` loads it from the *unread* RPC, so it only belongs under a
 * grid that is asking the same question. A desk arrival starts on the full
 * wire and gets nothing here rather than a screenful of rows that quietly
 * exclude everything already read.
 */
const seededFeeds = $derived(arrivedOnPhone ? (data.initialFeeds ?? []) : []);

const SHOWN = [
	{ value: true, label: "Unread" },
	{ value: false, label: "All" },
];

const hiddenDomain = $derived.by(() => {
	const source = feedSources.find((s) =>
		filters.excludedFeedLinkIds.includes(s.id),
	);
	return source ? getEffectiveDomain(source.url) : null;
});

function showUnread(unreadOnly: boolean) {
	// What was kept through a reload belongs to the list being left.
	kept = undefined;
	filters = { ...filters, unreadOnly };
}

function hideSources(excludedFeedLinkIds: string[]) {
	kept = undefined;
	filters = { ...filters, excludedFeedLinkIds };
}

async function loadFeedSources() {
	try {
		feedSources = await listSubscriptionsClient();
	} catch (e) {
		console.error("Failed to load feed sources:", e);
	}
}

onMount(() => {
	void loadFeedSources();
});

// Nothing waits behind Undo once the reader can no longer press it.
onMount(() => {
	const flush = () => {
		session.flush({ keepalive: true });
		withdrawOffer();
	};
	const onVisibility = () => {
		if (document.visibilityState === "hidden") flush();
	};
	window.addEventListener("pagehide", flush);
	document.addEventListener("visibilitychange", onVisibility);
	return () => {
		window.removeEventListener("pagehide", flush);
		document.removeEventListener("visibilitychange", onVisibility);
		session.flush();
	};
});

// Safari drops connections after a long spell in the background. One recovery
// handler for both viewports now — the phone list used to keep its own.
$effect(() => {
	if (!connectionRecovery) return;
	const unsubscribe = connectionRecovery.subscribe((info) => {
		console.info("[Feeds] Connection recovery triggered:", info.reason);
		void loadFeedSources();
		void reload();
	});
	return unsubscribe;
});

function handleSelectFeed(feed: RenderFeed) {
	const visibleFeeds = feedGridApi?.getVisibleFeeds() ?? [];
	const index = visibleFeeds.findIndex(
		(f) => f.normalizedUrl === feed.normalizedUrl,
	);
	// A list being reloaded no longer holds it: open it alone, not whatever is first.
	const shown = index >= 0 ? visibleFeeds : [feed];
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: shown.map(renderFeedToReaderItem),
		currentIndex: Math.max(index, 0),
		onMarkAsRead: handleMarkAsReadInOverlay,
		isMarkingAsRead: () => isMarkingAsRead || isProcessingMarkAsRead,
		onArticleIdResolved: (url, articleId) => {
			articleIdOf.set(url, articleId);
			feedGridApi?.setFeedArticleId(url, articleId);
		},
		onArticlesRead: (articleIds) => {
			settle(
				failedUrls.filter((url) =>
					articleIds.includes(articleIdOf.get(url) ?? ""),
				),
			);
			feedGridApi?.markFeedReadByArticleIds(articleIds);
		},
	});
}

async function handleMarkAsReadInOverlay(item: ReaderArticleItem) {
	if (!item.url || isMarkingAsRead) return;

	try {
		isMarkingAsRead = true;
		// Its message takes the place of the one that offers Undo.
		session.flush();
		await updateFeedReadStatusClient(item.url);
		handleMarkAsRead(item.url, true);
		markedUrls = [...markedUrls, item.url];
		settle([item.url]);
		toast.push("Marked as read", "success");
	} catch (error) {
		console.error("Failed to mark feed as read:", error);
		// The overlay covers the list, so a notice down there would not be seen.
		toast.push(MARK_AS_READ_FAILED_MESSAGE, "error");
	} finally {
		isMarkingAsRead = false;
	}
}

// The server cannot mark an article unread, so a row's mark waits here until Undo is gone.
const session = createDispatchSession({
	onPass: commitMarkAsRead,
	onQueue: commitMarkAsRead,
});
let offer: { id: string; url: string } | null = null;

/** Marked on this visit: kept off the list while a fresh copy of it still says unread. */
let markedUrls = $state<string[]>([]);
let failedUrls = $state<string[]>([]);

const hiddenUrls = $derived(new Set(markedUrls));

const articleIdOf = new Map<string, string>();

function settle(urls: string[]) {
	failedUrls = failedUrls.filter((url) => !urls.includes(url));
}

function withdrawOffer() {
	if (offer) toast.remove(offer.id);
	offer = null;
}

// A failed row that the list no longer holds still has to be spoken of.
const unplacedFailure = $derived(
	failedUrls.find((url) => !feedGridApi?.getFeedByUrl(url)),
);

async function commitMarkAsRead(
	feedUrl: string,
	options?: { keepalive?: boolean },
) {
	try {
		await (options
			? updateFeedReadStatusClient(feedUrl, options)
			: updateFeedReadStatusClient(feedUrl));
	} catch (e) {
		console.error("Failed to mark feed as read:", e);
		putBack(feedUrl);
		if (offer?.url === feedUrl) withdrawOffer();
		failedUrls = [...failedUrls, feedUrl];
	}
}

function putBack(feedUrl: string) {
	markedUrls = markedUrls.filter((url) => url !== feedUrl);
	feedGridApi?.restoreFeedByUrl(feedUrl);
}

function takeOff(feedUrl: string) {
	settle([feedUrl]);
	const articleId = feedGridApi?.getFeedByUrl(feedUrl)?.articleId;
	if (articleId) articleIdOf.set(feedUrl, articleId);
	const place = focusedRow();
	// In this order: a row already held back would not be found to remove.
	handleMarkAsRead(feedUrl);
	markedUrls = [...markedUrls, feedUrl];
	if (place >= 0) void focusRow(place);
}

function rows() {
	return Array.from(
		root?.querySelectorAll<HTMLElement>(
			'[data-testid="feed-card-container"]',
		) ?? [],
	);
}

function focusedRow() {
	return rows().findIndex((row) => row.contains(document.activeElement));
}

// The button that had the focus leaves with its row.
async function focusRow(place: number) {
	await tick();
	if (document.activeElement !== document.body) return;
	const left = rows();
	const row = left[place] ?? left[place - 1];
	(row?.querySelector<HTMLElement>(".open") ?? root)?.focus({
		preventScroll: true,
	});
}

function handleMarkAsReadFromCard(feedUrl: string) {
	if (!feedGridApi) return;

	takeOff(feedUrl);
	session.dismiss(feedUrl);
	const id = toast.push("Marked as read", "success", {
		action: { label: "Undo", run: undoMarkAsRead },
	});
	offer = { id, url: feedUrl };
}

function undoMarkAsRead() {
	const restored = session.undo();
	if (restored) putBack(restored.link);
}

function dismissToast(id: string) {
	toast.remove(id);
	if (id === offer?.id) session.flush();
}

function retryMarkAsRead(feedUrl: string) {
	takeOff(feedUrl);
	void commitMarkAsRead(feedUrl);
}

function handleMarkAsRead(feedUrl: string, fromOverlay = false) {
	if (isProcessingMarkAsRead || !feedGridApi) return;

	isProcessingMarkAsRead = true;

	const currentFeeds = feedGridApi.getVisibleFeeds();
	const currentIdx = currentFeeds.findIndex(
		(f: RenderFeed) => f.normalizedUrl === feedUrl,
	);
	const isLastFeed = currentIdx === currentFeeds.length - 1;

	const { nextFeedUrl, totalCount } = feedGridApi.removeFeedByUrl(feedUrl);
	const remainingFeeds = feedGridApi.getVisibleFeeds();

	if (fromOverlay) {
		const isEnd = totalCount === 0 || isLastFeed || nextFeedUrl === null;
		const nextIdx = remainingFeeds.findIndex(
			(f: RenderFeed) => f.normalizedUrl === nextFeedUrl,
		);
		replaceReaderOverlayItems(
			remainingFeeds.map(renderFeedToReaderItem),
			isEnd ? -1 : Math.max(nextIdx, 0),
			feedUrl,
		);
	}

	feedGridApi.fetchReplacementFeed();
	isProcessingMarkAsRead = false;
}

// The desk reads one article beside the list. It is held by URL, so a rotation keeps it.
let selectedUrl = $state<string | null>(null);
let side = $state<HTMLDivElement>();
const favorites = new SvelteMap<string, "saving" | "saved">();
const presses = createPressHold();

/** The panel stays once the desk has been seen, hidden on a narrower screen, so nothing is asked for twice. */
let wideSeen = $state(isDesktop());
$effect(() => {
	if (isDesktop()) wideSeen = true;
});

const listed = $derived(feedGridApi?.getVisibleFeeds() ?? []);
const found = $derived(listed.find((f) => f.normalizedUrl === selectedUrl));

// A recovered connection empties the list for a moment; the panel keeps its article through it.
let kept = $state<RenderFeed>();
const selected = $derived(found ?? kept);

let reloads = 0;
async function reload() {
	kept = found ?? kept;
	const turn = ++reloads;
	await feedGridApi?.refresh();
	// An earlier reload gives up early; only the latest one has the list.
	if (turn === reloads) kept = undefined;
}

rememberOnBack(
	"library-selection",
	() => selectedUrl,
	(saved) => {
		selectedUrl = saved;
	},
);

// The reader takes the focus with it when it closes over an article that has since left the list.
let readerOpen = false;
$effect(() => {
	const open = Boolean(page.state.reader);
	const closed = readerOpen && !open;
	readerOpen = open;
	if (closed && isDesktop()) {
		void tick().then(() => {
			if (document.activeElement === document.body) void focusSide();
		});
	}
});

// The browser drops the focus as the panel is hidden, so where it was is noted on the way in.
let focusWasInSide = false;
function noteFocus(event: FocusEvent) {
	focusWasInSide = Boolean(side?.contains(event.target as Node));
}

// Focus that left for nowhere while the panel still showed was not taken by a narrower window.
function noteBlur(event: FocusEvent) {
	if (!event.relatedTarget && side?.checkVisibility()) focusWasInSide = false;
}

$effect.pre(() => {
	if (isDesktop() || !focusWasInSide) return;
	focusWasInSide = false;
	const row = root?.querySelector<HTMLElement>("[aria-current]");
	void tick().then(() => row?.focus({ preventScroll: true }));
});

onMount(() => keepRowInPlace(rows));

// A selected row that leaves hands over to the one that took its place.
let place = 0;
$effect.pre(() => {
	const index = listed.findIndex((f) => f.normalizedUrl === selectedUrl);
	if (index >= 0) {
		place = index;
		return;
	}
	if (kept) return;
	const next = listed[place] ?? listed.at(-1);
	const hadFocus = side?.contains(document.activeElement);
	if (next) {
		if (untrack(() => selectedUrl) !== null) presses.start();
		selectedUrl = next.normalizedUrl;
	}
	if (hadFocus) void focusSide();
});

async function focusSide() {
	await tick();
	(side?.querySelector<HTMLElement>("h2") ?? root)?.focus();
}

function pressRow(feed: RenderFeed) {
	if (!isDesktop()) {
		handleSelectFeed(feed);
		return;
	}
	// A press from the keyboard goes on to the article; a pointer stays on the list.
	const byKey = document.activeElement?.matches(":focus-visible");
	selectedUrl = feed.normalizedUrl;
	if (byKey) void focusSide();
}

function leaveSide(event: KeyboardEvent) {
	// Escape belongs to the reader while it covers the list.
	if (page.state.reader || event.defaultPrevented) return;
	if (event.key !== "Escape" || !side?.contains(document.activeElement)) return;
	root?.querySelector<HTMLElement>("[aria-current]")?.focus();
}

// Only the unread list drops a queued row, which then needs a way back.
function offerUnqueue(feed: RenderFeed) {
	const articleId = feed.articleId;
	if (!filters.unreadOnly || !articleId) return;
	session.flush();
	offer = null;
	toast.push("Added to Read today", "success", {
		action: {
			label: "Undo",
			run: () => {
				readTodayQueue.unqueue(articleId).catch((error) => {
					console.error("Failed to undo Read today:", error);
					toast.push("Could not remove from Read today.", "error");
				});
			},
		},
	});
}

// A message takes the place of the one before it, so nothing is left waiting behind an Undo.
function sayFailed(message: string) {
	session.flush();
	offer = null;
	toast.push(message, "error");
}

function handleFeedGridReady(api: FeedGridApi) {
	feedGridApi = api;
}
</script>

<svelte:head>
	<title>Library - Alt</title>
</svelte:head>

<svelte:window onkeydown={leaveSide} onfocusin={noteFocus} onfocusout={noteBlur} />

<Toast items={toast.items} onDismiss={dismissToast} />

<!-- One list at every width: only the filter control differs, so a rotation keeps the list. -->
<div class="a-page" bind:this={root} tabindex="-1">
	<ScreenHeader title="Library">
		{#snippet action()}
			{#if isDesktop()}
				<div class="tools">
					<Segmented label="Show" options={SHOWN} value={filters.unreadOnly} onchange={showUnread} />
					<FeedSourceExcludeFilter
						sources={feedSources}
						excludedFeedLinkIds={filters.excludedFeedLinkIds}
						onExclude={hideSources}
						onClearExclusion={() => hideSources([])}
					/>
				</div>
			{:else}
				<MobileFeedExcludeFilter
					sources={feedSources}
					excludedFeedLinkIds={filters.excludedFeedLinkIds}
					unreadOnly={filters.unreadOnly}
					onUnreadChange={showUnread}
					onExclude={hideSources}
					onClearExclusion={() => hideSources([])}
				/>
			{/if}
		{/snippet}
	</ScreenHeader>

	{#if !isDesktop() && hiddenDomain}
		<div class="hiding">
			<span class="t-meta slate">Hiding {hiddenDomain}</span>
			<Button
				variant="quiet"
				aria-label="Stop hiding {hiddenDomain}"
				data-testid="exclude-chip-active"
				onclick={() => hideSources([])}
			>Show</Button>
		</div>
	{/if}

	{#if unplacedFailure}
		<Notice tone="bad">
			{MARK_AS_READ_FAILED_MESSAGE}
			{#snippet action()}
				<Button variant="quiet" onclick={() => retryMarkAsRead(unplacedFailure)}>Retry</Button>
			{/snippet}
		</Notice>
	{/if}

	<!-- One grid at every width; the panel is a sibling, so the list never remounts. -->
	<div class={["library", selected && "has-side"]}>
		<div class="list">
			<FeedGrid
				onSelectFeed={pressRow}
				unreadOnly={filters.unreadOnly}
				excludedFeedLinkIds={filters.excludedFeedLinkIds}
				excludeQueued={filters.unreadOnly}
				onReady={handleFeedGridReady}
				initialFeeds={seededFeeds}
				gridClass=""
				gridTestId="virtual-feed-list"
				loadingText="Loading your library"
				groupOf={(feed) => dayLabel(feed.created_at)}
				{hiddenUrls}
			>
				{#snippet cardRenderer({ feed, isRead, onSelect }: { feed: RenderFeed; index: number; isRead: boolean; onSelect: (feed: RenderFeed) => void })}
					<FeedCard
						{feed}
						{isRead}
						setIsReadStatus={handleMarkAsReadFromCard}
						{onSelect}
						failed={failedUrls.includes(feed.normalizedUrl)}
						onRetry={() => retryMarkAsRead(feed.normalizedUrl)}
						compact={isDesktop()}
						current={isDesktop() && feed.normalizedUrl === selectedUrl}
					/>
				{/snippet}

				{#snippet emptyContent()}
					<EmptyFeedState />
				{/snippet}
			</FeedGrid>
		</div>

		{#if wideSeen && selected}
			<div class="side" bind:this={side}>
				{#key selected.normalizedUrl}
					<LibraryDetail
						feed={selected}
						{favorites}
						held={presses.held}
						onRead={() => handleSelectFeed(selected)}
						onMarkAsRead={() => handleMarkAsReadFromCard(selected.normalizedUrl)}
						onQueued={offerUnqueue}
						onFailed={sayFailed}
						visible={isDesktop()}
					/>
				{/key}
			</div>
		{/if}
	</div>
</div>

<style>
	.tools {
		display: grid;
		grid-template-columns: 11rem 15rem;
		gap: var(--space-3);
	}

	@media (width >= 64rem) {
		.a-page :global(.a-screen) {
			align-items: center;
		}
	}

	.side {
		display: none;
	}

	@media (width >= 64rem) {
		.has-side {
			display: grid;
			grid-template-columns: repeat(2, minmax(0, 1fr));
		}

		.has-side .list {
			border-right: var(--rule-row) solid var(--surface-border);
		}

		.list :global(.group) {
			padding-inline: var(--space-4);
		}

		/* Stays with the reader down a long list, and scrolls by itself past a long excerpt. */
		.side {
			position: sticky;
			top: 0;
			display: block;
			align-self: start;
			max-height: 100dvh;
			overflow-y: auto;
			padding-left: var(--space-7);
		}
	}

	.hiding {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
	}
</style>
