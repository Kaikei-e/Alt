<script lang="ts">
import type { SLOStatusData } from "#lib/connect/knowledge_home_admin.js";
import { formatDate, formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import { formatLag } from "./overview.js";

let { sloStatus }: { sloStatus: SLOStatusData | null } = $props();

const HEALTH = {
	healthy: { tone: "ok", label: "Healthy" },
	at_risk: { tone: "warn", label: "At risk" },
	breaching: { tone: "bad", label: "Breaching" },
} as const;
const STATE = {
	breached: { tone: "bad", label: "Breached", order: 0 },
	burning: { tone: "warn", label: "Burning", order: 1 },
	meeting: { tone: "ok", label: "Meeting", order: 3 },
} as const;

const rows = $derived(
	(sloStatus?.slis ?? [])
		.map((sli) => {
			// Only freshness is measured; the server fills the others with 100% and no budget used.
			const filled =
				sli.name !== "freshness" &&
				sli.currentValue === 100 &&
				sli.errorBudgetConsumedPct === 0;
			const known = filled
				? ({ tone: "none", label: "Not reported", order: 2 } as const)
				: STATE[sli.status as keyof typeof STATE];
			const [now, target] = [sli.currentValue, sli.targetValue].map((v) => {
				if (v < 0) return "Not measured";
				if (sli.unit === "seconds") return formatLag(v);
				if (sli.unit === "percent") return `${v.toFixed(2)}%`;
				return `${v.toFixed(2)} ${sli.unit}`;
			});
			const used = Math.max(0, Math.min(100, sli.errorBudgetConsumedPct));
			return {
				key: sli.name,
				name:
					sli.name.charAt(0).toUpperCase() +
					sli.name.slice(1).replaceAll("_", " "),
				state: known ?? { tone: "none" as const, label: sli.status, order: 2 },
				values: filled ? `Target ${target}` : `${now} · target ${target}`,
				used: filled ? "" : used.toFixed(1).replace(/\.0$/, ""),
				spent: used >= 80 ? "is-bad" : used >= 50 ? "is-warn" : "slate",
			};
		})
		.sort((a, b) => a.state.order - b.state.order),
);
const health = $derived(
	HEALTH[sloStatus?.overallHealth as keyof typeof HEALTH] ?? {
		tone: "none" as const,
		label: sloStatus?.overallHealth ?? "",
	},
);
</script>

<Section title="SLOs" data-role="slo-summary">
	{#if sloStatus}
		<p class="overall t-meta slate num">
			<Status tone={health.tone} label={health.label} />
			<span>
				Computed
				{formatDate(sloStatus.computedAt)}, {formatTime(sloStatus.computedAt)}
			</span>
		</p>
		{#if rows.length}
			<ul>
				{#each rows as row (row.key)}
					<li>
						<Status tone={row.state.tone} label={row.state.label} />
						<p>
							<span class="t-ui">{row.name}</span>
							<span class="t-meta slate num">{row.values}</span>
						</p>
						{#if row.used}
							<p class={["t-meta num", row.spent]}>{row.used}% of target used</p>
						{/if}
					</li>
				{/each}
			</ul>
		{:else}
			<p class="t-body slate">No SLI data.</p>
		{/if}
	{:else}
		<p class="t-body slate">Could not read the SLOs.</p>
	{/if}
</Section>

<style>
	.overall {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1) var(--space-3);
		padding-top: var(--space-2);
	}
	li {
		display: grid;
		grid-template-columns: 6rem minmax(0, 1fr);
		align-items: center;
		gap: var(--space-1) var(--space-3);
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}
	li > p:first-of-type > span {
		display: block;
	}
	li > p:last-child {
		grid-column: 2;
	}
	@media (width >= 64rem) {
		li {
			grid-template-columns: 6rem minmax(0, 1fr) auto;
		}
		li > p:last-child {
			grid-column: auto;
		}
	}
</style>
