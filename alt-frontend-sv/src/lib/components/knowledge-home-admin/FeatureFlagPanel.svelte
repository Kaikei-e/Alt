<script lang="ts">
import type { FeatureFlagsConfigData } from "#lib/connect/knowledge_home_admin.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";

let { flags }: { flags: FeatureFlagsConfigData | null } = $props();

const items = $derived(
	flags
		? [
				{ label: "Home Page", on: flags.enableHomePage },
				{ label: "Tracking", on: flags.enableTracking },
				{ label: "Projection V2", on: flags.enableProjectionV2 },
				{ label: "Lens", on: flags.enableLens },
				{ label: "Stream Updates", on: flags.enableStreamUpdates },
				{ label: "Supersede UX", on: flags.enableSupersedeUx },
			]
		: [],
);
</script>

{#snippet rollout()}
	{#if flags}<span class="t-meta slate num">Rollout {flags.rolloutPercentage}%</span>{/if}
{/snippet}

<Section title="Feature flags" action={rollout} data-role="feature-flags">
	{#if flags}
		<ul>
			{#each items as item (item.label)}
				<li>
					<span class="t-ui">{item.label}</span>
					<Status tone={item.on ? "ok" : "none"} label={item.on ? "On" : "Off"} />
				</li>
			{/each}
		</ul>
	{:else}
		<p class="t-body slate">Could not read the feature flags.</p>
	{/if}
</Section>

<style>
	li {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		min-height: var(--target-min);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
</style>
