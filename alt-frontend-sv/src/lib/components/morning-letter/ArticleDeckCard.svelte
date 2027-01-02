<script lang="ts">
import type { MorningLetterBulletEnrichment } from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import { sanitizeHrefUrl, sanitizeRelativePath } from "#lib/utils/urlSafety.js";

type Props = {
	enrichment: MorningLetterBulletEnrichment;
};

let { enrichment }: Props = $props();

const title = $derived(enrichment.articleTitle || "Untitled article");
const altHref = $derived(sanitizeRelativePath(enrichment.articleAltHref));
const safeChatHref = $derived(sanitizeRelativePath(enrichment.chatHref));
const safeArticleUrl = $derived(sanitizeHrefUrl(enrichment.articleUrl));
const tags = $derived(
	[
		...enrichment.tags.slice(0, 4),
		enrichment.tags.length > 4 && `+${enrichment.tags.length - 4}`,
	]
		.filter(Boolean)
		.join(", "),
);
</script>

<article data-role="article-deck-card">
	{#if enrichment.feedTitle}
		<p class="t-meta slate" lang={langOf(enrichment.feedTitle)}>{enrichment.feedTitle}</p>
	{/if}
	{#if altHref}
		<a class="t-row title" href={altHref} lang={langOf(title)} data-role="deck-title-link">{title}</a>
	{:else}
		<p class="t-row" lang={langOf(title)}>{title}</p>
	{/if}

	{#if enrichment.summaryExcerpt}
		<p class="t-body excerpt" lang={langOf(enrichment.summaryExcerpt)}>{enrichment.summaryExcerpt}</p>
	{/if}
	{#if tags}
		<p class="t-meta slate" data-role="deck-tags">Tags: {tags}</p>
	{/if}

	{#if enrichment.relatedArticles.length > 0}
		<div data-role="deck-related">
			<p class="t-meta slate">Nearby</p>
			<ul>
				{#each enrichment.relatedArticles as rel (rel.articleId)}
					{@const safeRelHref = sanitizeRelativePath(rel.articleAltHref)}
					<li class="t-ui" lang={langOf(rel.title)}>
						{#if safeRelHref}
							<a class="title" href={safeRelHref}>{rel.title}</a>
						{:else}
							<span>{rel.title}</span>
						{/if}
					</li>
				{/each}
			</ul>
		</div>
	{/if}

	<div class="a-acts">
		{#if safeChatHref}
			<Button variant="quiet" href={safeChatHref} data-role="deck-chat-cta">Ask Augur</Button>
		{/if}
		{#if safeArticleUrl}
			<Button variant="quiet" href={safeArticleUrl} target="_blank" rel="noopener">Original</Button>
		{/if}
	</div>
</article>

<style>
	article {
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}
	article > * + * {
		margin-top: var(--space-2);
	}
	.excerpt {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
	}
	.title {
		display: inline-block;
		min-height: var(--target-min);
		text-underline-offset: 4px;
		text-decoration: underline;
	}
</style>
