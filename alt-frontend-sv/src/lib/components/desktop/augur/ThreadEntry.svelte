<script lang="ts">
import type { Snippet } from "svelte";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import SourceList from "#lib/ui/SourceList.svelte";
import { parseAugurUserMessage } from "#lib/utils/augur-entry.js";
import { splitSettledBlocks } from "#lib/utils/markdownStream.js";
import { parseMarkdown } from "#lib/utils/simpleMarkdown.js";
import ArticleScopeCard from "./ArticleScopeCard.svelte";
import { type Citation, groupSources, linkCitations } from "./sources";

type Props = {
	message: string;
	role: "user" | "assistant";
	timestamp?: string;
	citations?: Citation[];
	index?: number;
	/** True while this turn's answer is still being streamed/revealed. */
	streaming?: boolean;
	/** On a desktop the rail beside the thread lists these, not the turn itself. */
	sourcesInRail?: boolean;
	/** 1 where no screen name stands above the question. */
	headingLevel?: 1 | 2;
	canPromoteToTheme?: boolean;
	isPromotedToTheme?: boolean;
	isPromotingToTheme?: boolean;
	onPromoteToTheme?: () => void;
	/** What became of the answer, said right under it. */
	after?: Snippet;
	/** What else can be done with this answer. */
	actions?: Snippet;
};

let {
	message,
	role,
	citations,
	index = 0,
	streaming = false,
	sourcesInRail = false,
	headingLevel = 2,
	canPromoteToTheme = false,
	isPromotedToTheme = false,
	isPromotingToTheme = false,
	onPromoteToTheme,
	after,
	actions,
}: Props = $props();

let isUser = $derived(role === "user");
const prefix = $derived(`turn-${index}`);
const grouped = $derived(groupSources(citations ?? []));

// While streaming, the finished blocks and the block being written render as
// two adjacent {@html} islands: the settled string keeps its value from frame
// to frame, so Svelte leaves that DOM alone and only the tail is re-parsed.
// Once the turn completes the whole message is one island again — with
// `streaming` false the output is byte-for-byte what it was before the split
// existed, which is what stored conversations render through.
let parts = $derived(
	streaming ? splitSettledBlocks(message) : { settled: message, tail: "" },
);

// The article id rides inside the message text because rag-orchestrator scopes
// retrieval on it. It is addressed to the backend, not to the reader, so the
// turn is shown as the article it was about plus the question that was asked.
let asked = $derived(isUser ? parseAugurUserMessage(message) : null);

// A question handed a passage to go on arrives with it in front; the passage is not the question.
const passage = $derived(
	/^Context:\n([\s\S]*)\n\nQuestion:\n([\s\S]*)$/.exec(asked?.question ?? ""),
);
const question = $derived(passage?.[2] ?? asked?.question ?? "");

function html(text: string): string {
	return linkCitations(parseMarkdown(text), grouped.numberOf, prefix);
}

// Following the hash would add a history entry and move Back off the conversation.
function citeLinks(node: HTMLElement) {
	const open = (event: MouseEvent) => {
		const link = (event.target as Element).closest<HTMLElement>("a[data-cite]");
		if (!link) return;
		event.preventDefault();
		const list = sourcesInRail && isDesktop() ? "rail" : prefix;
		const row = document.getElementById(`${list}-${link.dataset.cite}`);
		if (!row) return;
		row.scrollIntoView({ block: "nearest" });
		row.tabIndex = -1;
		(row.querySelector<HTMLElement>("a") ?? row).focus();
	};
	node.addEventListener("click", open);
	return () => node.removeEventListener("click", open);
}
</script>

<article
	class="thread-entry"
	data-role={role}
	aria-label={isUser ? "Your question" : "Augur's answer"}
>
	{#if isUser && asked}
		{#if asked.articleTitle}
			<div class="entry-scope">
				<ArticleScopeCard title={asked.articleTitle} articleId={asked.articleId} />
			</div>
		{/if}
		<svelte:element
			this={`h${headingLevel}`}
			class={["entry-question", question.length > 120 ? "t-note" : "t-title"]}
			lang={langOf(question)}
		>
			{question}
		</svelte:element>
		{#if passage?.[1]}
			<p class="entry-passage t-meta slate" lang={langOf(passage[1])}>{passage[1]}</p>
		{/if}
	{:else}
		<div
			class="entry-prose t-body"
			lang={langOf(message)}
			aria-busy={streaming || undefined}
			{@attach citeLinks}
		>
			{@html html(parts.settled)}{#if parts.tail}{@html html(parts.tail)}{/if}
		</div>
		{@render after?.()}
		<!-- Until it is finished these are only what was searched, and would push the answer off a phone. -->
		{#if !streaming && grouped.sources.length > 0}
			<div class={["entry-sources", sourcesInRail && "is-railed"]}>
				<h3 class="t-section">Sources</h3>
				<SourceList sources={grouped.sources} idPrefix={prefix} />
			</div>
		{/if}
		<div class="entry-acts">
			{#if !streaming && canPromoteToTheme && onPromoteToTheme}
				<Button
					variant="quiet"
					data-testid="augur-promote-to-theme"
					disabled={isPromotedToTheme || isPromotingToTheme}
					onclick={onPromoteToTheme}
				>
					{#if isPromotedToTheme}
						Saved to theme
					{:else if isPromotingToTheme}
						Saving…
					{:else}
						Save insight to theme
					{/if}
				</Button>
			{/if}
			{@render actions?.()}
		</div>
	{/if}
</article>

<style>
	.thread-entry {
		padding-top: var(--space-4);
		max-width: var(--measure);
	}

	.entry-scope {
		margin-bottom: var(--space-3);
	}

	/* The reader's own words: bold, and not the serif that marks an article's. */
	.entry-question {
		font-family: var(--font-body);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}

	.entry-passage {
		margin-top: var(--space-2);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 4;
		-webkit-line-clamp: 4;
		-webkit-box-orient: vertical;
	}

	.entry-prose {
		overflow-wrap: anywhere;
	}
	.entry-prose :global(:is(h1, h2, h3)) {
		margin: var(--space-5) 0 var(--space-2);
		font-size: var(--text-body);
		line-height: var(--text-body--line-height);
		font-weight: 700;
	}
	.entry-prose :global(p) {
		margin: 0 0 var(--space-3);
		line-height: var(--text-body--line-height);
	}
	.entry-prose :global(:is(ul, ol)) {
		margin: 0 0 var(--space-3);
		padding-left: var(--space-5);
	}
	.entry-prose :global(ul) {
		list-style-type: disc;
	}
	.entry-prose :global(ol) {
		list-style-type: decimal;
	}
	.entry-prose :global(li) {
		margin-bottom: var(--space-1);
	}
	.entry-prose :global(blockquote) {
		margin: var(--space-3) 0;
		padding-left: var(--space-3);
		border-left: var(--rule-row) solid var(--alt-charcoal);
		color: var(--alt-slate);
		font-style: normal;
		opacity: 1;
	}
	.entry-prose :global(hr) {
		margin: var(--space-5) 0;
		border: 0;
		border-top: var(--rule-row) solid var(--surface-border);
	}
	.entry-prose :global(pre) {
		margin: var(--space-3) 0;
		padding: var(--space-3);
		overflow-x: auto;
		background: var(--surface-2);
		font-size: var(--text-code);
		line-height: var(--text-code--line-height);
	}
	.entry-prose :global(code) {
		font-family: var(--font-mono);
		font-size: var(--text-code);
	}
	/* The settled/tail seam must be invisible: the last block of either island
	   carries no trailing margin of its own. */
	.entry-prose > :global(:last-child) {
		margin-bottom: 0;
	}

	.entry-acts {
		display: flex;
		flex-wrap: wrap;
		column-gap: var(--space-5);
	}

	.entry-sources {
		margin-top: var(--space-5);
	}

	@media (width >= 64rem) {
		.entry-sources.is-railed {
			display: none;
		}
	}
</style>
