<script lang="ts">
import { onDestroy } from "svelte";
import type { MetricResult } from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import { useConnectAdminMetrics } from "#lib/hooks/useConnectAdminMetrics.svelte.js";
import { formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import DegradedBanner from "./DegradedBanner.svelte";
import MetricRow from "./MetricRow.svelte";
import ServiceHealthTable from "./ServiceHealthTable.svelte";

const stream = useConnectAdminMetrics();
stream.start();
onDestroy(() => stream.stop());

function byKey(key: string): MetricResult | undefined {
	return stream.metrics.find((m) => m.key === key);
}

// Thresholds are a conservative first pass; tune per service SLO later.
const latencyThreshold = {
	warn: (v: number) => v > 1.0,
	value: 1.0,
	text: "Limit 1000 ms",
	over: "Over limit 1000 ms",
}; // p95 > 1s
const errorRateThreshold = {
	warn: (v: number) => v > 0.01,
	value: 0.01,
	text: "Limit 1%",
	over: "Over limit 1%",
}; // > 1%
const dbPoolThreshold = {
	warn: (v: number) => v > 20,
	text: "Limit 20 connections",
	over: "Over limit 20 connections",
}; // > 20 conns
const recapRequestThreshold = {
	warn: (v: number) => v > 3.0,
	value: 3.0,
	text: "Limit 3000 ms",
	over: "Over limit 3000 ms",
}; // p95 > 3s
const redisThreshold = {
	warn: (v: number) => v < 1,
	text: "Minimum 1",
	over: "Disconnected",
}; // disconnected

const allDegraded = $derived(
	() => stream.metrics.length > 0 && stream.metrics.every((m) => m.degraded),
);

const showBanner = $derived(
	() =>
		allDegraded() ||
		stream.state === "degraded" ||
		stream.state === "connecting",
);
</script>

<section class="observability" aria-label="Admin observability">
	{#if showBanner()}
		<DegradedBanner
			message={stream.state === "connecting"
				? "Connecting to the observability stream…"
				: "Could not keep the observability stream up to date."}
			hint="The stream is retrying in the background."
			detail={stream.lastError ?? undefined}
		/>
	{/if}

	<p class="t-meta slate state" aria-live="polite">
		<Status
			tone={stream.state === "live" && stream.snapshotTime ? "ok" : stream.state === "degraded" ? "warn" : "none"}
			label={stream.state === "live" && stream.snapshotTime
				? "Live"
				: stream.state === "degraded"
					? "Offline"
					: stream.state === "closed"
						? "Stopped"
						: "Connecting"}
		/>
		<span class="num">
			{stream.snapshotTime ? `Last snapshot ${formatTime(stream.snapshotTime)}` : "Awaiting first snapshot…"}
		</span>
	</p>

	<Section title="Golden signals">
		<MetricRow label="HTTP p95 latency" metric={byKey("http_latency_p95")} threshold={latencyThreshold} preferLabel="job" />
		<MetricRow label="HTTP traffic" metric={byKey("http_rps")} preferLabel="job" />
		<MetricRow label="HTTP 5xx ratio" metric={byKey("http_error_ratio")} threshold={errorRateThreshold} preferLabel="job" />
	</Section>
	<Section title="Container resources">
		<MetricRow label="CPU saturation" metric={byKey("cpu_saturation")} preferLabel="name" />
		<MetricRow label="Memory RSS" metric={byKey("memory_rss")} preferLabel="name" />
	</Section>
	<Section title="mq-hub">
		<MetricRow label="Publish rate" metric={byKey("mqhub_publish_rate")} preferLabel="topic" />
		<MetricRow label="Redis connection" metric={byKey("mqhub_redis")} threshold={redisThreshold} />
	</Section>
	<Section title="Recap pipeline">
		<MetricRow label="DB pool in-use" metric={byKey("recap_db_pool_in_use")} threshold={dbPoolThreshold} preferLabel="pool" />
		<MetricRow label="recap-worker RSS" metric={byKey("recap_worker_rss")} />
		<MetricRow label="Request p95" metric={byKey("recap_request_p95")} threshold={recapRequestThreshold} />
		<MetricRow label="Subworker admin job rate" metric={byKey("recap_subworker_admin_success")} preferLabel="status" />
	</Section>
	<Section title="Scraped services">
		<ServiceHealthTable availability={byKey("availability_services")} />
	</Section>
</section>

<style>
	.observability {
		min-width: 0;
	}
	.state {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1) var(--space-3);
		margin-top: var(--space-2);
	}
</style>
