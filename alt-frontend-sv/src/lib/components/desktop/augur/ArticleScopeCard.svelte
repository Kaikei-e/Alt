<script lang="ts">
import FileText from "@lucide/svelte/icons/file-text";
import { langOf } from "#lib/ui/format.js";
import { articleThumbnailResolver } from "#lib/utils/articleThumbnail.js";
import { createProxyImage } from "#lib/utils/proxyImage.svelte.js";

interface Props {
	/** The article's own title, never the message envelope it arrived in. */
	title: string;
	articleId?: string | null;
	/** The source URL, when the caller holds one. Saves a lookup. */
	sourceUrl?: string | null;
	tags?: string[];
}

const {
	title,
	articleId = null,
	sourceUrl = null,
	tags = [],
}: Props = $props();

let thumbnailContainer = $state<HTMLElement | null>(null);

// The thumbnail is fetched because this card is on screen, so an article whose
// stored image has aged out still shows one. Without an id there is nothing to
// resolve and the card settles on its icon.
const thumbnail = createProxyImage({
	url: () => null,
	container: () => thumbnailContainer,
	// `articleThumbnailResolver` still answers `string | null`, so a transport
	// failure and "this article has no thumbnail" both arrive as null and both
	// settle the card on its icon — the same collapse `ogImageResolver` was
	// given three outcomes to end. Mapped, not fixed, here: this card is not
	// the surface under change, and widening the retry policy of the augur
	// thumbnails on the way past is not this diff's to decide.
	resolve: async () => {
		const url = articleId
			? await articleThumbnailResolver().resolve(articleId, sourceUrl)
			: null;
		return url
			? { status: "resolved" as const, url }
			: { status: "absent" as const };
	},
});
</script>

<div data-testid="article-scope-card" class="scope">
	<div bind:this={thumbnailContainer} class="scope__image">
		{#if thumbnail.state === "loaded" && thumbnail.src}
			<img data-testid="article-scope-thumbnail" src={thumbnail.src} alt="" />
		{:else if thumbnail.state === "loading"}
			<div data-testid="article-scope-thumbnail-loading" class="scope__pending"></div>
		{:else}
			<FileText size={20} strokeWidth={1.8} aria-hidden="true" />
		{/if}
	</div>

	<div class="scope__text">
		<p class="t-meta slate">About this article</p>
		<p class="t-row scope__title" lang={langOf(title)}>{title}</p>
		{#if tags.length > 0}
			<p class="t-meta slate">{tags.join(" · ")}</p>
		{/if}
	</div>
</div>

<style>
	.scope {
		display: flex;
		align-items: flex-start;
		gap: var(--space-3);
		padding-bottom: var(--space-3);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.scope__image {
		display: flex;
		flex: none;
		align-items: center;
		justify-content: center;
		width: var(--space-16);
		height: var(--space-16);
		overflow: hidden;
		background: var(--surface-2);
		color: var(--alt-slate);
	}

	.scope__image > img {
		width: 100%;
		height: 100%;
		object-fit: cover;
	}

	.scope__text {
		min-width: 0;
	}

	.scope__title {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
	}
</style>
