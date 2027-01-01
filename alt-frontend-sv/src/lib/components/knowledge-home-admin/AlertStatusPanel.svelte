<script lang="ts">
import type { AlertSummaryData } from "#lib/connect/knowledge_home_admin.js";
import { formatDate, formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";

let { alerts }: { alerts: AlertSummaryData[] | null } = $props();

const TONE = { critical: "bad", page: "bad", warning: "warn" } as const;
const ORDER = { bad: 0, warn: 1, none: 2 };

const rows = $derived(
	(alerts ?? [])
		.map((alert) => ({
			...alert,
			tone: TONE[alert.severity as keyof typeof TONE] ?? ("none" as const),
		}))
		.sort((a, b) => ORDER[a.tone] - ORDER[b.tone]),
);
</script>

<Section title="Alerts" data-role="alert-status">
	{#if alerts === null}
		<p class="t-body slate">Could not read the alerts.</p>
	{:else if rows.length === 0}
		<p class="t-body slate">No alerts are firing.</p>
	{:else}
		<ul>
			{#each rows as alert (alert.alertName + alert.firedAt)}
				<li>
					<Status
						tone={alert.tone}
						label={alert.severity.charAt(0).toUpperCase() + alert.severity.slice(1)}
					/>
					<div>
						<p class="t-ui">{alert.alertName}</p>
						<p class="t-body">{alert.description}</p>
						<p class="t-meta slate num">
							{alert.firedAt
								? `Fired ${formatDate(alert.firedAt)}, ${formatTime(alert.firedAt)}`
								: "Fired at an unknown time"} · {alert.status}
						</p>
					</div>
				</li>
			{/each}
		</ul>
	{/if}
</Section>

<style>
	li {
		display: grid;
		grid-template-columns: 6rem minmax(0, 1fr);
		align-items: start;
		gap: var(--space-3);
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}
</style>
