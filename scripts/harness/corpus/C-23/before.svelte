<script lang="ts">
import ArticleEditorialRail from "#lib/reader/ArticleEditorialRail.svelte";
</script>

<div class="article-layout">
	<article class="article-body"></article>
	<ArticleEditorialRail />
</div>

<style>
	@media (min-width: 1024px) {
		.article-layout {
			display: grid;
			grid-template-columns: minmax(0, 1fr) 22rem;
		}
	}
</style>
