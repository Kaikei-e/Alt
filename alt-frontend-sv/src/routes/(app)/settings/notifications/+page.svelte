<script lang="ts">
/**
 * Notification settings.
 *
 * The toggle is never optimistic. A control that flips immediately and then
 * quietly fails leaves the user believing notifications are on while nothing is
 * subscribed — the exact silent failure this feature is trying not to
 * reproduce, and the reason there is a test for the failing path.
 */
import { onMount, tick } from "svelte";

import { Switch } from "#lib/components/ui/switch/index.js";
import {
	createBrowserSubscription,
	currentBrowserSubscription,
	deleteSubscription,
	dropBrowserSubscription,
	ensurePermission,
	fetchPushConfig,
	pushSupported,
	registerSubscription,
	updatePreferences,
} from "#lib/push/client.js";
import { isInstalled } from "#lib/push/install-state.js";
import {
	decideAction,
	KIND_DESCRIPTIONS,
	KIND_LABELS,
	NOTIFICATION_KINDS,
	type NotificationKind,
	noPreferences,
	type Preferences,
} from "#lib/push/preferences.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";

let preferences = $state<Preferences>(noPreferences());
let hasSubscription = $state(false);
let vapidPublicKey = $state("");
let endpoint = $state("");
let installed = $state(true);
let supported = $state(true);
let loading = $state(true);
let busyKind = $state<NotificationKind | null>(null);
let loadFailed = $state(false);
// The change that did not happen, and what to say about it.
let failure = $state<{
	kind: NotificationKind;
	next: boolean;
	text: string;
} | null>(null);

function testId(kind: NotificationKind): string {
	return `notification-toggle-${kind.replace(/_/g, "-")}`;
}

async function load() {
	loadFailed = false;
	loading = true;
	try {
		const existing = supported ? await currentBrowserSubscription() : null;
		endpoint = existing?.endpoint ?? "";

		const config = await fetchPushConfig(endpoint);
		vapidPublicKey = config.vapidPublicKey;
		hasSubscription = config.hasSubscription;
		preferences = config.preferences;
	} catch {
		loadFailed = true;
	} finally {
		loading = false;
	}
}

onMount(() => {
	supported = pushSupported();
	installed = isInstalled(window);
	void load();
});

async function setKind(kind: NotificationKind, next: boolean) {
	if (busyKind !== null) return;

	busyKind = kind;
	failure = null;
	const way = next ? "on" : "off";
	const unchanged = `Could not turn ${way} ${KIND_LABELS[kind]}.`;

	const desired: Preferences = { ...preferences, [kind]: next };

	try {
		switch (decideAction(hasSubscription, desired)) {
			case "subscribe": {
				// Permission first, and early: Safari only honours a request that
				// still counts as originating from the user's tap.
				if (!(await ensurePermission())) {
					failure = {
						kind,
						next,
						text: `${unchanged} Notifications are blocked for this site in your browser settings.`,
					};
					return;
				}
				const subscription = await createBrowserSubscription(vapidPublicKey);
				await registerSubscription(subscription, desired);
				endpoint = subscription.endpoint ?? "";
				hasSubscription = true;
				break;
			}
			case "update":
				await updatePreferences(endpoint, desired);
				break;
			case "unsubscribe":
				await deleteSubscription(endpoint);
				await dropBrowserSubscription();
				hasSubscription = false;
				endpoint = "";
				break;
			case "none":
				break;
		}

		// Only now — the control must not claim a state the server does not hold.
		preferences = desired;
	} catch {
		failure = {
			kind,
			next,
			// The request may have landed even though its answer did not.
			text: `Could not confirm that ${KIND_LABELS[kind]} was turned ${way}. The switch shows what was last confirmed.`,
		};
	} finally {
		busyKind = null;
	}
}

// The tab bar of a phone would cover a message at the foot of the list.
function reveal(node: HTMLElement) {
	node.scrollIntoView({ block: "nearest" });
}

async function retry() {
	if (!failure) return;
	const { kind, next } = failure;
	await setKind(kind, next);
	await tick();
	// The Retry button has gone, unless it failed again.
	if (!failure) {
		document
			.querySelector<HTMLElement>(`[data-testid="${testId(kind)}"]`)
			?.focus();
	}
}
</script>

<svelte:head>
	<title>Notifications - Alt</title>
</svelte:head>

<div class="a-page">
	{#if !isDesktop()}
		<BackHeader label="Menu" href="/menu" />
	{/if}
	<ScreenHeader title="Notifications" />
	<p class="t-body lede">
		A notification never shows the article itself. Opening it brings you here to read.
	</p>

	{#if !supported}
		<Notice tone="warn">This browser cannot receive push notifications.</Notice>
	{/if}

	{#if !installed}
		<aside class="install" data-testid="install-instructions">
			<h2 class="t-section">Before notifications can arrive</h2>
			<p class="t-body">
				On iPhone and iPad, notifications are only delivered to an app on the Home Screen.
				Open the share menu and choose Add to Home Screen, then open Alt from the icon.
			</p>
			<p class="t-body">
				An installed app keeps its own session, so you will be asked to sign in once more the
				first time you open it.
			</p>
		</aside>
	{/if}

	{#if loading}
		<StateBlock state="loading" label="Loading your settings" />
	{:else if loadFailed}
		<StateBlock
			state="error"
			title="Could not load your notification settings."
			onretry={() => void load()}
		/>
	{:else}
		<ul class="kinds">
			{#each NOTIFICATION_KINDS as kind (kind)}
				<li>
					<div class="copy">
						<p class="t-section">{KIND_LABELS[kind]}</p>
						<p class="t-meta slate">{KIND_DESCRIPTIONS[kind]}</p>
					</div>
					<Switch
						checked={preferences[kind]}
						busy={busyKind === kind}
						disabled={!supported || (busyKind !== null && busyKind !== kind)}
						label={KIND_LABELS[kind]}
						data-testid={testId(kind)}
						onchange={(next) => setKind(kind, next)}
					/>
					{#if failure?.kind === kind}
						<div class="failed" {@attach reveal}>
							<Notice tone="bad" data-testid="notification-settings-error">
								{failure.text}
								{#snippet action()}
									<Button variant="quiet" onclick={() => void retry()}>Retry</Button>
								{/snippet}
							</Notice>
						</div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</div>

<style>
	/* One rule between the way back and the screen's name is enough. */
	.a-page > :global(.a-back + .a-screen) {
		border-bottom: 0;
	}
	.a-page {
		max-width: var(--measure);
	}
	@media (width < 64rem) {
		.a-page {
			max-width: none;
		}
	}
	.lede {
		padding: var(--space-2) 0 var(--space-3);
	}
	.install {
		padding: var(--space-4) 0;
		border-top: var(--rule-row) solid var(--surface-border);
	}
	.kinds {
		border-top: var(--rule-head) solid var(--alt-charcoal);
		margin-bottom: var(--space-5);
	}
	.failed {
		flex-basis: 100%;
		scroll-margin-bottom: var(--bottom-nav);
	}
	li {
		flex-wrap: wrap;
		display: flex;
		align-items: center;
		gap: var(--space-4);
		padding: var(--space-4) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	/* Without this the text refuses to wrap and pushes the switch off a narrow screen. */
	.copy {
		flex: 1;
		min-width: 0;
	}
</style>
