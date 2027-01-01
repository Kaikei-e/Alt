<script lang="ts">
import { onMount, tick } from "svelte";
import Button from "#lib/ui/Button.svelte";
import Figure from "#lib/ui/Figure.svelte";
import { pluralize } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Status from "#lib/ui/Status.svelte";

interface SystemStats {
	memory: {
		used: number;
		total: number;
		percent: number;
		/** Set when `free` could not be read; the numbers are then zeros. */
		error?: string;
	};
	cpu: {
		percent: number;
	};
	gpu?: {
		available: boolean;
		error?: string;
		gpus?: Array<{
			index?: string;
			name: string;
			utilization: number;
			memory_percent: number;
			temperature: number;
		}>;
	};
	hanging_count: number;
	top_processes: Array<{
		pid: string;
		name: string;
		cpu_percent: number;
		memory_mb: number;
	}>;
}

function isSystemStats(data: unknown): data is SystemStats {
	if (typeof data !== "object" || data === null) return false;
	const candidate = data as Record<string, unknown>;
	return (
		typeof candidate.memory === "object" &&
		candidate.memory !== null &&
		typeof candidate.cpu === "object" &&
		candidate.cpu !== null &&
		typeof candidate.hanging_count === "number" &&
		Array.isArray(candidate.top_processes)
	);
}

let stats = $state<SystemStats | null>(null);
// Live only once figures have arrived: an open stream says nothing yet.
let live = $state(false);
let closed = $state(false);
let retrying = $state(false);
let retryCount = $state(0);
let heading = $state<HTMLElement | null>(null);
let evtSource: EventSource | null = null;
const MAX_RECONNECT_DISPLAY = 5;

function connect() {
	evtSource?.close();
	const source = new EventSource("/sse/dashboard/stream");
	evtSource = source;
	closed = false;

	source.onmessage = async (event) => {
		try {
			const data: unknown = JSON.parse(event.data);
			if (!isSystemStats(data)) {
				console.error("Received malformed SSE stats payload:", data);
				return;
			}
			stats = data;
		} catch (e) {
			console.error("Failed to parse SSE data:", e);
			return;
		}
		const asked = retrying;
		live = true;
		retrying = false;
		retryCount = 0;
		// The Retry button leaves with the failure.
		await tick();
		if (asked && document.activeElement === document.body) heading?.focus();
	};

	source.onerror = () => {
		live = false;
		retrying = false;
		retryCount = Math.min(retryCount + 1, MAX_RECONNECT_DISPLAY);
		// A refused stream is closed for good; the browser will not try again.
		closed = source.readyState === 2;
	};
}

function reconnect() {
	retrying = true;
	connect();
}

onMount(() => {
	connect();
	return () => evtSource?.close();
});

const gaveUp = $derived(closed || retryCount >= MAX_RECONNECT_DISPLAY);
const retryable = $derived(gaveUp || retrying);
const connection = $derived.by(() => {
	if (live) return { tone: "ok" as const, label: "Connected" };
	if (gaveUp) return { tone: "bad" as const, label: "Disconnected" };
	if (retryCount > 0) {
		return {
			tone: "warn" as const,
			label: `Reconnecting (${retryCount}/${MAX_RECONNECT_DISPLAY})`,
		};
	}
	return { tone: "none" as const, label: "Connecting" };
});
const summary = $derived.by(() => {
	if (!stats) return "";
	const memory = stats.memory.error
		? "memory not read"
		: `memory ${stats.memory.percent.toFixed(1)}%`;
	const hanging = stats.hanging_count
		? pluralize(stats.hanging_count, "hanging process", "hanging processes")
		: "no hanging processes";
	const now = `CPU ${stats.cpu.percent.toFixed(1)}%, ${memory}, ${hanging}.`;
	return live ? now : `Last received: ${now}`;
});

const gigabytes = (bytes: number) => (bytes / 1073741824).toFixed(2);
</script>

<Section title="System Monitor (real-time)" bind:heading>
	<p class="status"><Status {...connection} /></p>

	{#if stats}
		{#if !live}
			<Notice tone="warn">
				The connection was lost. These are the last figures received.
				{#snippet action()}
					{#if retryable}
						<Button variant="quiet" busy={retrying} onclick={reconnect}>Retry</Button>
					{/if}
				{/snippet}
			</Notice>
		{/if}

		<p class="summary t-title">{summary}</p>
		<div class="a-figs">
			<Figure label="CPU usage" value="{stats.cpu.percent.toFixed(1)}%" />
			<Figure
				label="Memory usage"
				value={stats.memory.error ? "—" : `${stats.memory.percent.toFixed(1)}%`}
				compare={stats.memory.error ? "Could not read memory" : `${gigabytes(stats.memory.used)} GB / ${gigabytes(stats.memory.total)} GB`}
			/>
			<Figure label="Hanging processes" value={String(stats.hanging_count)} compare="spawn_main / fork" />
		</div>

		{#if stats.gpu?.available && stats.gpu.gpus?.length}
			<h3 class="t-section">GPU information</h3>
			{#each stats.gpu.gpus as gpu, i (gpu.index ?? i)}
				<h4 class="t-ui">{gpu.name}</h4>
				<div class="a-figs">
					<Figure label="Utilization" value="{gpu.utilization}%" />
					<Figure label="Memory" value="{gpu.memory_percent}%" />
					<Figure label="Temperature" value="{gpu.temperature}°C" />
				</div>
			{/each}
		{:else if stats.gpu?.error && stats.gpu.error !== "nvidia-smi not found"}
			<Notice tone="warn">Could not read the GPU (<span class="t-code">{stats.gpu.error}</span>).</Notice>
		{/if}

		<h3 class="t-section">Top processes</h3>
		<p class="t-meta slate">{pluralize(stats.top_processes.length, "process", "processes")} monitored</p>
		<table class="a-table">
			<thead>
				<tr>
					<th scope="col">PID</th>
					<th scope="col">Name</th>
					<th scope="col" class="r">CPU %</th>
					<th scope="col" class="r">Memory (MB)</th>
				</tr>
			</thead>
			<tbody>
				{#each stats.top_processes.slice(0, 10) as process (process.pid)}
					<tr>
						<td class="num">{process.pid}</td>
						<td class="t-code name">
							{process.name.length > 40 ? `${process.name.substring(0, 40)}...` : process.name}
						</td>
						<td class="r">{process.cpu_percent.toFixed(1)}%</td>
						<td class="r">{process.memory_mb.toFixed(1)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{:else if retryCount > 0 || retrying}
		<StateBlock
			state="error"
			title="Could not connect to the system monitor."
			busy={retrying}
			onretry={retryable ? reconnect : undefined}
		/>
	{:else}
		<StateBlock state="loading" label="Connecting to the system monitor" />
	{/if}
</Section>

<style>
	.status {
		margin-top: var(--space-3);
	}
	.summary {
		margin-top: var(--space-3);
		font-family: var(--font-body);
	}
	.a-figs {
		margin-top: var(--space-5);
	}
	h3 {
		margin-top: var(--space-7);
	}
	h4 {
		margin-top: var(--space-5);
		overflow-wrap: anywhere;
	}
	.a-table {
		margin-top: var(--space-3);
	}
	.name {
		overflow-wrap: anywhere;
	}
</style>
