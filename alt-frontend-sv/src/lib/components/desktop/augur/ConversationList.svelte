<script lang="ts">
import { tick } from "svelte";
import type { AugurConversationSummary } from "#lib/connect/index.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { previewText } from "#lib/reading/preview-text.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import Confirm from "#lib/ui/Confirm.svelte";
import { formatDate, langOf, pluralize } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { formatAugurConversationLabel } from "#lib/utils/augur-entry.js";

type Props = {
	conversations: AugurConversationSummary[];
	isLoading: boolean;
	errorMessage: string;
	hasMore: boolean;
	onOpen: (id: string) => void;
	onDelete: (id: string) => Promise<void> | void;
	onLoadMore: () => Promise<void> | void;
	onRetry: () => Promise<void> | void;
	onStartNew: () => void;
};

let {
	conversations,
	isLoading,
	errorMessage,
	hasMore,
	onOpen,
	onDelete,
	onLoadMore,
	onRetry,
	onStartNew,
}: Props = $props();

const presses = createPressHold();

let confirmingId = $state<string | null>(null);
let failedId = $state<string | null>(null);
let pageEl = $state<HTMLElement | null>(null);
let startEl = $state<HTMLElement | null>(null);

// The server gives no total, so there is one to show only when every page is here.
const total = $derived(
	!hasMore && !isLoading && !errorMessage ? conversations.length : 0,
);

function labelOf(conv: AugurConversationSummary): string {
	return formatAugurConversationLabel(conv.title) || "Untitled chat";
}

function askToDelete(id: string) {
	// Closing another row's question pulls this one up, Delete and all, under the finger.
	if (confirmingId) presses.start();
	confirmingId = id;
	failedId = null;
}

async function loadMore() {
	const before = conversations.length;
	await onLoadMore();
	await tick();
	// The last page takes the button away, and the focus with it.
	if (hasMore || document.activeElement !== document.body) return;
	const titles = pageEl?.querySelectorAll<HTMLElement>(".open");
	(titles?.[Math.min(before, titles.length - 1)] ?? startEl)?.focus();
}

async function confirmDelete(id: string) {
	if (presses.held()) return;
	const index = conversations.findIndex((c) => c.id === id);
	confirmingId = null;
	const failed = Promise.resolve(onDelete(id)).then(
		() => false,
		() => true,
	);
	await tick();
	const titles = pageEl?.querySelectorAll<HTMLElement>(".open");
	(titles?.[Math.min(index, titles.length - 1)] ?? startEl)?.focus();
	if (await failed) failedId = id;
}
</script>

<div class="a-page" bind:this={pageEl}>
	<BackHeader label="Ask Augur" href="/augur">
		{#snippet aside()}
			{#if total > 0}
				<span class="t-meta slate">{pluralize(total, "conversation")}</span>
			{/if}
		{/snippet}
	</BackHeader>
	<ScreenHeader title="History">
		{#snippet action()}
			<Button variant="quiet" bind:element={startEl} onclick={onStartNew}>New question</Button>
		{/snippet}
	</ScreenHeader>

	{#if conversations.length === 0 && errorMessage && !hasMore}
		<StateBlock state="error" title="Could not load your history." onretry={() => void onRetry()}>
			{#snippet actions()}
				<details>
					<summary>Details</summary>
					<p class="t-meta slate">{errorMessage}</p>
				</details>
			{/snippet}
		</StateBlock>
	{:else if conversations.length === 0 && isLoading && !hasMore}
		<StateBlock state="loading" label="Loading your history" />
	{:else if conversations.length === 0 && !hasMore}
		<StateBlock
			state="empty"
			title="No conversations yet."
			text="Questions you ask Augur are kept here, so you can pick a thread up again."
		>
			{#snippet actions()}
				<Button onclick={onStartNew}>Ask Augur</Button>
			{/snippet}
		</StateBlock>
	{:else}
		<ul>
			{#each conversations as conv (conv.id)}
				{@const title = labelOf(conv)}
				{@const preview = formatAugurConversationLabel(previewText(conv.lastMessagePreview ?? ""))}
				<li>
					<button type="button" class="open" onclick={() => onOpen(conv.id)}>
						<span class="t-note title" lang={langOf(title)}>{title}</span>
						{#if preview}
							<span class="t-body preview" lang={langOf(preview)}>{preview}</span>
						{/if}
					</button>
					{#if confirmingId === conv.id}
						<Confirm
							title="Delete this conversation?"
							text={`${pluralize(conv.messageCount, "message")} will be gone for good.`}
							confirmLabel="Delete conversation"
							returnTo={() => pageEl?.querySelector<HTMLElement>(`[data-delete-for="${conv.id}"]`)}
							onconfirm={() => void confirmDelete(conv.id)}
							oncancel={() => (confirmingId = null)}
						/>
					{:else}
						<div class="foot">
							<span class="t-meta slate">
								{[formatDate(conv.lastActivityAt ?? conv.createdAt), pluralize(conv.messageCount, "message")]
									.filter(Boolean)
									.join(" · ")}
							</span>
							<Button
								variant="quiet"
								aria-label={`Delete conversation: ${title}`}
								data-delete-for={conv.id}
								onclick={() => askToDelete(conv.id)}
							>
								Delete
							</Button>
						</div>
					{/if}
					{#if failedId === conv.id}
						<Notice tone="bad">Could not delete this conversation. It is still here.</Notice>
					{/if}
				</li>
			{/each}
		</ul>

		{#if errorMessage}
			<Notice tone="bad">Could not load more conversations. What is shown is still here.</Notice>
		{/if}
		{#if hasMore}
			<div class="more">
				<Button variant="secondary" busy={isLoading} busyLabel="Loading…" onclick={() => void loadMore()}>
					Load more
				</Button>
			</div>
		{/if}
	{/if}
</div>

<style>
	li {
		padding: var(--space-4) 0 var(--space-2);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	li:last-child {
		border-bottom: 0;
	}

	.open {
		display: grid;
		width: 100%;
		min-height: var(--target-min);
		align-content: center;
		gap: var(--space-1);
		text-align: left;
		cursor: pointer;
	}

	.open:active {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		.open:hover {
			background: var(--surface-2);
		}
	}

	.title,
	.preview {
		display: -webkit-box;
		overflow: hidden;
		overflow-wrap: anywhere;
		-webkit-box-orient: vertical;
	}

	.title {
		line-clamp: 3;
		-webkit-line-clamp: 3;
	}

	.preview {
		line-clamp: 2;
		-webkit-line-clamp: 2;
	}

	.foot {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
	}

	li > :global(.a-confirm) {
		margin: var(--space-3) 0;
	}

	summary {
		min-height: var(--target-min);
		cursor: pointer;
	}

	.more {
		display: flex;
		justify-content: center;
		margin-top: var(--space-5);
	}
</style>
