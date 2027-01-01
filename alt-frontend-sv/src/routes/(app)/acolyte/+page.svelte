<script lang="ts">
import { onMount, tick } from "svelte";
import {
	type AcolyteReportSummary,
	listReports,
} from "#lib/connect/acolyte.js";
import Button from "#lib/ui/Button.svelte";
import { formatDate, langOf, pluralize } from "#lib/ui/format.js";
import type { Tone } from "#lib/ui/Mark.svelte";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Status from "#lib/ui/Status.svelte";
import { page } from "$app/state";

// Only a report still being made, or one that failed, says so.
const STATUSES: Record<string, { tone: Tone; label: string }> = {
	pending: { tone: "none", label: "Queued" },
	running: { tone: "none", label: "Writing…" },
	failed: { tone: "bad", label: "Failed" },
};

let reports = $state<AcolyteReportSummary[]>([]);
let hasMore = $state(false);
let loading = $state(true);
let error = $state<string | null>(null);
let deletedNotice = $state<string | null>(null);
let newEl = $state<HTMLElement | null>(null);

async function dismissDeletedNotice() {
	deletedNotice = null;
	await tick();
	newEl?.focus();
}

async function loadReports() {
	loading = true;
	error = null;
	try {
		const result = await listReports(undefined, 50);
		reports = result.reports ?? [];
		hasMore = result.hasMore ?? false;
	} catch (e) {
		error = e instanceof Error ? e.message : String(e);
	} finally {
		loading = false;
	}
}

function lineOf(report: AcolyteReportSummary): string {
	// The type is an identifier such as `weekly_briefing`, so it is spelled out for the reader.
	const type =
		report.reportType === "tech_review"
			? "Technology Review"
			: report.reportType
					.split("_")
					.map((word) => word.charAt(0).toUpperCase() + word.slice(1))
					.join(" ");
	const edition = report.currentVersion
		? `Edition ${report.currentVersion}`
		: "No edition yet";
	return [type, edition, formatDate(report.createdAt)]
		.filter(Boolean)
		.join(" · ");
}

onMount(() => {
	const deleted = page.url.searchParams.get("deleted");
	if (deleted) {
		deletedNotice = deleted;
		const url = new URL(page.url.href);
		url.searchParams.delete("deleted");
		history.replaceState(
			history.state,
			"",
			`${url.pathname}${url.search}${url.hash}`,
		);
	}
	void loadReports();
});
</script>

<svelte:head>
	<title>Acolyte Reports - Alt</title>
</svelte:head>

<div class="a-page">
	<ScreenHeader title="Acolyte Reports">
		{#snippet action()}
			<Button variant="quiet" href="/acolyte/new" bind:element={newEl}>New report</Button>
		{/snippet}
	</ScreenHeader>

	{#if deletedNotice}
		<Notice tone="ok" data-testid="deleted-notice">
			Deleted <span lang={langOf(deletedNotice)}>“{deletedNotice}”</span>
			{#snippet action()}
				<Button variant="quiet" onclick={() => void dismissDeletedNotice()}>Dismiss</Button>
			{/snippet}
		</Notice>
	{/if}

	{#if error}
		<StateBlock state="error" title="Could not load reports." onretry={() => void loadReports()}>
			{#snippet actions()}
				<details>
					<summary>Details</summary>
					<p class="t-meta slate">{error}</p>
				</details>
			{/snippet}
		</StateBlock>
	{:else if loading}
		<StateBlock state="loading" label="Loading your reports" />
	{:else if reports.length === 0}
		<StateBlock
			state="empty"
			title="No reports yet."
			text="Acolyte writes a report on the topic you give it. Start with New report."
		/>
	{:else}
		<ul>
			{#each reports as report (report.reportId)}
				{@const status = STATUSES[report.latestRunStatus]}
				<li>
					<a
						class="a-row report-card"
						href="/acolyte/reports/{report.reportId}"
						data-testid="report-card-{report.reportId}"
					>
						<span class="a-row__main">
							<span class="t-row" lang={langOf(report.title)}>{report.title}</span>
							<span class="t-meta slate a-row__why">{lineOf(report)}</span>
						</span>
						{#if status}
							<span class="a-row__side"><Status tone={status.tone} label={status.label} /></span>
						{/if}
					</a>
				</li>
			{/each}
		</ul>
		<p class="t-meta slate count">
			{hasMore ? `The ${reports.length} newest reports` : pluralize(reports.length, "report")}
		</p>
	{/if}
</div>

<style>
	li {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	li > :global(.a-row) {
		border-bottom: 0;
	}

	.a-page > :global(.a-notice) {
		margin-top: var(--space-3);
	}

	summary {
		min-height: var(--target-min);
		cursor: pointer;
	}

	.count {
		margin-top: var(--space-4);
	}
</style>
