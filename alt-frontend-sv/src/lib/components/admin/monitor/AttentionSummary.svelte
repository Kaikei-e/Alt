<script lang="ts">
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import type { AlertRow, AttentionItem, ServiceRow } from "./model";
import { headline, stateOf } from "./words";

let {
	items,
	serviceRows,
	alertRows,
	alertsAvailable,
	asOf = null,
	received = true,
	paused = false,
}: {
	items: AttentionItem[];
	serviceRows: ServiceRow[];
	alertRows: AlertRow[];
	alertsAvailable: boolean;
	asOf?: string | null;
	received?: boolean;
	paused?: boolean;
} = $props();

const targetsUp = $derived(
	serviceRows.reduce((sum, r) => sum + r.targetsUp, 0),
);
const targetsTotal = $derived(
	serviceRows.reduce((sum, r) => sum + r.targetsTotal, 0),
);
const firingAlertsCount = $derived(
	alertRows.filter((a) => !a.isHeartbeat && a.state === "firing").length,
);

const verdict = $derived(
	headline({
		rows: serviceRows,
		items,
		alertsAvailable,
		asOf,
		received,
		paused,
	}),
);

const counts = $derived.by(() => {
	const alertsText = alertsAvailable
		? `${firingAlertsCount} ${firingAlertsCount === 1 ? "alert" : "alerts"} firing`
		: "alerts unknown";
	return `${targetsUp}/${targetsTotal} targets up · ${alertsText}`;
});

const missing = $derived.by(() => {
	if (serviceRows.length === 0 && !alertsAvailable) {
		return "No data: target availability and alert state unavailable";
	}
	if (serviceRows.length === 0)
		return "No data: target availability unavailable";
	return alertsAvailable ? null : "No data: alert state unavailable";
});
</script>

<section id="attention" aria-label="Attention">
	<svelte:element this={isDesktop() ? "h2" : "h1"} class="verdict t-title">{verdict}</svelte:element>
	<p class="t-meta slate num">{#if missing && received}{missing} · {/if}{counts}</p>

	{#if items.length > 0}
		<Section title="Needs attention">
			<ul>
				{#each items as item, idx (`${item.section}-${idx}-${item.text}`)}
					<li>
						<Status {...stateOf(item.severity)} />
						<a class="t-ui" href={item.anchor}>{item.text}</a>
						<span class="t-meta slate">{item.section}</span>
					</li>
				{/each}
			</ul>
		</Section>
	{/if}
</section>

<style>
	.verdict {
		margin-top: var(--space-5);
		font-family: var(--font-body);
	}
	li {
		display: grid;
		grid-template-columns: 6rem minmax(0, 1fr);
		align-items: center;
		column-gap: var(--space-2);
		padding: var(--space-2) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}
	li:last-child {
		border-bottom: 0;
	}
	li > :last-child {
		grid-column: 2;
	}
	a {
		display: flex;
		align-items: center;
		min-height: var(--target-min);
		color: var(--alt-charcoal);
	}
</style>
