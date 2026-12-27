<script lang="ts">
import { ConnectError } from "@connectrpc/connect";
import { ArrowLeft, Home, Plus, RefreshCw, Trash2 } from "@lucide/svelte";
import { onMount, untrack } from "svelte";
import * as v from "valibot";
import {
	deleteFeedLinkClient,
	getFeedInflowStatsClient,
	listFeedLinksClient,
	listSubscriptionsClient,
	registerRssFeedClient,
	setSubscriptionDailyCapClient,
	subscribeClient,
	unsubscribeClient,
} from "#lib/api/client/index.js";
import PageHeader from "#lib/components/desktop/layout/PageHeader.svelte";
import FeedHealthBadge from "#lib/components/feeds/FeedHealthBadge.svelte";
import FeedInflowSection from "#lib/components/feeds/FeedInflowSection.svelte";
import HealthSummaryBar from "#lib/components/feeds/HealthSummaryBar.svelte";
import OpmlSection from "#lib/components/feeds/OpmlSection.svelte";
import { Button } from "#lib/components/ui/button/index.js";
import * as Dialog from "#lib/components/ui/dialog/index.js";
import { Input } from "#lib/components/ui/input/index.js";
import type {
	ConnectFeedSource,
	FeedInflowStatItem,
} from "#lib/connect/feeds.js";
import { closeOnBack } from "#lib/panels/close-on-back.svelte.js";
import type { FeedLink } from "#lib/schema/feedLink.js";
import { feedUrlSchema } from "#lib/schema/validation/feedUrlSchema.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import { goto } from "$app/navigation";

interface PageData {
	feedLinks: FeedLink[];
	error?: string;
}

const { data }: { data: PageData } = $props();

type ActionMessage = {
	type: "success" | "error";
	text: string;
};

let feedLinks = $state<FeedLink[]>(untrack(() => data.feedLinks ?? []));
let isLoadingLinks = $state(false);
let loadingError = $state<string | null>(untrack(() => data.error ?? null));
let feedUrl = $state("");
let validationError = $state<string | null>(null);
let isSubmitting = $state(false);
let selectedLink = $state<FeedLink | null>(null);
let isDeleting = $state(false);
let actionMessage = $state<ActionMessage | null>(null);
let isDeleteDialogOpen = $state(false);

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

// Mobile-only state
let showAddForm = $state(false);

closeOnBack(
	() => showAddForm,
	() => {
		showAddForm = false;
	},
);
closeOnBack(
	() => isDeleteDialogOpen && !isDesktop(),
	() => handleDialogOpenChange(false),
);

onMount(() => {
	void loadSubscriptions();
	void loadInflowStats();
});

const sortedLinks = $derived(
	[...feedLinks].sort((a, b) => a.url.localeCompare(b.url)),
);

function validateUrl(url: string): string | null {
	const trimmed = url.trim();
	if (!trimmed) return "Please enter the RSS URL.";

	const result = v.safeParse(feedUrlSchema, { feed_url: trimmed });
	if (!result.success) {
		return result.issues[0]?.message ?? "Invalid RSS URL.";
	}

	return null;
}

function resetForm() {
	feedUrl = "";
	validationError = null;
	showAddForm = false;
}

function handleUrlChange(event: Event) {
	const target = event.target as HTMLInputElement;
	feedUrl = target.value;
	validationError = null;
	actionMessage = null;
}

/** Everything on this page that a new or removed feed changes. */
async function reloadFeeds() {
	await Promise.all([loadFeedLinks(), loadSubscriptions(), loadInflowStats()]);
}

async function loadFeedLinks() {
	isLoadingLinks = true;
	loadingError = null;
	try {
		const links = await listFeedLinksClient();
		feedLinks = links;
	} catch (error) {
		const message =
			error instanceof Error ? error.message : "Failed to load feed links.";
		loadingError = message;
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
	} catch (err) {
		inflowError =
			err instanceof Error ? err.message : "Failed to load feed inflow stats.";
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

function getSubscriptionStatus(linkId: string): boolean {
	const sub = subscriptions?.find((s) => s.id === linkId);
	return sub?.isSubscribed ?? false;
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

async function handleToggleSubscription(linkId: string) {
	if (togglingIds.has(linkId)) return;

	togglingIds = new Set([...togglingIds, linkId]);
	actionMessage = null;
	try {
		const isCurrentlySubscribed = getSubscriptionStatus(linkId);
		if (isCurrentlySubscribed) {
			await unsubscribeClient(linkId);
			setSubscriptionStatus(linkId, false);
		} else {
			await subscribeClient(linkId);
			setSubscriptionStatus(linkId, true);
		}
		// The list on its way may have been read before this change
		if (isLoadingSubscriptions) void loadSubscriptions();
		void loadInflowStats();
	} catch (err) {
		actionMessage = {
			type: "error",
			text: reasonOf(err, "Failed to update subscription."),
		};
		await loadSubscriptions();
	} finally {
		const next = new Set(togglingIds);
		next.delete(linkId);
		togglingIds = next;
	}
}

// ConnectError.message starts with the protocol's code; rawMessage is the sentence alone.
function reasonOf(err: unknown, fallback: string): string {
	return err instanceof Error ? ConnectError.from(err).rawMessage : fallback;
}

async function handleSubmit(event: Event) {
	event.preventDefault();
	const error = validateUrl(feedUrl);
	if (error) {
		validationError = error;
		return;
	}

	isSubmitting = true;
	actionMessage = null;

	try {
		await registerRssFeedClient(feedUrl.trim());
		actionMessage = {
			type: "success",
			text: "Feed registered successfully.",
		};
		resetForm();
		await reloadFeeds();
	} catch (err) {
		actionMessage = {
			type: "error",
			text: reasonOf(err, "Failed to register feed."),
		};
	} finally {
		isSubmitting = false;
	}
}

function handleDeleteRequested(link: FeedLink) {
	selectedLink = link;
	isDeleteDialogOpen = true;
}

async function handleDeleteConfirmed() {
	if (!selectedLink) return;

	isDeleting = true;
	try {
		await deleteFeedLinkClient(selectedLink.id);
		actionMessage = {
			type: "success",
			text: "Unsubscribed. You can subscribe again from this list.",
		};
		await reloadFeeds();
	} catch (err) {
		actionMessage = {
			type: "error",
			text: reasonOf(err, "Failed to unsubscribe."),
		};
	} finally {
		isDeleting = false;
		isDeleteDialogOpen = false;
		selectedLink = null;
	}
}

function handleDialogOpenChange(open: boolean) {
	if (!open) {
		isDeleteDialogOpen = false;
		selectedLink = null;
	}
}

function handleBackToFeeds() {
	void goto("/feeds");
}

function handleBackToHome() {
	void goto("/today");
}
</script>

<svelte:head>
	<title>Settings - Alt</title>
</svelte:head>

{#snippet subscriptionsLoadError()}
	<div
		class="flex items-center justify-between gap-3 rounded-none p-3 mb-4 text-sm"
		style="
			background: var(--alt-error);
			color: white;
		"
		role="alert"
	>
		<span>Could not load subscriptions.</span>
		<button
			type="button"
			class="min-h-[44px] px-3 font-semibold underline"
			onclick={() => void loadSubscriptions()}
		>
			Retry
		</button>
	</div>
{/snippet}

{#if isDesktop()}
	<PageHeader
		title="Manage Feed Links"
		description="Add, edit, or remove RSS feed sources"
	/>

	<!-- Action Message -->
	{#if actionMessage}
		<div
			class="mb-6 rounded-none p-4 text-sm"
			role={actionMessage.type === "error" ? "alert" : undefined}
			style="
				background: {actionMessage.type === 'success'
					? 'var(--alt-success)'
					: 'var(--alt-error)'};
				color: white;
			"
		>
			<div class="flex gap-3 items-center">
				<div class="shrink-0">
					{actionMessage.type === "success" ? "✓" : "✕"}
				</div>
				<div class="flex-1">
					<span class="font-semibold">
						{actionMessage.type === "success" ? "Success" : "Error"}:
					</span>
					{actionMessage.text}
				</div>
			</div>
		</div>
	{/if}

	<!-- Health Summary Bar -->
	{#if sortedLinks.length > 0}
		<div class="mb-6">
			<HealthSummaryBar feeds={sortedLinks} />
		</div>
	{/if}

	<!-- Two Column Layout -->
	<div class="grid grid-cols-1 lg:grid-cols-2 gap-6">
		<!-- Add Feed Form Panel -->
		<div
			class="border rounded-none p-6 shadow-none"
			style="
				background: var(--surface-bg);
				border-color: var(--surface-border);
			"
		>
			<h2
				class="text-base font-semibold mb-2"
				style="color: var(--text-primary);"
			>
				Add New Feed
			</h2>
			<p class="text-sm mb-4" style="color: var(--text-muted);">
				Enter an RSS feed URL to register it with Alt. The URL will be validated
				before scheduling the fetch.
			</p>
			<form onsubmit={handleSubmit}>
				<div class="flex flex-col gap-4">
					<div>
						<Input
							type="url"
							placeholder="https://example.com/feed.xml"
							value={feedUrl}
							oninput={handleUrlChange}
							class="text-sm rounded-none"
							style="
								background: white;
								border-color: {validationError ? 'var(--alt-error)' : 'var(--surface-border)'};
							"
						/>
						{#if validationError}
							<p class="text-xs mt-2" style="color: var(--alt-error);">
								{validationError}
							</p>
						{/if}
					</div>
					<Button
						type="submit"
						class="w-full rounded-none shadow-none font-semibold text-sm"
						style="
							background: var(--alt-primary);
							color: white;
						"
						disabled={isSubmitting}
					>
						{#if isSubmitting}
							<span class="flex items-center gap-2">
								<span
									class="animate-spin h-4 w-4 border-2 border-current border-t-transparent rounded-full"
								></span>
								Registering...
							</span>
						{:else}
							<span class="flex items-center gap-2">
								<Plus class="h-4 w-4" />
								Add Feed
							</span>
						{/if}
					</Button>
				</div>
			</form>
		</div>

		<!-- Feed Links List Panel -->
		<div
			class="border rounded-none p-6 shadow-none"
			style="
				background: var(--surface-bg);
				border-color: var(--surface-border);
			"
		>
			<div class="flex items-center justify-between mb-4">
				<h2
					class="text-base font-semibold"
					style="color: var(--text-primary);"
				>
					Registered Feeds
					{#if sortedLinks.length > 0}
						<span
							class="ml-2 text-xs font-normal px-2 py-0.5 rounded-none"
							style="background: var(--surface-hover); color: var(--text-secondary);"
						>
							{sortedLinks.length}
						</span>
					{/if}
				</h2>
				<Button
					variant="ghost"
					size="icon"
					class="h-8 w-8 rounded-none shadow-none"
					aria-label="Refresh feed list"
					onclick={() => loadFeedLinks()}
					disabled={isLoadingLinks}
				>
					{#if isLoadingLinks}
						<span
							class="animate-spin h-4 w-4 border-2 border-current border-t-transparent rounded-full"
						></span>
					{:else}
						<RefreshCw class="h-4 w-4" />
					{/if}
				</Button>
			</div>

			{#if subscriptionsFailed}
				{@render subscriptionsLoadError()}
			{/if}
			{#if isLoadingLinks}
				<div class="flex items-center justify-center py-12">
					<span
						class="animate-spin h-6 w-6 border-2 border-current border-t-transparent rounded-full"
					></span>
				</div>
			{:else if loadingError}
				<div
					class="rounded-none p-3 text-sm"
					style="
						background: var(--alt-error);
						color: white;
					"
				>
					{loadingError}
				</div>
			{:else if sortedLinks.length === 0}
				<p
					class="text-sm text-center py-12"
					style="color: var(--text-muted);"
				>
					No feeds registered yet. Add your first feed using the form.
				</p>
			{:else}
				<div class="flex flex-col gap-2 max-h-[400px] overflow-y-auto">
					{#each sortedLinks as link (link.id)}
						<div
							class="flex items-center justify-between px-4 py-3 rounded-none border"
							style="
								background: white;
								border-color: var(--surface-border);
							"
						>
							<div class="flex items-center gap-2 flex-1 min-w-0 mr-3">
								<span class="shrink-0">
									<FeedHealthBadge
										status={link.healthStatus}
										lastFailureReason={link.lastFailureReason}
										consecutiveFailures={link.consecutiveFailures}
										compact
									/>
								</span>
								<p
									class="text-sm font-medium truncate"
									style="color: var(--text-primary);"
									title={link.url}
								>
									{link.url}
								</p>
							</div>
							<div class="flex items-center gap-2 shrink-0">
								{#if subscriptions}
									<button
										type="button"
										role="switch"
										aria-checked={getSubscriptionStatus(link.id)}
										aria-label={getSubscriptionStatus(link.id) ? "Unsubscribe" : "Subscribe"}
										disabled={togglingIds.has(link.id)}
										onclick={() => handleToggleSubscription(link.id)}
										class="relative inline-flex h-6 w-11 items-center rounded-full transition-colors duration-200 focus:outline-none"
										style="background: {getSubscriptionStatus(link.id) ? 'var(--alt-primary)' : 'var(--surface-border)'}; opacity: {togglingIds.has(link.id) ? '0.5' : '1'};"
									>
										<span
											class="inline-block h-4 w-4 rounded-full bg-white transition-transform duration-200 shadow-sm"
											style="transform: translateX({getSubscriptionStatus(link.id) ? '1.375rem' : '0.25rem'});"
										></span>
									</button>
								{/if}
								<Button
									variant="ghost"
									size="icon"
									class="h-8 w-8 rounded-none shadow-none"
									style="color: var(--alt-error);"
									aria-label="Unsubscribe from feed"
									onclick={() => handleDeleteRequested(link)}
								>
									<Trash2 class="h-4 w-4" />
								</Button>
							</div>
						</div>
					{/each}
				</div>
			{/if}
		</div>
	</div>

	<!-- OPML Import / Export -->
	<div class="mt-6">
		<OpmlSection
			feedCount={sortedLinks.length}
			isDesktop={isDesktop()}
			onImportComplete={reloadFeeds}
		/>
	</div>

	<!-- Feed Inflow & Daily Caps -->
	<div class="mt-6">
		<FeedInflowSection
			stats={inflowStats}
			{feedLinks}
			subscriptions={subscriptions ?? []}
			isLoading={isLoadingInflow}
			error={inflowError}
			onRetry={loadInflowStats}
			onSaveCap={handleSaveDailyCap}
			onCapCommitted={handleCapCommitted}
		/>
	</div>

	<!-- Delete Confirmation Dialog (Desktop) -->
	<Dialog.Root open={isDeleteDialogOpen} onOpenChange={handleDialogOpenChange}>
		<Dialog.Portal>
			<Dialog.Overlay />
			<Dialog.Content class="max-w-md">
				<Dialog.Header>
					<Dialog.Title>Unsubscribe from this feed?</Dialog.Title>
					<Dialog.Description>
						{#if selectedLink}
							<span class="block mt-2 font-medium break-all" style="color: var(--text-primary);">
								{selectedLink.url}
							</span>
							<span class="block mt-2">
								Its articles will no longer appear in your feeds. The source stays in this list, and you can subscribe again at any time.
							</span>
						{/if}
					</Dialog.Description>
				</Dialog.Header>
				<Dialog.Footer class="mt-4">
					<Button
						variant="outline"
						class="rounded-none shadow-none"
						onclick={() => handleDialogOpenChange(false)}
						disabled={isDeleting}
					>
						Cancel
					</Button>
					<Button
						variant="destructive"
						class="rounded-none shadow-none"
						onclick={handleDeleteConfirmed}
						disabled={isDeleting}
					>
						{#if isDeleting}
							<span class="flex items-center gap-2">
								<span
									class="animate-spin h-4 w-4 border-2 border-current border-t-transparent rounded-full"
								></span>
								Unsubscribing...
							</span>
						{:else}
							Unsubscribe
						{/if}
					</Button>
				</Dialog.Footer>
			</Dialog.Content>
		</Dialog.Portal>
	</Dialog.Root>
{:else}
	<!-- Mobile -->
	<div class="min-h-[100dvh] flex flex-col" style="background: var(--app-bg);">
		<div class="w-full max-w-xl mx-auto px-4 py-6 flex-1">
			<div class="flex flex-col gap-6">
				<!-- Header -->
				<section>
					<div class="flex items-center justify-between mb-3">
						<div class="flex items-center gap-3">
							<Button
								size="icon"
								variant="ghost"
								class="h-10 w-10 rounded-none shadow-none"
								aria-label="Back to feeds list"
								onclick={handleBackToFeeds}
							>
								<ArrowLeft class="h-4 w-4" />
							</Button>
							<div class="flex flex-col">
								<h1
									class="text-lg font-semibold"
									style="color: var(--text-primary);"
								>
									Feed Management
								</h1>
								<p class="text-xs mt-1" style="color: var(--alt-text-secondary);">
									Add or remove the RSS sources that Alt will scan for your
									tenant.
								</p>
							</div>
						</div>
						<Button
							size="icon"
							variant="ghost"
							class="h-10 w-10 rounded-none shadow-none"
							aria-label="Back to home"
							onclick={handleBackToHome}
						>
							<Home class="h-4 w-4" />
						</Button>
					</div>
				</section>

				<!-- Action Message -->
				{#if actionMessage}
					<section>
						<div
							class="rounded-none p-4 text-sm"
							role={actionMessage.type === "error" ? "alert" : undefined}
							style="
								background: {actionMessage.type === 'success'
									? 'var(--alt-success)'
									: 'var(--alt-error)'};
								color: white;
							"
						>
							<div class="flex gap-3 items-start">
								<div class="mt-0.5 shrink-0">
									{actionMessage.type === "success" ? "✓" : "✕"}
								</div>
								<div class="flex-1">
									<p class="font-semibold text-sm mb-1">
										{actionMessage.type === "success" ? "Success" : "Error"}
									</p>
									<p class="text-xs">
										{actionMessage.text}
									</p>
								</div>
							</div>
						</div>
					</section>
				{/if}

				<!-- Health Summary Bar (Mobile) -->
				{#if sortedLinks.length > 0}
					<section>
						<HealthSummaryBar feeds={sortedLinks} />
					</section>
				{/if}

				<!-- OPML Import / Export (Mobile) -->
				<section>
					<OpmlSection
						feedCount={sortedLinks.length}
						isDesktop={isDesktop()}
						onImportComplete={reloadFeeds}
					/>
				</section>

				<!-- Add Feed Button / Form -->
				<section class="space-y-3">
					{#if !showAddForm}
						<Button
							class="w-full rounded-none shadow-none min-h-[48px] font-semibold text-base transition-colors"
							style="
								background: var(--alt-primary);
								color: white;
							"
							onclick={() => (showAddForm = true)}
						>
							<div class="flex items-center justify-center gap-2">
								<Plus class="h-4 w-4" />
								<span>Add a new feed</span>
							</div>
						</Button>
					{:else}
						<div
							class="rounded-none border p-5 shadow-none"
							style="
								background: var(--surface-bg);
								border-color: var(--surface-border);
							"
						>
							<div class="flex items-center justify-between mb-4">
								<h2
									class="text-sm font-semibold"
									style="color: var(--text-primary);"
								>
									Add a new feed
								</h2>
								<Button
									variant="ghost"
									size="sm"
									class="rounded-none shadow-none"
									onclick={() => {
										resetForm();
										actionMessage = null;
									}}
								>
									Cancel
								</Button>
							</div>
							<p class="text-xs mb-4" style="color: var(--text-muted);">
								Please enter the RSS URL. Alt will validate the URL before
								scheduling the fetch.
							</p>
							<form onsubmit={handleSubmit}>
								<div class="flex flex-col gap-4">
									<Input
										type="url"
										placeholder="https://example.com/feed.xml"
										value={feedUrl}
										oninput={handleUrlChange}
										class="text-sm rounded-none"
										style="
											background: white;
											border-color: {validationError ? 'var(--alt-error)' : 'var(--surface-border)'};
										"
									/>
									{#if validationError}
										<p class="text-xs" style="color: var(--alt-error);">
											{validationError}
										</p>
									{/if}
									<Button
										type="submit"
										class="w-full rounded-none shadow-none min-h-[44px] font-semibold text-sm transition-colors"
										style="
											background: var(--alt-primary);
											color: white;
										"
										disabled={isSubmitting}
									>
										{#if isSubmitting}
											<span>Registering...</span>
										{:else}
											<span>Add feed</span>
										{/if}
									</Button>
								</div>
							</form>
						</div>
					{/if}
				</section>

				<!-- Feed Links List -->
				<section>
					<div
						class="rounded-none border p-5 shadow-none"
						style="
							background: var(--surface-bg);
							border-color: var(--surface-border);
						"
					>
						<div class="flex items-center justify-between mb-4">
							<h2
								class="text-sm font-semibold"
								style="color: var(--text-primary);"
							>
								Registered feeds
							</h2>
							<Button
								variant="ghost"
								size="icon"
								class="h-8 w-8 rounded-none shadow-none"
								aria-label="Refresh"
								onclick={() => loadFeedLinks()}
								disabled={isLoadingLinks}
							>
								{#if isLoadingLinks}
									<span
										class="animate-spin h-4 w-4 border-2 border-current border-t-transparent rounded-full"
									></span>
								{:else}
									<RefreshCw class="h-4 w-4" />
								{/if}
							</Button>
						</div>

						{#if subscriptionsFailed}
							{@render subscriptionsLoadError()}
						{/if}
						{#if isLoadingLinks}
							<div class="flex items-center justify-center py-10">
								<span
									class="animate-spin h-6 w-6 border-2 border-current border-t-transparent rounded-full"
								></span>
							</div>
						{:else if loadingError}
							<div
								class="rounded-none p-3 text-xs"
								style="
									background: var(--alt-error);
									color: white;
								"
							>
								{loadingError}
							</div>
						{:else if sortedLinks.length === 0}
							<p
								class="text-sm text-center py-6"
								style="color: var(--text-muted);"
							>
								No feeds registered yet.
							</p>
						{:else}
							<div class="flex flex-col gap-3">
								{#each sortedLinks as link (link.id)}
									<div
										class="flex items-center justify-between px-4 py-3 rounded-none border"
										style="
											background: var(--app-bg);
											border-color: var(--surface-border);
										"
									>
										<div class="flex items-center gap-2 flex-1 min-w-0 mr-3">
											<span class="shrink-0">
												<FeedHealthBadge
													status={link.healthStatus}
													lastFailureReason={link.lastFailureReason}
													consecutiveFailures={link.consecutiveFailures}
													compact
												/>
											</span>
											<p
												class="text-sm font-medium truncate"
												style="color: var(--text-primary);"
											>
												{link.url}
											</p>
										</div>
										<div class="flex items-center gap-2 shrink-0">
											{#if subscriptions}
												<button
													type="button"
													role="switch"
													aria-checked={getSubscriptionStatus(link.id)}
													aria-label={getSubscriptionStatus(link.id) ? "Unsubscribe" : "Subscribe"}
													disabled={togglingIds.has(link.id)}
													onclick={() => handleToggleSubscription(link.id)}
													class="relative inline-flex h-6 w-11 items-center rounded-full transition-colors duration-200 focus:outline-none"
													style="background: {getSubscriptionStatus(link.id) ? 'var(--alt-primary)' : 'var(--surface-border)'}; opacity: {togglingIds.has(link.id) ? '0.5' : '1'};"
												>
													<span
														class="inline-block h-4 w-4 rounded-full bg-white transition-transform duration-200 shadow-sm"
														style="transform: translateX({getSubscriptionStatus(link.id) ? '1.375rem' : '0.25rem'});"
													></span>
												</button>
											{/if}
											<Button
												variant="ghost"
												size="icon"
												class="h-9 w-9 rounded-none shadow-none text-[var(--alt-error)]"
												aria-label="Unsubscribe from feed"
												onclick={() => handleDeleteRequested(link)}
											>
												<Trash2 class="h-4 w-4" />
											</Button>
										</div>
									</div>
								{/each}
							</div>
						{/if}
					</div>
				</section>

				<!-- Feed Inflow & Daily Caps -->
				<FeedInflowSection
					stats={inflowStats}
					{feedLinks}
					subscriptions={subscriptions ?? []}
					isLoading={isLoadingInflow}
					error={inflowError}
					onRetry={loadInflowStats}
					onSaveCap={handleSaveDailyCap}
					onCapCommitted={handleCapCommitted}
				/>
			</div>
		</div>

		<!-- Delete Confirmation Dialog (Mobile overlay) -->
		{#if isDeleteDialogOpen && selectedLink}
			<div
				class="fixed inset-0 z-[1000] flex items-center justify-center px-4"
				style="
					background: rgba(0, 0, 0, 0.6);
					backdrop-filter: blur(8px);
				"
			>
				<div
					class="w-full max-w-sm rounded-none border p-5 space-y-4 shadow-none"
					style="
						background: var(--surface-bg);
						border-color: var(--surface-border);
					"
				>
					<h2 class="text-base font-semibold" style="color: var(--text-primary);">
						Unsubscribe from this feed?
					</h2>
					<p class="text-sm" style="color: var(--text-primary);">
						<strong>{selectedLink.url}</strong>
						<br />
						Its articles will no longer appear in your feeds. The source stays in this list,
						and you can subscribe again at any time.
					</p>
					<div class="flex justify-end gap-3 pt-2">
						<Button
							variant="outline"
							size="sm"
							class="rounded-none shadow-none"
							onclick={() => handleDialogOpenChange(false)}
						>
							Cancel
						</Button>
						<Button
							variant="destructive"
							size="sm"
							class="rounded-none shadow-none"
							onclick={handleDeleteConfirmed}
							disabled={isDeleting}
						>
							{#if isDeleting}
								Unsubscribing...
							{:else}
								Unsubscribe
							{/if}
						</Button>
					</div>
				</div>
			</div>
		{/if}
	</div>
{/if}
