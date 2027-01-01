<script lang="ts">
import type { TakeawayView } from "#lib/connect/reading.js";
import { buildArticleAugurHref } from "#lib/reading/curation-helpers.js";
import Button from "#lib/ui/Button.svelte";
import { formatSaved, langOf } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";

type Props = {
	/** `null` until the list has arrived. */
	questions: TakeawayView[] | null;
	failed?: boolean;
	/** True when there are older takeaways than the ones looked through. */
	more?: boolean;
	onretry?: () => void;
};

const { questions, failed = false, more = false, onretry }: Props = $props();

const SHOWN = 3;

// `takeaway` lets the conversation offer to resolve the question it was opened from.
function askHref(item: TakeawayView): string {
	const href = buildArticleAugurHref({
		question: item.note || item.excerpt,
		articleTitle: item.articleTitle,
		articleId: item.articleId,
	});
	const rest = new URLSearchParams({ takeaway: item.annotationId });
	if (item.themeIds[0]) rest.set("themeId", item.themeIds[0]);
	return [href, rest].join("&");
}
</script>

<Section title="Your open questions">
	{#if failed}
		<StateBlock state="error" title="Could not load your questions." {onretry} />
	{:else if questions === null}
		<StateBlock state="loading" label="Loading your questions" />
	{:else if questions.length === 0}
		<p class="t-body slate none">
			<b>No open questions.</b> Questions you save while reading wait here.
		</p>
	{:else}
		<ul>
			{#each questions.slice(0, SHOWN) as item (item.annotationId)}
				{@const text = item.note || item.excerpt}
				<li>
					<a href={askHref(item)}>
						<span class="t-note" lang={langOf(text)}>{text}</span>
						{#if item.createdAt}
							<span class="t-meta slate">Saved{formatSaved(item.createdAt).slice(5)}</span>
						{/if}
					</a>
				</li>
			{/each}
		</ul>
		{#if more || questions.length > SHOWN}
			<Button variant="quiet" href="/knowledge/takeaways">All takeaways</Button>
		{/if}
	{/if}
</Section>

<style>
	.none {
		padding: var(--space-4) 0;
	}

	li {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	li:last-child {
		border-bottom: 0;
	}

	a {
		display: block;
		padding: var(--space-4) 0;
		text-decoration: none;
	}

	a:active {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		a:hover {
			background: var(--surface-2);
		}
	}

	a > span {
		display: block;
	}

	.t-note {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 3;
		-webkit-line-clamp: 3;
		-webkit-box-orient: vertical;
	}
</style>
