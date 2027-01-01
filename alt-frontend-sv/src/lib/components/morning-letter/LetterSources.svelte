<script lang="ts">
import type { MorningLetterBulletEnrichment } from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import { langOf } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { sanitizeRelativePath } from "#lib/utils/urlSafety.js";

type Props = {
	/** The sources whose article has a title. */
	named: MorningLetterBulletEnrichment[];
	unnamedCount: number;
	loading: boolean;
	error: boolean;
	onretry?: () => void;
};

let { named, unnamedCount, loading, error, onretry }: Props = $props();

let heading = $state<HTMLElement | null>(null);
// Once asked for again the section stays, or the focus in it would be lost.
let retried = $state(false);

const rest = $derived(
	named.length > 0
		? `and ${unnamedCount} more`
		: `${unnamedCount} ${unnamedCount === 1 ? "article" : "articles"}`,
);
</script>

{#if loading || error || retried || named.length + unnamedCount > 0}
	<Section title="Sources" bind:heading>
		{#snippet action()}
			{#if !loading && unnamedCount > 0 && named.length > 0}
				<span class="t-meta slate">{rest}</span>
			{/if}
		{/snippet}
		{#if loading}
			<StateBlock state="loading" label="Loading sources" />
		{:else}
			{#if named.length > 0}
				{#each named as article (article.articleId)}
					{@const href = sanitizeRelativePath(article.articleAltHref)}
					{#if href}
						<ArticleRow title={article.articleTitle} source={article.feedTitle} {href} />
					{:else}
						<div class="a-row">
							<span class="a-row__main">
								<span class="t-row" lang={langOf(article.articleTitle)}>{article.articleTitle}</span>
								{#if article.feedTitle}<span class="t-meta slate">{article.feedTitle}</span>{/if}
							</span>
						</div>
					{/if}
				{/each}
			{:else if unnamedCount > 0}
				<p class="t-meta slate">{rest}</p>
			{:else if !error}
				<p class="t-meta slate">This letter names no sources.</p>
			{/if}
			{#if error}
				<StateBlock
					state="error"
					title="Could not load sources."
					onretry={() => {
						retried = true;
						heading?.focus();
						onretry?.();
					}}
				/>
			{/if}
		{/if}
	</Section>
{/if}
