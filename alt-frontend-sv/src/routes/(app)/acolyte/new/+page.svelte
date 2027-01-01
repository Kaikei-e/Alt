<script lang="ts">
import { createReport, startReportRun } from "#lib/connect/acolyte.js";
import { createAndAutostart } from "#lib/connect/acolyteAutostart.js";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import TextField from "#lib/ui/TextField.svelte";
import { goto } from "$app/navigation";

let title = $state("");
let reportType = $state("weekly_briefing");
let topic = $state("");

keepDraft(
	() => "report:title",
	() => title,
	(text) => {
		title = text;
	},
);
keepDraft(
	() => "report:topic",
	() => topic,
	(text) => {
		topic = text;
	},
);
let submitting = $state(false);
let error = $state<string | null>(null);
let titleError = $state<string | null>(null);
let titleEl = $state<HTMLInputElement | HTMLTextAreaElement | null>(null);

const reportTypes = [
	{
		value: "weekly_briefing",
		label: "Weekly Briefing",
		desc: "The past week in one report",
	},
	{
		value: "market_analysis",
		label: "Market Analysis",
		desc: "Trends, sentiment and outlook for a sector",
	},
	{
		value: "tech_review",
		label: "Technology Review",
		desc: "What is new and what it changes",
	},
	{ value: "custom", label: "Custom", desc: "You describe it below" },
] as const;

function openReport(url: string) {
	dropDraft("report:title");
	dropDraft("report:topic");
	return goto(url);
}

async function handleSubmit() {
	if (!title.trim()) {
		titleError = "Give the report a title.";
		titleEl?.focus();
		return;
	}
	submitting = true;
	error = null;
	const scope: Record<string, string> = {};
	if (topic.trim()) scope.topic = topic.trim();
	const result = await createAndAutostart(
		{ createReport, startReportRun, goto: openReport },
		title.trim(),
		reportType,
		scope,
	);
	if (!result.ok && !result.reportId) {
		// createReport itself failed — stay on /new and surface the error.
		error = result.error ?? "";
	}
	submitting = false;
}
</script>

<svelte:head>
	<title>New report - Alt</title>
</svelte:head>

<div class="a-page new">
	<BackHeader label="Acolyte Reports" href="/acolyte" />
	<ScreenHeader title="New report" plain />

	<form
		novalidate
		onsubmit={(e) => {
			e.preventDefault();
			void handleSubmit();
		}}
	>
		<TextField
			label="Title"
			autocomplete="off"
			bind:value={title}
			bind:element={titleEl}
			error={titleError ?? undefined}
			oninput={() => {
				titleError = null;
			}}
		/>

		<fieldset>
			<legend class="t-section">Type</legend>
			{#each reportTypes as rt}
				<label class="type">
					<input type="radio" name="report-type" value={rt.value} bind:group={reportType} />
					<span class="t-section">{rt.label}</span>
					<span class="t-meta slate">{rt.desc}</span>
				</label>
			{/each}
		</fieldset>

		<TextField
			label="What should it cover?"
			hint="Alt plans the sections from this."
			multiline
			rows={3}
			bind:value={topic}
		/>

		{#if error !== null}
			<div>
				<Notice tone="bad">Could not create the report. What you wrote is still here.</Notice>
				{#if error}
					<details class="t-meta slate">
						<summary>Details</summary>
						<p>{error}</p>
					</details>
				{/if}
			</div>
		{/if}

		<div class="actions">
			<Button type="submit" busy={submitting} busyLabel="Creating…">Create report</Button>
			<Button variant="quiet" href="/acolyte">Cancel</Button>
		</div>
	</form>
</div>

<style>
	.new {
		max-width: var(--measure);
	}
	@media (width < 64rem) {
		.new {
			max-width: none;
		}
	}
	/* One rule between the way back and the screen's name is enough. */
	.new > :global(.a-back + .a-screen) {
		border-bottom: 0;
	}
	form {
		display: grid;
		gap: var(--space-5);
		padding-top: var(--space-4);
	}
	legend {
		width: 100%;
		padding-bottom: var(--space-2);
		border-bottom: var(--rule-head) solid var(--alt-charcoal);
	}
	.type {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		column-gap: var(--space-3);
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		cursor: pointer;
	}
	.type input {
		grid-row: 1 / 3;
		align-self: start;
		width: var(--space-4);
		height: var(--space-4);
		margin-top: var(--space-1);
		accent-color: var(--alt-charcoal);
	}
	.actions {
		display: grid;
		gap: var(--space-2);
		justify-items: start;
	}
	.actions > :global(.a-btn:not(.a-btn--quiet)) {
		justify-self: stretch;
	}
	details p {
		overflow-wrap: anywhere;
	}
</style>
