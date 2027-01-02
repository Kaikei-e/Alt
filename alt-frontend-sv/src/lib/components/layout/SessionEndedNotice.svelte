<script lang="ts">
import { session } from "#lib/stores/session.svelte.js";
import { page } from "$app/state";

// `page.url` stays on the list while an article is open over it.
const signInHref = $derived(
	`/login?return_to=${encodeURIComponent((page.shallow?.url ?? page.url).pathname)}`,
);
</script>

{#if session.ended}
	<div class="a-toast session-ended" role="alert">
		<p>Your session has ended.</p>
		<a href={signInHref} data-sveltekit-reload>Sign in</a>
	</div>
{/if}

<style>
	.session-ended {
		position: fixed;
		inset-inline: var(--space-5);
		/* Below the reader's action bar, clear of its Back button and of every question box. */
		top: calc(4rem + env(safe-area-inset-top, 0px));
		z-index: 60;
		max-width: 30rem;
		margin-inline: auto;
		pointer-events: auto;
	}
</style>
