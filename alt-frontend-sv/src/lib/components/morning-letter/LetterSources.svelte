<script lang="ts">
import type {
	MorningLetterBulletEnrichment,
	MorningLetterSourceProto,
} from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import { sanitizeRelativePath } from "#lib/utils/urlSafety.js";

type Props = {
	sources: MorningLetterSourceProto[];
	enrichments: MorningLetterBulletEnrichment[];
	loading: boolean;
};

let { sources, enrichments, loading }: Props = $props();

const sourceIds = $derived([...new Set(sources.map((s) => s.articleId))]);
const articleById = $derived(new Map(enrichments.map((e) => [e.articleId, e])));
const named = $derived(
	sourceIds.flatMap((id) => {
		const article = articleById.get(id);
		return article?.articleTitle ? [article] : [];
	}),
);
const unnamedCount = $derived(sourceIds.length - named.length);
</script>

{#if loading}
	<div class="sources-loading">
		<div class="loading-pulse"></div>
		<span class="loading-text">Loading sources&hellip;</span>
	</div>
{:else if sourceIds.length > 0}
	<section class="letter-sources" aria-label="Sources">
		<h2 class="sources-heading">Sources</h2>
		<ul class="sources-list">
			{#each named as article (article.articleId)}
				{@const href = sanitizeRelativePath(article.articleAltHref)}
				<li class="source-item">
					{#if href}
						<a class="source-title" {href}>{article.articleTitle}</a>
					{:else}
						<span class="source-title">{article.articleTitle}</span>
					{/if}
					{#if article.feedTitle}
						<span class="source-feed">{article.feedTitle}</span>
					{/if}
				</li>
			{/each}
		</ul>
		{#if unnamedCount > 0}
			<p class="source-count">
				{named.length > 0 ? "and " : ""}{unnamedCount}
				{named.length > 0 ? "more " : ""}{unnamedCount === 1 ? "article" : "articles"}
			</p>
		{/if}
	</section>
{/if}

<style>
	.letter-sources {
		margin-top: 0.5rem;
		padding-top: 0.75rem;
		border-top: 1px solid var(--surface-border, #c8c8c8);
	}

	.sources-heading {
		font-family: var(--font-body, "Source Sans 3", sans-serif);
		font-size: 0.65rem;
		font-weight: 700;
		letter-spacing: 0.12em;
		text-transform: uppercase;
		color: var(--alt-ash, #999);
		margin: 0 0 0.3rem;
	}

	.sources-list {
		list-style: none;
		padding: 0;
		margin: 0;
	}

	.source-item {
		padding: 0.35rem 0;
		font-family: var(--font-body, "Source Sans 3", sans-serif);
		font-size: 0.85rem;
		line-height: 1.4;
	}

	.source-title {
		color: var(--alt-charcoal, #1a1a1a);
		overflow-wrap: anywhere;
	}

	a.source-title {
		text-decoration: underline;
		text-underline-offset: 2px;
	}

	.source-feed,
	.source-count {
		font-family: var(--font-mono, "IBM Plex Mono", monospace);
		font-size: 0.65rem;
		color: var(--alt-slate, #555);
	}

	.source-feed {
		margin-left: 0.4rem;
	}

	.source-count {
		margin: 0.35rem 0 0;
	}

	.sources-loading {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		margin-top: 0.5rem;
	}

	.loading-pulse {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--alt-ash, #999);
		animation: pulse 1.2s ease-in-out infinite;
	}

	.loading-text {
		font-family: var(--font-body, "Source Sans 3", sans-serif);
		font-size: 0.75rem;
		font-style: italic;
		color: var(--alt-ash, #999);
	}

	@keyframes pulse {
		0%, 100% { opacity: 0.3; }
		50% { opacity: 1; }
	}

	@media (prefers-reduced-motion: reduce) {
		.loading-pulse { animation: none; opacity: 0.6; }
	}
</style>
