<script lang="ts">
import type { Snippet } from "svelte";

interface Props {
	title: string;
	children: Snippet;
}

const { title, children }: Props = $props();
</script>

<div class="auth">
	<p class="t-screen">Alt</p>
	<h1>{title}</h1>
	{@render children()}
</div>

<style>
	.auth {
		display: grid;
		align-content: start;
		gap: var(--space-5);
		width: 100%;
		max-width: 24rem;
		margin: 0 auto;
		padding: var(--space-16) var(--space-5);
	}
	/* Before sign-in the screen's name is plain: there is nothing to read yet. */
	h1 {
		font-family: var(--font-body);
		font-size: var(--text-title);
		line-height: var(--text-title--line-height);
		font-weight: 700;
	}
	.auth :global(form) {
		display: grid;
		gap: var(--space-4);
	}
	.auth :global(.a-btn--quiet) {
		justify-self: start;
	}
</style>
