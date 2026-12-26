<script lang="ts">
import { session } from "#lib/stores/session.svelte.js";
import { page } from "$app/state";

// `page.url` stays on the list while an article is open over it.
const signInHref = $derived(
	`/login?return_to=${encodeURIComponent((page.shallow?.url ?? page.url).pathname)}`,
);
</script>

{#if session.ended}
	<div class="session-ended" role="alert">
		<p>Your session has ended.</p>
		<a href={signInHref} data-sveltekit-reload>Sign in</a>
	</div>
{/if}

<style>
	.session-ended {
		position: fixed;
		inset-inline: 0.75rem;
		/* Below the reader's action bar, clear of its Back button and of every question box. */
		top: calc(4rem + env(safe-area-inset-top, 0px));
		z-index: 60;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 1rem;
		max-width: 30rem;
		margin-inline: auto;
		padding-inline-start: 1rem;
		border: 1px solid var(--alt-charcoal, #1a1a1a);
		background: var(--surface-bg, #faf9f7);
		color: var(--alt-charcoal, #1a1a1a);
		font-family: var(--font-body);
		font-size: 0.9rem;
		pointer-events: auto;
	}

	a {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		padding-inline: 1rem;
		background: var(--alt-charcoal, #1a1a1a);
		color: var(--surface-bg, #faf9f7);
		font-weight: 600;
		text-decoration: none;
	}

	a:focus-visible {
		outline: 2px solid var(--alt-primary, #2f4f4f);
		outline-offset: 2px;
	}
</style>
