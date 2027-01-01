<script lang="ts">
import { untrack } from "svelte";
import AlertsPanel from "#lib/components/admin/monitor/AlertsPanel.svelte";
import AttentionSummary from "#lib/components/admin/monitor/AttentionSummary.svelte";
import CertificatesPanel from "#lib/components/admin/monitor/CertificatesPanel.svelte";
import { formatLocalTime } from "#lib/components/admin/monitor/format.js";
import GoldenSignalsRow from "#lib/components/admin/monitor/GoldenSignalsRow.svelte";
import HostResources from "#lib/components/admin/monitor/HostResources.svelte";
import MonitorErrorBanner from "#lib/components/admin/monitor/MonitorErrorBanner.svelte";
import MonitorHeader from "#lib/components/admin/monitor/MonitorHeader.svelte";
import {
	alertsAvailability,
	buildAlertRows,
	buildAttention,
	buildCertRows,
	buildHostResources,
	buildPipelines,
	buildServiceRows,
	certsAvailability,
	freshness,
	indexMetrics,
	type LatestValueOptions,
	MONITOR_KEYS,
	maxPointAgeSeconds,
	stepEnumToOpt,
} from "#lib/components/admin/monitor/model.js";
import PipelinesPanel from "#lib/components/admin/monitor/PipelinesPanel.svelte";
import ServiceREDTable from "#lib/components/admin/monitor/ServiceREDTable.svelte";
import SLOBurnPanel from "#lib/components/admin/monitor/SLOBurnPanel.svelte";
import {
	RangeWindow,
	Step,
} from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import {
	type UseConnectAdminMetricsResult,
	useConnectAdminMetrics,
} from "#lib/hooks/useConnectAdminMetrics.svelte.js";
import Section from "#lib/ui/Section.svelte";

let window = $state(RangeWindow.RANGE_WINDOW_1H);
let step = $state(Step.STEP_30S);
let paused = $state(false);
let now = $state(Date.now());

let stream = $state<UseConnectAdminMetricsResult | null>(null);

$effect(() => {
	now = Date.now();
	const id = setInterval(() => {
		now = Date.now();
	}, 1000);
	return () => clearInterval(id);
});

$effect(() => {
	if (stream?.snapshotTime) {
		now = Date.now();
	}
});

$effect(() => {
	const _window = window;
	const _step = step;
	const next = useConnectAdminMetrics({
		keys: [...MONITOR_KEYS],
		window: _window,
		step: _step,
	});
	stream = next;
	if (!untrack(() => paused)) {
		next.start();
	}
	return () => next.stop();
});

function togglePause() {
	if (!stream) return;
	paused = !paused;
	if (paused) stream.stop();
	else stream.start();
}

const maxAgeSeconds = $derived(maxPointAgeSeconds(stepEnumToOpt(step)));
const evalOpts = $derived.by((): LatestValueOptions | undefined => {
	const snapTime = stream?.snapshotTime;
	if (!snapTime) return undefined;
	const snapMs = Date.parse(snapTime);
	if (!Number.isFinite(snapMs)) return undefined;
	return { asOfMs: snapMs, maxAgeSeconds };
});

const metricMap = $derived(indexMetrics(stream?.metrics ?? []));
const alertAvailability = $derived(alertsAvailability(metricMap));
const alertRows = $derived(buildAlertRows(metricMap));
const serviceRows = $derived(buildServiceRows(metricMap, evalOpts));
const hostResources = $derived(buildHostResources(metricMap, evalOpts));
const certAvailability = $derived(certsAvailability(metricMap, evalOpts));
const certRows = $derived(buildCertRows(metricMap, evalOpts));
const pipelines = $derived(buildPipelines(metricMap, evalOpts));
const attentionItems = $derived(
	buildAttention({
		metrics: metricMap,
		streamState: stream?.state ?? "idle",
		snapshotTime: stream?.snapshotTime || null,
		now,
		lastError: stream?.lastError ?? null,
		maxAgeSeconds,
	}),
);
// A paused, silent or reconnecting screen speaks of the reading it has, not of now.
const asOf = $derived.by(() => {
	const time = stream?.snapshotTime;
	if (!time) return null;
	const current =
		!paused && stream?.state === "live" && !freshness(time, now).stale;
	return current ? null : formatLocalTime(time);
});
</script>

<svelte:head>
	<title>System Monitor - Alt</title>
</svelte:head>

<div class="a-page monitor">
	{#if stream}
		<MonitorHeader
			bind:window
			bind:step
			streamState={stream.state}
			snapshotTime={stream.snapshotTime}
			{now}
			lastError={stream.lastError}
			onTogglePause={togglePause}
			{paused}
		/>

		<MonitorErrorBanner
			metrics={stream.metrics}
			streamState={stream.state}
			lastError={stream.lastError}
		/>

		<AttentionSummary
			items={attentionItems}
			{serviceRows}
			{alertRows}
			alertsAvailable={alertAvailability.available}
			{asOf}
			received={Boolean(stream.snapshotTime)}
		/>

		<AlertsPanel
			rows={alertRows}
			{now}
			availability={alertAvailability}
		/>

		<div id="edge">
			<Section title="Edge">
				<GoldenSignalsRow metrics={metricMap} {evalOpts} />
				<SLOBurnPanel metrics={metricMap} {evalOpts} />
			</Section>
		</div>

		<ServiceREDTable metrics={metricMap} rows={serviceRows} />

		<HostResources metrics={metricMap} resources={hostResources} />

		<CertificatesPanel rows={certRows} availability={certAvailability} />

		<PipelinesPanel {pipelines} />
	{/if}
</div>

<style>
	/* The panels still read these names. */
	.monitor {
		--obs-good: var(--alt-success);
		--obs-warn: var(--alt-warning);
		--obs-critical: var(--alt-error);
		--obs-muted: var(--alt-slate);
		--obs-rule: var(--surface-border);
		--obs-rule-strong: var(--surface-border);
		--obs-spark-stroke: var(--alt-charcoal);
		--obs-spark-threshold: var(--alt-warning);
		min-width: 0;
	}
</style>
