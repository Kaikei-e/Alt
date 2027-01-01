<script lang="ts">
import Button from "#lib/ui/Button.svelte";
import { pluralize } from "#lib/ui/format.js";

interface Props {
	tagCount: number;
	totalArticles: number;
	autoRotate: boolean;
	reducedMotion: boolean;
	onToggleRotate: () => void;
	onResetView: () => void;
}

let {
	tagCount,
	totalArticles,
	autoRotate,
	reducedMotion,
	onToggleRotate,
	onResetView,
}: Props = $props();
</script>

<header class="a-screen">
	<h1 class="t-screen" tabindex="-1">Tag Verse</h1>
	<div class="tools">
		<p class="t-meta slate">
			{pluralize(tagCount, "tag")} · {pluralize(totalArticles, "article")}
		</p>
		<span class="rotate">
			<Button
				variant="quiet"
				aria-pressed={reducedMotion ? false : autoRotate}
				disabled={reducedMotion}
				title={reducedMotion
					? "Auto-rotation is disabled because reduced motion is enabled"
					: undefined}
				onclick={onToggleRotate}
			>
				Rotate
			</Button>
		</span>
		<Button variant="quiet" onclick={onResetView}>Reset view</Button>
	</div>
</header>

<style>
	.tools {
		display: flex;
		align-items: center;
		gap: var(--space-5);
	}

	.rotate :global([aria-pressed="true"]) {
		background: var(--surface-2);
	}
</style>
