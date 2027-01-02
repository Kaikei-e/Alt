<script lang="ts">
import type { ActionFailure as Failure } from "#lib/hooks/actionFailure.js";
import Button from "#lib/ui/Button.svelte";
import Section from "#lib/ui/Section.svelte";
import ActionFailure from "./ActionFailure.svelte";
import ArmedConfirm from "./ArmedConfirm.svelte";

type Args = [
	mode: string,
	fromVersion: string,
	toVersion: string,
	rangeStart?: string,
	rangeEnd?: string,
];

let {
	onStart,
	inFlight = false,
	starting = false,
	failure = null,
	ondismiss,
}: {
	onStart: (...args: Args) => void;
	inFlight?: boolean;
	starting?: boolean;
	failure?: Failure | null;
	ondismiss?: () => void;
} = $props();

let mode = $state("dry_run");
let fromVersion = $state("");
let toVersion = $state("");
let rangeStart = $state("");
let rangeEnd = $state("");

const modes = [
	{ value: "dry_run", label: "Dry run" },
	{ value: "user_subset", label: "User subset" },
	{ value: "time_range", label: "Time range" },
	{ value: "full", label: "Full" },
];
const modeName = $derived(
	modes.find((m) => m.value === mode)?.label.toLowerCase(),
);

const showRange = $derived(mode === "time_range");
const canSubmit = $derived(
	!inFlight &&
		fromVersion.trim() !== "" &&
		toVersion.trim() !== "" &&
		(!showRange || (rangeStart.trim() !== "" && rangeEnd.trim() !== "")),
);

// What was on the form when it was asked, so later typing cannot change what is confirmed.
let pending = $state<Args>();
let heading = $state<HTMLElement | null>(null);
let startButton = $state<HTMLElement | null>(null);

const handleSubmit = () => {
	if (!canSubmit) return;
	const args: Args = [
		mode,
		fromVersion.trim(),
		toVersion.trim(),
		showRange ? rangeStart.trim() : undefined,
		showRange ? rangeEnd.trim() : undefined,
	];
	// A dry run projects nothing, so there is nothing to undo.
	if (mode === "dry_run") onStart(...args);
	else pending = args;
};
</script>

<Section title="Start a reprojection" bind:heading data-role="reproject-actions">
	<ActionFailure {failure} {ondismiss} />
	<div class="form">
		<div class="a-field">
			<label for="reproject-mode">Mode</label>
			<select id="reproject-mode" class="a-input" bind:value={mode} disabled={inFlight}>
				{#each modes as m (m.value)}
					<option value={m.value}>{m.label}</option>
				{/each}
			</select>
		</div>
		<div class="a-field">
			<label for="reproject-from-version">From version</label>
			<input id="reproject-from-version" class="a-input" placeholder="e.g. v1" bind:value={fromVersion} disabled={inFlight} />
		</div>
		<div class="a-field">
			<label for="reproject-to-version">To version</label>
			<input id="reproject-to-version" class="a-input" placeholder="e.g. v2" bind:value={toVersion} disabled={inFlight} />
		</div>
		{#if showRange}
			<div class="a-field">
				<label for="reproject-range-start">Range start (RFC3339)</label>
				<input id="reproject-range-start" class="a-input" placeholder="2026-03-01T00:00:00Z" bind:value={rangeStart} disabled={inFlight} />
			</div>
			<div class="a-field">
				<label for="reproject-range-end">Range end (RFC3339)</label>
				<input id="reproject-range-end" class="a-input" placeholder="2026-03-18T00:00:00Z" bind:value={rangeEnd} disabled={inFlight} />
			</div>
		{/if}
	</div>
	<div class="act">
		{#if pending}
			<ArmedConfirm
				title={`Start a ${modeName} reprojection?`}
				text={`${pending[1]} to ${pending[2]}.${pending[3] ? ` Events ${pending[3]} to ${pending[4]}.` : ""} It writes the new version; the live one stays until you swap.`}
				confirmLabel={`Start ${modeName} reprojection`}
				returnTo={() => startButton}
				disabled={inFlight}
				onconfirm={() => {
					if (!pending) return;
					onStart(...pending);
					pending = undefined;
					heading?.focus();
				}}
				oncancel={() => (pending = undefined)}
			/>
		{:else}
			<Button variant="secondary" bind:element={startButton} busy={starting} busyLabel="Starting…" aria-disabled={!canSubmit || undefined} onclick={handleSubmit}>
				Start reprojection
			</Button>
		{/if}
	</div>
</Section>

<style>
	.form {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-4);
		padding-top: var(--space-3);
	}
	.act {
		margin-top: var(--space-4);
	}
	@media (width >= 64rem) {
		.form {
			grid-template-columns: repeat(3, minmax(0, 1fr));
		}
	}
</style>
