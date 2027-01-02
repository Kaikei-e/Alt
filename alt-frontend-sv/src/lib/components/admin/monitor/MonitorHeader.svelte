<script lang="ts">
import {
	RangeWindow,
	Step,
} from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import type { StreamState } from "#lib/hooks/useConnectAdminMetrics.svelte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Status from "#lib/ui/Status.svelte";
import { formatLocalTime, localTimeZone } from "./format";
import { freshness, stepEnumToOpt, windowEnumToOpt } from "./model";
import TimeRangePicker from "./TimeRangePicker.svelte";

let {
	window = $bindable(RangeWindow.RANGE_WINDOW_1H),
	step = $bindable(Step.STEP_30S),
	streamState,
	snapshotTime,
	now = Date.now(),
	lastError = null,
	onTogglePause,
	paused = false,
	shown,
}: {
	window?: RangeWindow;
	step?: Step;
	streamState: StreamState;
	snapshotTime: string;
	now?: number;
	lastError?: string | null;
	onTogglePause?: () => void;
	paused?: boolean;
	/** The range the values on the screen were asked for. */
	shown?: { window: RangeWindow; step: Step };
} = $props();

const range = (window: RangeWindow, step: Step) =>
	`${windowEnumToOpt(window)} every ${stepEnumToOpt(step)}`;
const later = $derived(
	paused && shown && (shown.window !== window || shown.step !== step)
		? ` · Showing ${range(shown.window, shown.step)} · ${range(window, step)} loads on Resume`
		: "",
);

const tz = localTimeZone();

const indicator = $derived.by(() => {
	if (paused) return { tone: "none" as const, text: "Paused" };
	switch (streamState) {
		case "live":
			return { tone: "ok" as const, text: "Live" };
		case "connecting":
			return { tone: "none" as const, text: "Connecting" };
		case "degraded":
			return { tone: "warn" as const, text: "Degraded" };
		case "closed":
			return { tone: "none" as const, text: "Closed" };
		default:
			return { tone: "none" as const, text: "Idle" };
	}
});

const snapFreshness = $derived(freshness(snapshotTime || null, now));
const freshnessText = $derived.by(() => {
	if (!snapshotTime || snapFreshness.ageSeconds === null) {
		return "Waiting for first snapshot";
	}
	return `Updated ${formatLocalTime(snapshotTime)} · ${snapFreshness.ageSeconds}s ago`;
});
</script>

{#snippet aside()}
	<span class="aside">
		<span aria-live="polite"><Status tone={indicator.tone} label={indicator.text} /></span>
		<span class="t-meta slate num">{freshnessText}</span>
		{#if snapFreshness.stale}
			<span data-testid="stale-badge" aria-label="Snapshot stale"><Status tone="warn" label="Stale" /></span>
		{/if}
		{#if onTogglePause}
			<Button variant="quiet" onclick={onTogglePause}>{paused ? "Resume" : "Pause"}</Button>
		{/if}
	</span>
{/snippet}

{#if isDesktop()}
	<ScreenHeader title="System Monitor" action={aside} />
{:else}
	<BackHeader label="Menu" href="/menu" {aside} />
{/if}

<div class="tools">
	<TimeRangePicker bind:window bind:step />
	<p class="t-meta slate" data-testid="header-timezone">
		Times in {tz}{later}
	</p>
</div>
{#if lastError}
	<p class="t-code slate error" data-testid="header-transport-error">Transport error: {lastError}</p>
{/if}

<style>
	.aside {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: flex-end;
		gap: 0 var(--space-3);
		min-width: 0;
	}
	.tools {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2) var(--space-4);
		margin-top: var(--space-3);
	}
	.error {
		margin-top: var(--space-2);
		overflow-wrap: anywhere;
	}
</style>
