<script lang="ts">
import type { Snippet } from "svelte";

let {
	title,
	description = "",
	actions,
}: {
	title: string;
	description?: string;
	actions?: Snippet;
} = $props();
</script>

<header class="header">
	<div>
		<h1 class="t-screen">{title}</h1>
		{#if description}
			<p class="t-meta slate">{description}</p>
		{/if}
	</div>
	{#if actions}
		<div class="actions">
			{@render actions()}
		</div>
	{/if}
</header>

<style>
	.header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
		margin-bottom: var(--space-5);
	}

	.actions {
		display: flex;
		align-items: center;
	}
</style>
