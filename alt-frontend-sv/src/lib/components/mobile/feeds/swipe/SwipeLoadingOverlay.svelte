<script lang="ts">
interface Props {
	isVisible: boolean;
}

const { isVisible }: Props = $props();
</script>

{#if isVisible}
	<div class="overlay" data-testid="swipe-progress-indicator">
		<p class="a-wait t-meta" role="status"><i></i><span>Loading more…</span></p>
	</div>
{/if}

<style>
	.overlay {
		position: absolute;
		left: var(--space-5);
		right: var(--space-5);
		bottom: 0;
		display: flex;
		justify-content: center;
		padding: var(--space-2);
		background: var(--surface-bg);
		border: var(--rule-row) solid var(--surface-border);
		pointer-events: none;
		z-index: 10;
	}
</style>
