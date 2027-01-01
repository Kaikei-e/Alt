<script lang="ts">
import type { MorningLetterBulletEnrichment } from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import Section from "#lib/ui/Section.svelte";
import SourceList from "#lib/ui/SourceList.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { sanitizeRelativePath } from "#lib/utils/urlSafety.js";

type Props = {
	/** The sources whose article has a title, in the order they are numbered. */
	named: MorningLetterBulletEnrichment[];
	unnamedCount: number;
	loading: boolean;
	error: boolean;
	onretry?: () => void;
	idPrefix: string;
};

let { named, unnamedCount, loading, error, onretry, idPrefix }: Props =
	$props();

let heading = $state<HTMLElement | null>(null);
// Once asked for again the section stays, or the focus in it would be lost.
let retried = $state(false);

const sources = $derived(
	named.map((article) => ({
		title: article.articleTitle,
		detail: article.feedTitle,
		href: sanitizeRelativePath(article.articleAltHref) ?? undefined,
	})),
);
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
				<SourceList {sources} {idPrefix} />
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
