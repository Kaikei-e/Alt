<script lang="ts">
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import { type CertRow, THRESHOLDS } from "./model";
import { stateOf } from "./words";

let {
	rows,
	availability,
}: {
	rows: CertRow[];
	availability: { available: boolean; reason: string | null };
} = $props();

function formatRemaining(sec: number | null): string {
	if (sec === null || !Number.isFinite(sec)) return "No data";
	const s = Math.max(0, Math.round(sec));
	if (s < 60) return `${s}s`;
	if (s < 3600) {
		const m = Math.floor(s / 60);
		return `${m}m (${s}s)`;
	}
	const h = Math.floor(s / 3600);
	if (h >= 48) return `${Math.floor(h / 24)} days`;
	const m = Math.floor((s % 3600) / 60);
	return m > 0 ? `${h}h ${m}m` : `${h}h`;
}
</script>

<div id="certificates">
	<Section title="Certificates">
		<p class="t-meta slate note">remaining {THRESHOLDS.certRemaining.display} · unhealthy enrollment = critical</p>
		{#if !availability.available}
			<p class="t-meta slate note">No data: certificate enrollment unavailable{availability.reason ? ` (${availability.reason})` : ""}</p>
		{:else if rows.length === 0}
			<p class="t-meta slate note">No certificate enrollment metrics reported.</p>
		{:else}
			<ul>
				{#each rows as r (r.job)}
					<li>
						<Status {...stateOf(r.severity)} />
						<span class="name">
							<span class="t-code">{r.job}</span>
							<span class="t-meta slate">
								{r.healthy === null ? "No data" : r.healthy ? "healthy" : "unhealthy"}
							</span>
						</span>
						<span class="t-ui num">{formatRemaining(r.remainingSeconds)}</span>
					</li>
				{/each}
			</ul>
		{/if}
	</Section>
</div>

<style>
	.note {
		padding-top: var(--space-2);
		overflow-wrap: anywhere;
	}
	li {
		display: grid;
		grid-template-columns: 6rem minmax(0, 1fr) auto;
		align-items: center;
		gap: var(--space-2);
		min-height: var(--target);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	li:last-child {
		border-bottom: 0;
	}
	.name {
		display: grid;
		overflow-wrap: anywhere;
	}
</style>
