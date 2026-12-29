<script lang="ts">
interface Props {
	message?: string;
	onRetry: () => void;
}

const { message = "Could not load more.", onRetry }: Props = $props();
</script>

<div class="load-failed" role="alert">
	<p class="load-failed-message">{message}</p>
	<button type="button" class="load-failed-retry" onclick={onRetry}>Retry</button>
</div>

<style>
	.load-failed {
		margin: 1rem 0;
		padding: 0.25rem 0 0.25rem 0.75rem;
		border-left: 3px solid var(--alt-terracotta);
		font-family: var(--font-body);
		font-size: 0.85rem;
		color: var(--alt-terracotta);
	}

	.load-failed-message {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.load-failed-retry {
		margin-top: 0.75rem;
		min-width: 44px;
		min-height: 44px;
		padding: 0.4rem 1rem;
		border: 1.5px solid var(--alt-charcoal);
		background: transparent;
		font-family: var(--font-body);
		font-size: 0.75rem;
		font-weight: 600;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--alt-charcoal);
		cursor: pointer;
	}

	.load-failed-retry:active {
		background: var(--alt-charcoal);
		color: var(--surface-bg);
	}
</style>
