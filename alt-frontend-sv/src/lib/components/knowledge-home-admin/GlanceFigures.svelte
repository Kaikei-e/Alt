<script lang="ts">
import type {
	ServiceHealthStatusData,
	SLOStatusData,
} from "#lib/connect/knowledge_home_admin.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import { formatLag, LAG_WARNING_SECONDS, lagOf } from "./overview.js";

let {
	sloStatus,
	serviceHealth,
}: {
	sloStatus: SLOStatusData | null;
	serviceHealth: ServiceHealthStatusData[];
} = $props();

const HEALTH = {
	healthy: { label: "Healthy", tone: undefined },
	at_risk: { label: "At risk", tone: "warn" },
	breaching: { label: "Breaching", tone: "bad" },
} as const;

const health = $derived(
	HEALTH[sloStatus?.overallHealth as keyof typeof HEALTH],
);
// The tightest budget is the one that matters; rounding down never overstates it.
const left = $derived(
	sloStatus?.slis.length
		? Math.max(
				0,
				Math.floor(
					100 -
						Math.max(...sloStatus.slis.map((s) => s.errorBudgetConsumedPct)),
				),
			)
		: undefined,
);
const lag = $derived(lagOf(sloStatus));
const measured = $derived(lag === "unmeasured" ? null : lag);
const answering = $derived(
	serviceHealth.filter((s) => s.status === "healthy").length,
);
const down = $derived(serviceHealth.length - answering);
const alerts = $derived(sloStatus?.activeAlerts.length);
</script>

{#snippet figures()}
<div class="glance" data-role="system-glance">
	<Figure
		label="Headroom to target"
		value={left === undefined ? "—" : `${left}%`}
		compare={sloStatus && left !== undefined
			? `${health?.label ?? sloStatus.overallHealth} · measured now`
			: "Not read"}
		tone={health?.tone}
	/>
	<Figure
		label="Projection lag"
		value={measured ? formatLag(measured.seconds) : "—"}
		compare={measured
			? `Limit ${formatLag(measured.limit)}`
			: lag === "unmeasured"
				? "Not measured"
				: "Not read"}
		tone={measured
			? measured.seconds > measured.limit
				? "bad"
				: measured.seconds >= LAG_WARNING_SECONDS
					? "warn"
					: undefined
			: lag === "unmeasured"
				? "bad"
				: undefined}
	/>
	<Figure
		label="Services"
		value={serviceHealth.length ? `${answering} of ${serviceHealth.length}` : "—"}
		compare={serviceHealth.length === 0
			? "Not read"
			: down
				? `${formatCount(down)} not answering`
				: "All answering"}
		tone={down ? (answering ? "warn" : "bad") : undefined}
	/>
	<Figure
		label="Alerts"
		value={alerts === undefined ? "—" : formatCount(alerts)}
		compare={alerts === undefined
			? "Not read"
			: alerts
				? "Firing now"
				: "None firing"}
		tone={alerts ? (alerts > 2 ? "bad" : "warn") : undefined}
	/>
</div>
{/snippet}

{#if isDesktop()}
	{@render figures()}
{:else}
	<Section title="At a glance">{@render figures()}</Section>
{/if}

<style>
	.glance {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--space-5);
		padding-top: var(--space-2);
		overflow-wrap: anywhere;
	}
	.glance :global(.a-mark) {
		display: inline-block;
		margin-right: var(--space-1);
	}
	@media (width >= 64rem) {
		.glance {
			grid-template-columns: repeat(4, minmax(0, 1fr));
		}
	}
</style>
