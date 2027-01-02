<script lang="ts">
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import { formatLocalTime } from "./format";
import { type AlertRow, alertRowSeverity } from "./model";
import { stateOf } from "./words";

let {
	rows,
	now = Date.now(),
	availability,
}: {
	rows: AlertRow[];
	now?: number;
	availability: { available: boolean; reason: string | null };
} = $props();

const activeRows = $derived(rows.filter((r) => !r.isHeartbeat));
const heartbeatRows = $derived(rows.filter((r) => r.isHeartbeat));

function formatTarget(labels: Record<string, string>): string {
	const parts: string[] = [];
	for (const key of ["job", "service", "instance", "device", "queue"]) {
		const val = labels[key];
		if (val) parts.push(val);
	}
	return parts.length > 0 ? parts.join(" · ") : "—";
}

function formatDurationShort(sec: number): string {
	const s = Math.max(0, Math.round(sec));
	if (s < 60) return `${s}s`;
	if (s < 3600) {
		const m = Math.floor(s / 60);
		const remS = s % 60;
		return remS > 0 ? `${m}m ${remS}s` : `${m}m`;
	}
	const h = Math.floor(s / 3600);
	const remM = Math.floor((s % 3600) / 60);
	return remM > 0 ? `${h}h ${remM}m` : `${h}h`;
}

function formatActiveSince(activeSince: number | null, nowMs: number): string {
	if (activeSince === null || !Number.isFinite(activeSince)) return "—";
	const sinceMs = activeSince * 1000;
	const ageSec = Math.max(0, Math.round((nowMs - sinceMs) / 1000));
	return `${formatDurationShort(ageSec)} ago (${formatLocalTime(sinceMs)})`;
}

const heartbeatLine = $derived.by(() => {
	if (heartbeatRows.length === 0) return null;
	const names = [...new Set(heartbeatRows.map((r) => r.alertname))].join(", ");
	const state = heartbeatRows[0]?.state ?? "firing";
	return `${names} heartbeat ${state} — expected`;
});
</script>

<div id="alerts">
	<Section title="Alerts">
		{#snippet action()}
			<span class="t-meta slate num">
				{#if !availability.available}
					alerts unknown
				{:else}
					{activeRows.length} {activeRows.length === 1 ? "alert" : "alerts"} active
				{/if}
			</span>
		{/snippet}

		{#if !availability.available}
			<p class="t-meta slate note">No data: alert state unavailable{availability.reason ? ` (${availability.reason})` : ""}</p>
		{:else if activeRows.length === 0}
			<p class="t-meta slate note">No firing or pending alerts.</p>
		{:else}
			<table class="a-table">
				<thead>
					<tr>
						<th scope="col">State</th>
						<th scope="col">Severity</th>
						<th scope="col">Alert</th>
						<th scope="col">Target</th>
						<th scope="col" class="r">Active since</th>
					</tr>
				</thead>
				<tbody>
					{#each activeRows as r (r.key)}
						{@const sev = alertRowSeverity(r)}
						<tr data-severity={sev}>
							<td><Status tone={stateOf(sev).tone} label={r.state === "firing" ? "Firing" : "Pending"} /></td>
							<td>{r.severity}</td>
							<td class="t-code">{r.alertname}</td>
							<td class="t-code">{formatTarget(r.labels)}</td>
							<td class="r">{formatActiveSince(r.activeSince, now)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}

		{#if heartbeatLine}
			<p class="t-meta slate note" data-testid="alerts-heartbeat">{heartbeatLine}</p>
		{/if}
	</Section>
</div>

<style>
	.note {
		padding: var(--space-3) 0;
		overflow-wrap: anywhere;
	}
	td {
		overflow-wrap: anywhere;
	}
	@media (width < 48rem) {
		thead {
			position: absolute;
			width: 1px;
			height: 1px;
			overflow: hidden;
			clip-path: inset(50%);
		}
		table,
		tbody {
			display: block;
		}
		tbody tr {
			display: flex;
			flex-wrap: wrap;
			align-items: center;
			gap: 0 var(--space-3);
			padding: var(--space-2) 0;
			border-bottom: var(--rule-row) solid var(--surface-border);
		}
		.a-table tbody td {
			height: auto;
			padding: 0;
			border-bottom: 0;
		}
	}
</style>
