<script lang="ts">
import { onMount } from "svelte";
import MobileMenuPage from "#lib/components/mobile/MobileMenuPage.svelte";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import { browser } from "$app/env";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const isAdmin = $derived(page.data?.userRole === "admin");

// `onMount`, not `$effect`: only arriving at 64rem or wider is sent on; turning a phone is not an arrival.

// The menu reads fine wide, so the page keeps no second branch that could end up blank.
onMount(() => {
	if (browser && isDesktop()) {
		goto("/feeds", { replace: true });
	}
});
</script>

<svelte:head>
	<title>Menu - Alt</title>
</svelte:head>

<MobileMenuPage {isAdmin} absentStacks={page.data?.absentStacks} />
