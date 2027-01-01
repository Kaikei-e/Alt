<script lang="ts">
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import { formatValue } from "./format";
import MonitorSparkline from "./MonitorSparkline.svelte";
import {
	type HostResources as HostResourcesModel,
	type MetricMap,
	seriesPoints,
	THRESHOLDS,
} from "./model";
import { stateOf } from "./words";

let {
	metrics,
	resources: res,
}: {
	metrics: MetricMap;
	resources: HostResourcesModel;
} = $props();

const cpuPoints = $derived(seriesPoints(metrics.get("host_cpu_utilization")));
const memPoints = $derived(
	seriesPoints(metrics.get("host_memory_utilization")),
);
</script>

<div id="resources">
	<Section title="Host">
		<div class="figures">
			{#each [
				{ label: "Host CPU utilization", value: res.cpu, severity: res.cpuSeverity, points: cpuPoints, threshold: THRESHOLDS.hostCpu },
				{ label: "Host memory utilization", value: res.memory, severity: res.memorySeverity, points: memPoints, threshold: THRESHOLDS.hostMemory },
			] as cell (cell.label)}
				<article>
					<p class="t-meta slate">{cell.label}</p>
					<p class="t-figure">{cell.value !== null ? formatValue(cell.value, "ratio") : "No data"}</p>
					<Status {...stateOf(cell.severity)} />
					<p class="t-meta slate">{cell.threshold.display}</p>
					<MonitorSparkline points={cell.points} label={cell.label} unit="ratio" threshold={cell.threshold.warn} width={220} height={32} />
				</article>
			{/each}
		</div>

		<h3 class="t-section">Host filesystems</h3>
		<p class="t-meta slate">{THRESHOLDS.hostFilesystem.display}</p>
		{#if !res.filesystemsAvailable}
			<p class="t-meta slate note">No data: filesystem utilization unavailable{res.filesystemsReason ? ` (${res.filesystemsReason})` : ""}</p>
		{:else if res.filesystems.length === 0}
			<p class="t-meta slate note">No filesystem utilization series reported.</p>
		{:else}
			<ul>
				{#each res.filesystems as fs (fs.device)}
					<li>
						<Status {...stateOf(fs.severity)} />
						<span class="t-code">{fs.device}</span>
						<span class="t-ui num">{formatValue(fs.ratio, "ratio")}</span>
					</li>
				{/each}
			</ul>
		{/if}

		<p class="t-meta slate note" data-testid="per-container-note">{res.perContainerReason}</p>
	</Section>
</div>

<style>
	.figures {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--space-5);
		padding-top: var(--space-3);
	}
	article {
		min-width: 0;
	}
	article :global(svg.spark-svg) {
		max-width: 100%;
		height: auto;
	}
	h3 {
		margin-top: var(--space-5);
	}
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
		overflow-wrap: anywhere;
	}
	li:last-child {
		border-bottom: 0;
	}
</style>
