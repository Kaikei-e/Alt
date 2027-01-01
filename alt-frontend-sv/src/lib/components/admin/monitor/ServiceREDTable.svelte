<script lang="ts">
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import Button from "#lib/ui/Button.svelte";
import Section from "#lib/ui/Section.svelte";
import Segmented from "#lib/ui/Segmented.svelte";
import Status from "#lib/ui/Status.svelte";
import { formatValue } from "./format";
import { type MetricMap, type ServiceRow, THRESHOLDS } from "./model";
import ServiceDrilldown from "./ServiceDrilldown.svelte";
import { serviceState } from "./words";

let {
	metrics,
	rows,
}: {
	metrics: MetricMap;
	rows: ServiceRow[];
} = $props();

let onlyIssues = $state(false);
let expanded = $state<string | null>(null);

const RANK = { crit: 0, warn: 1, stale: 2, nodata: 3, ok: 4 };

// Worst first: what needs a look is at the top whatever group it belongs to.
const sorted = $derived(
	[...rows].sort(
		(a, b) =>
			RANK[a.severity] - RANK[b.severity] || a.service.localeCompare(b.service),
	),
);
let all = $state(false);
const healthy = $derived(sorted.filter((r) => r.severity === "ok"));
// A phone lists every problem, a few of the rest and the row being read; a desktop has room for all.
const visibleRows = $derived.by(() => {
	if (isDesktop()) {
		return onlyIssues ? sorted.filter((r) => r.severity !== "ok") : sorted;
	}
	return all
		? sorted
		: sorted
				.filter((r) => r.severity !== "ok")
				.concat(healthy.filter((r, i) => i < 3 || r.service === expanded));
});
const firstHealthy = $derived(isDesktop() ? undefined : healthy[0]?.service);

function toggle(service: string) {
	expanded = expanded === service ? null : service;
}

function stateAriaLabel(r: ServiceRow): string {
	const { label } = serviceState(r);
	if (r.reasons.length === 0) return label;
	return `${label}: ${r.reasons.join("; ")}`;
}

function formatScrapeAge(sec: number | null): string {
	if (sec === null || !Number.isFinite(sec)) return "no data";
	return `${Math.round(sec)}s`;
}
</script>

<div id="services">
	<Section title="Services">
		{#snippet action()}
			<div class="filter" hidden={!isDesktop()}>
				<Segmented
					label="Which services"
					options={[{ value: true, label: "Only problems" }, { value: false, label: `All ${rows.length}` }]}
					value={onlyIssues}
					onchange={(value) => (onlyIssues = value)}
				/>
			</div>
		{/snippet}
		<p class="t-meta slate note">
			5xx {THRESHOLDS.serviceErrorRatio.display} · p95 {THRESHOLDS.serviceLatencyP95.display} · scrape age {THRESHOLDS.scrapeAge.display}
		</p>

		{#if visibleRows.length === 0}
			<p class="t-meta slate note">
				{onlyIssues
					? "No services with active issues."
					: metrics.size === 0
						? "No scraped services yet. Waiting for first stream tick."
						: "No data: target availability unavailable"}
			</p>
		{:else}
			<table class="a-table">
				<thead>
					<tr>
						<th scope="col">State</th>
						<th scope="col">Service</th>
						<th scope="col" class="r wide-only">Targets</th>
						<th scope="col" class="r wide-only">Scrape age</th>
						<th scope="col" class="r wide-only">Requests/s</th>
						<th scope="col" class="r wide-only">5xx</th>
						<th scope="col" class="r">p95</th>
					</tr>
				</thead>
				<tbody>
					{#each visibleRows as r (r.service)}
						{@const isExpanded = expanded === r.service}
						{#if r.service === firstHealthy}
							<tr class="group">
								<th colspan="7" scope="colgroup">
									<div class="normal">
										<span class="t-section">Working normally</span>
										<Button variant="quiet" aria-expanded={all} onclick={() => (all = !all)}>All {rows.length}</Button>
									</div>
								</th>
							</tr>
						{/if}
						<tr class="row" data-service={r.service} data-state={r.severity} onclick={() => toggle(r.service)}>
							<td class="state-cell" aria-label={stateAriaLabel(r)}><Status {...serviceState(r)} /></td>
							<td class="job">
								<button
									type="button"
									class="svc-toggle t-code"
									aria-expanded={isExpanded}
									aria-controls="drill-{r.service}"
									onclick={(e) => {
										e.stopPropagation();
										toggle(r.service);
									}}
								>{r.service}</button>
								{#if r.reasons.length > 0}
									<span class="t-meta slate reason">{r.reasons.join(" · ")}</span>
								{/if}
							</td>
							<td class="r wide-only">{r.targetsUp}/{r.targetsTotal}</td>
							<td class="r wide-only">{formatScrapeAge(r.scrapeAgeSeconds)}</td>
							{#if r.instrumented}
								<td class="r wide-only">{r.rps !== null ? formatValue(r.rps, "req/s") : "no data"}</td>
								<td class="r wide-only">{r.errorRatio !== null ? formatValue(r.errorRatio, "ratio") : "no data"}</td>
								<td class="r">{r.p95 !== null ? formatValue(r.p95, "seconds") : "no data"}</td>
							{:else}
								{@const none = r.redMetricsAvailable ? "–" : "no data"}
								<td class="r wide-only">{none}</td>
								<td class="r wide-only">{none}</td>
								<td class="r">{none}</td>
							{/if}
						</tr>
						<tr class="drill-row" hidden={!isExpanded}>
							<td colspan="7" id="drill-{r.service}">
								{#if isExpanded}
									<ServiceDrilldown row={r} {metrics} />
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
			{#if rows.some((r) => !r.instrumented && r.redMetricsAvailable)}
				<p class="t-meta slate note">– means the service reports no request metrics.</p>
			{/if}
		{/if}
	</Section>
</div>

<style>
	.filter {
		flex-shrink: 0;
		margin-bottom: var(--space-2);
	}
	.note {
		padding: var(--space-2) 0;
	}
	.row {
		cursor: pointer;
	}
	@media (hover: hover) {
		.row:hover {
			background: var(--surface-2);
		}
	}
	.svc-toggle {
		display: flex;
		align-items: center;
		min-height: var(--target-min);
		color: var(--alt-charcoal);
		text-align: left;
		overflow-wrap: anywhere;
	}
	.reason {
		display: block;
	}
	/* The table sets a fixed height on its cells, which a drill-down does not fit. */
	.a-table .drill-row td {
		height: auto;
	}
	.normal {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		padding-top: var(--space-4);
		color: var(--alt-charcoal);
	}
	@media (width >= 64rem) {
		.a-table .row td {
			padding-block: 0;
		}
		.svc-toggle {
			min-height: var(--target-wide);
		}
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
		.wide-only {
			display: none;
		}
		.row {
			display: grid;
			grid-template-columns: 6rem minmax(0, 1fr) auto;
			align-items: center;
			gap: var(--space-2);
			border-bottom: var(--rule-row) solid var(--surface-border);
		}
		.a-table .row td {
			height: auto;
			padding: var(--space-1) 0;
			border-bottom: 0;
		}
		.drill-row:not([hidden]),
		.drill-row:not([hidden]) td,
		.group,
		.group th {
			display: block;
		}
	}
</style>
