<script lang="ts">
import { onMount, setContext } from "svelte";
import "./layout.css";
import favicon from "#lib/assets/favicon.svg";
import { forgetReloadAttempts } from "#lib/missing-build-script.js";
import { openInNewBuild } from "#lib/new-build.js";
import { AUTH_STORE_KEY, createAuthStore } from "#lib/stores/auth.svelte.js";
import {
	CONNECTION_RECOVERY_KEY,
	createConnectionRecoveryStore,
} from "#lib/stores/connection-recovery.svelte.js";
import {
	createLoadingStore,
	LOADING_STORE_KEY,
} from "#lib/stores/loading.svelte.js";
import { beforeNavigate } from "$app/navigation";
import { page, updated } from "$app/state";

const { children } = $props();

// Create SSR-safe store instances and inject via context
const auth = createAuthStore();
setContext(AUTH_STORE_KEY, auth);

const loadingStore = createLoadingStore();
setContext(LOADING_STORE_KEY, loadingStore);

// Safari connection recovery store for refetching after idle
const connectionRecovery = createConnectionRecoveryStore();
setContext(CONNECTION_RECOVERY_KEY, connectionRecovery);

// Sync auth store with page data (user from +layout.server.ts)
$effect(() => {
	const data = page.data;
	if (data && data.user !== undefined) {
		auth.setUser(data.user);
	}
});

// Signal hydration completion to hide splash screen
onMount(() => {
	document.body.classList.add("hydrated");
	forgetReloadAttempts();
});

beforeNavigate((navigation) =>
	openInNewBuild(navigation, updated.current, (href) => {
		window.location.href = href;
	}),
);
</script>

<svelte:head>
  <link rel="icon" href={favicon} />
</svelte:head>

{@render children()}
