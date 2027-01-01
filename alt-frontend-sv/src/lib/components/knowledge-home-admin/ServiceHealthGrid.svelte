<script lang="ts">
import type { ServiceHealthStatusData } from "#lib/connect/knowledge_home_admin.js";
import { formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";

let { services }: { services: ServiceHealthStatusData[] } = $props();

const STATE = {
	unhealthy: { tone: "bad", label: "Failed", order: 0 },
	healthy: { tone: "ok", label: "OK", order: 2 },
} as const;
const UNKNOWN = { tone: "none", label: "No data", order: 1 } as const;

const rows = $derived(
	services
		.map((service) => ({
			...service,
			state: STATE[service.status as keyof typeof STATE] ?? UNKNOWN,
		}))
		.sort((a, b) => a.state.order - b.state.order),
);
</script>

<Section title="Services" data-role="service-health">
	{#if rows.length === 0}
		<p class="t-body slate">Could not read the service health.</p>
	{:else}
		<ul>
			{#each rows as service (service.serviceName)}
				<li>
					<Status tone={service.state.tone} label={service.state.label} />
					<div>
						<p class="t-code">{service.serviceName}</p>
						<p class="t-meta slate num">
							{service.latencyMs} ms · checked {formatTime(service.checkedAt) || "—"}
						</p>
						{#if service.status === "unhealthy" && service.errorMessage}
							<p class="t-meta is-bad">{service.errorMessage}</p>
						{/if}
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
