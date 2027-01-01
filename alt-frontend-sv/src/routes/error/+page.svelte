<script lang="ts">
import AuthFrame from "#lib/components/auth/AuthFrame.svelte";
import Button from "#lib/ui/Button.svelte";
import { resolve } from "$app/paths";
import type { PageData } from "./$types";

const { data }: { data: PageData } = $props();
const errorId = $derived(data.errorId);
const registrationClosed = $derived(data.registrationClosed);
const loginPath = resolve("login");
const homePath = resolve("/");
</script>

<svelte:head>
	<title>{registrationClosed ? "Registration is closed" : "Could not sign you in"} - Alt</title>
</svelte:head>

<AuthFrame title={registrationClosed ? "Registration is closed" : "Could not sign you in"}>
	{#if registrationClosed}
		<p class="t-body">New account registration is closed on this instance.</p>
	{:else}
		<p class="t-body">Nothing in your library has changed. Log in again to continue.</p>
		{#if errorId}
			<p class="t-meta slate">Error ID: <span class="t-code">{errorId}</span></p>
		{/if}
	{/if}
	<Button href={loginPath}>Log in</Button>
	<Button variant="quiet" href={homePath}>Go to Home</Button>
</AuthFrame>
