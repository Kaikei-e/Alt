<script lang="ts">
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import { formatValue } from "./format";
import { type Pipelines, type Severity, THRESHOLDS } from "./model";
import { stateOf } from "./words";

let {
	pipelines,
}: {
	pipelines: Pipelines;
} = $props();

const redisSeverity = $derived.by((): Severity => {
	if (pipelines.redisUp === null) return "nodata";
	return pipelines.redisUp ? "ok" : "crit";
});

function formatAge(sec: number | null): string {
	if (sec === null || !Number.isFinite(sec)) return "No data";
	const s = Math.max(0, Math.round(sec));
	if (s < 60) return `${s}s`;
	if (s < 3600) {
		const m = Math.floor(s / 60);
		const rem = s % 60;
		return rem > 0 ? `${m}m ${rem}s (${s}s)` : `${m}m (${s}s)`;
	}
	const h = Math.floor(s / 3600);
	const m = Math.floor((s % 3600) / 60);
	return `${h}h ${m}m (${s}s)`;
}
</script>

<div id="pipelines">
	<Section title="Queues">
		<p class="t-meta slate note">
			backlog age {THRESHOLDS.backlogAge.display} · outbox failed (24h) {THRESHOLDS.outboxFailed.display}
		</p>
		<ul>
			<li>
				<Status {...stateOf(redisSeverity)} />
				<span class="t-ui">mq-hub Redis connection</span>
				<span class="t-ui num">{pipelines.redisUp === null ? "No data" : pipelines.redisUp ? "up" : "down"}</span>
			</li>
			<li>
				<span></span>
				<span class="t-ui">Push delivery pending</span>
				<span class="t-ui num">{pipelines.pushPending !== null ? Math.round(pipelines.pushPending) : "No data"}</span>
			</li>
			<li>
				<Status {...stateOf(pipelines.outboxSeverity)} />
				<span class="t-ui">Harvester outbox failed (24h)</span>
				<span class="t-ui num">{pipelines.outboxFailed24h !== null ? Math.round(pipelines.outboxFailed24h) : "No data"}</span>
			</li>
		</ul>

		<h3 class="t-section">Queue backlog oldest age</h3>
		{#if !pipelines.backlogAvailable}
			<p class="t-meta slate note">No data: queue backlog unavailable{pipelines.backlogReason ? ` (${pipelines.backlogReason})` : ""}</p>
		{:else if pipelines.backlog.length === 0}
			<p class="t-meta slate note">No queue backlogs reported.</p>
		{:else}
			<ul>
				{#each pipelines.backlog as b (`${b.job}-${b.queue}`)}
					<li>
						<Status {...stateOf(b.severity)} />
						<span class="name"><span class="t-code">{b.queue}</span><span class="t-code slate">{b.job}</span></span>
						<span class="t-ui num">{formatAge(b.oldestAgeSeconds)}</span>
					</li>
				{/each}
			</ul>
		{/if}

		<h3 class="t-section">Publish rate by stream</h3>
		{#if !pipelines.publishRateAvailable}
			<p class="t-meta slate note">No data: publish rate unavailable{pipelines.publishRateReason ? ` (${pipelines.publishRateReason})` : ""}</p>
		{:else if pipelines.publishByTopic.length === 0}
			<p class="t-meta slate note">No active publish streams.</p>
		{:else}
			<ul>
				{#each pipelines.publishByTopic as t (t.topic)}
					<li>
						<span></span>
						<span class="t-code">{t.topic}</span>
						<span class="t-ui num">{formatValue(t.rate, "msg/s")} msg/s</span>
					</li>
				{/each}
			</ul>
		{/if}
	</Section>
</div>

<style>
	.note {
		padding: var(--space-2) 0;
		overflow-wrap: anywhere;
	}
	h3 {
		margin-top: var(--space-5);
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
	.name {
		display: grid;
	}
</style>
