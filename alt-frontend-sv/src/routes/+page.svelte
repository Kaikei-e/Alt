<script lang="ts">
import logo from "#lib/assets/favicon.svg";
import { getAuthStore } from "#lib/stores/auth.svelte.js";
import Button from "#lib/ui/Button.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";

const auth = getAuthStore();
</script>

<div class="a-page entry">
	<img src={logo} alt="" class="logo" />
	<ScreenHeader title="Alt" summary="The AI powered RSS reader" />

	{#if auth.isAuthenticated}
		<p class="t-body">Your reading queue is ready.</p>
		<Button href="/today">Open Today</Button>
	{:else}
		<p class="t-body"><b>Not logged in.</b> Login or register to access your account.</p>
		<div class="a-btnrow">
			<Button href="/login">Login</Button>
			<Button variant="secondary" href="/register">Register</Button>
		</div>
	{/if}
</div>

<style>
	.entry {
		display: grid;
		gap: var(--space-4);
		max-width: var(--measure);
		margin: 0 auto;
		padding-top: var(--space-7);
	}

	.logo {
		width: var(--space-16);
		height: var(--space-16);
	}
</style>
