<script lang="ts">
import {
	RangeWindow,
	Step,
} from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import {
	clampStep,
	optToStepEnum,
	type StepOpt,
	stepEnumToOpt,
	validSteps,
	type WindowOpt,
	windowEnumToOpt,
} from "./model";

let {
	window = $bindable(RangeWindow.RANGE_WINDOW_1H),
	step = $bindable(Step.STEP_30S),
}: {
	window?: RangeWindow;
	step?: Step;
} = $props();

const windows: Array<{ value: RangeWindow; label: WindowOpt }> = [
	{ value: RangeWindow.RANGE_WINDOW_5M, label: "5m" },
	{ value: RangeWindow.RANGE_WINDOW_15M, label: "15m" },
	{ value: RangeWindow.RANGE_WINDOW_1H, label: "1h" },
	{ value: RangeWindow.RANGE_WINDOW_6H, label: "6h" },
	{ value: RangeWindow.RANGE_WINDOW_24H, label: "24h" },
];

const steps: Array<{ value: Step; label: StepOpt }> = [
	{ value: Step.STEP_15S, label: "15s" },
	{ value: Step.STEP_30S, label: "30s" },
	{ value: Step.STEP_1M, label: "1m" },
	{ value: Step.STEP_5M, label: "5m" },
];

const allowedSteps = $derived(validSteps(windowEnumToOpt(window)));

function stepDisabled(s: StepOpt): boolean {
	return !allowedSteps.includes(s);
}

function selectWindow(nextWindow: RangeWindow, label: WindowOpt) {
	const nextStepOpt = clampStep(label, stepEnumToOpt(step));
	step = optToStepEnum(nextStepOpt);
	window = nextWindow;
}
</script>

<div class="picker" role="group" aria-label="Time range">
	<fieldset>
		<legend class="sr-only">Window</legend>
		<div class="a-seg">
		{#each windows as w (w.value)}
			<label class="seg" class:active={window === w.value}>
				<input
					type="radio"
					name="monitor-window"
					value={w.value}
					checked={window === w.value}
					onchange={() => selectWindow(w.value, w.label)}
				/>
				<span>{w.label}</span>
			</label>
		{/each}
		</div>
	</fieldset>
	<fieldset>
		<legend class="sr-only">Step</legend>
		<div class="a-seg">
		{#each steps as s (s.value)}
			{@const disabled = stepDisabled(s.label)}
			<label
				class="seg"
				class:active={step === s.value}
				class:disabled={disabled}
			>
				<input
					type="radio"
					name="monitor-step"
					value={s.value}
					checked={step === s.value}
					{disabled}
					onchange={() => {
						if (!disabled) step = s.value;
					}}
				/>
				<span>{s.label}</span>
			</label>
		{/each}
		</div>
	</fieldset>
</div>

<style>
	.picker {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2) var(--space-3);
		min-width: 0;
		max-width: 100%;
	}
	fieldset {
		min-width: 0;
		max-width: 100%;
	}
	.seg {
		position: relative;
		cursor: pointer;
	}
	input {
		position: absolute;
		top: 0;
		left: 0;
		width: 1px;
		height: 1px;
		opacity: 0;
	}
	.seg.active {
		background: var(--alt-charcoal);
		color: var(--surface-bg);
	}
	.seg.disabled {
		color: var(--alt-slate);
		cursor: default;
		text-decoration: line-through;
	}
	.seg:has(input:focus-visible) {
		outline: var(--rule-focus) solid var(--alt-pencil);
		outline-offset: 2px;
	}
</style>
