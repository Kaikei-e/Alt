<script lang="ts">
import { onDestroy, onMount, tick } from "svelte";
import EditionSheet from "#lib/components/acolyte/EditionSheet.svelte";
import ReportSection from "#lib/components/acolyte/ReportSection.svelte";
import { humanize } from "#lib/components/acolyte/report-format.js";
import {
	type AcolyteReport,
	type AcolyteRun,
	type AcolyteSection,
	type AcolyteVersionSummary,
	deleteReport,
	getReport,
	getRunStatus,
	isFailedPrecondition,
	isNotFound,
	listReportVersions,
	rerunSection,
	startReportRun,
} from "#lib/connect/acolyte.js";
import { resolveResumeIntent } from "#lib/connect/acolyteAutostartParams.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import Confirm from "#lib/ui/Confirm.svelte";
import { formatDate, langOf, pluralize } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Status from "#lib/ui/Status.svelte";
import { goto } from "$app/navigation";
import { page } from "$app/state";

type RunStatus = "pending" | "running" | "succeeded" | "failed" | "cancelled";
type TerminalStatus = Extract<RunStatus, "succeeded" | "failed" | "cancelled">;

const POLL_INTERVAL_MS = 3000;
const TERMINAL_STATUSES: ReadonlySet<TerminalStatus> = new Set([
	"succeeded",
	"failed",
	"cancelled",
]);

function isTerminalStatus(status: string): status is TerminalStatus {
	return (TERMINAL_STATUSES as ReadonlySet<string>).has(status);
}

let report = $state<AcolyteReport | null>(null);
let sections = $state<AcolyteSection[]>([]);
let versions = $state<AcolyteVersionSummary[]>([]);
let loading = $state(true);
let loadFailed = $state(false);
let failure = $state<{
	title: string;
	detail?: string;
	retry?: () => void;
} | null>(null);
let noticeDismissed = $state(false);
let showBrief = $state(false);
let showHistory = $state(false);
let rootEl = $state<HTMLElement | null>(null);
let deleteButton = $state<HTMLElement | null>(null);
let activeSection = $state<string | null>(null);

let activeRunId = $state<string | null>(null);
let runStatus = $state<RunStatus | null>(null);
let pendingUpdate = $state(false);
let pollTimer: ReturnType<typeof setInterval> | null = null;

let confirmingDelete = $state(false);
let deleting = $state(false);
let rerunningKey = $state<string | null>(null);

const isGenerating = $derived(
	runStatus === "pending" || runStatus === "running",
);

const currentSection = $derived(
	sections.find((s) => s.sectionKey === activeSection) ?? sections[0],
);
const edition = $derived(report?.currentVersion ?? 0);

const scopeEntries = $derived.by<Array<[string, string]>>(() => {
	const s = report?.scope ?? {};
	const order = ["topic", "time_range", "entities", "exclude"];
	const known = order
		.filter((k) => s[k])
		.map((k) => [k, s[k]] as [string, string]);
	const extras = Object.entries(s)
		.filter(([k, v]) => !order.includes(k) && k !== "report_type" && v)
		.sort(([a], [b]) => a.localeCompare(b));
	return [...known, ...extras];
});

// Checks are sent without waiting for the last, so an old watch can still answer.
let watch = 0;

function stopPolling() {
	watch++;
	if (pollTimer !== null) {
		clearInterval(pollTimer);
		pollTimer = null;
	}
}

function startPolling(runId: string) {
	stopPolling();
	activeRunId = runId;
	runStatus = "pending";
	const mine = watch;
	pollTimer = setInterval(async () => {
		try {
			const { run } = await getRunStatus(runId);
			if (mine !== watch) return;
			runStatus = run.runStatus as RunStatus;
			if (isTerminalStatus(run.runStatus)) {
				stopPolling();
				if (run.runStatus === "succeeded") {
					pendingUpdate = true;
					noticeDismissed = false;
				} else if (run.runStatus === "failed") {
					failure = {
						title: "Could not generate a new edition.",
						detail: run.failureMessage,
					};
				} else {
					failure = { title: "Could not finish: the run was cancelled." };
				}
				activeRunId = null;
				stripAutostartParamsFromUrl();
			}
		} catch (e) {
			if (mine !== watch) return;
			stopPolling();
			activeRunId = null;
			runStatus = null;
			failure = isNotFound(e)
				? { title: "Could not follow the run: it is gone." }
				: {
						title: "Could not check on the run. It may still be running.",
						detail: messageOf(e),
						retry: () => {
							failure = null;
							startPolling(runId);
							void focusTitle();
						},
					};
		}
	}, POLL_INTERVAL_MS);
}

let lastActiveRun = $state<AcolyteRun | undefined>(undefined);

function messageOf(e: unknown): string | undefined {
	return e instanceof Error ? e.message : undefined;
}

// What held the focus has left the screen, so the title takes it.
async function focusTitle() {
	await tick();
	if (document.activeElement && document.activeElement !== document.body)
		return;
	rootEl?.querySelector<HTMLElement>("h1")?.focus();
}

async function loadReport() {
	const id = page.params.id;
	if (!id) return;
	loading = true;
	loadFailed = false;
	try {
		const [rpt, ver] = await Promise.all([
			getReport(id),
			listReportVersions(id, undefined, 30),
		]);
		report = rpt.report ?? null;
		sections = rpt.sections ?? [];
		versions = ver.versions ?? [];
		lastActiveRun = rpt.activeRun;
		if (sections[0] && !activeSection) {
			activeSection = sections[0].sectionKey;
		}
	} catch (e) {
		if (report) {
			failure = {
				title: "Could not refresh this report.",
				detail: messageOf(e),
			};
		} else {
			loadFailed = true;
		}
	} finally {
		loading = false;
	}
}

async function retryLoad() {
	await loadReport();
	if (report) await focusTitle();
}

async function handleGenerate() {
	if (!report || isGenerating) return;
	try {
		failure = null;
		const { runId } = await startReportRun(report.reportId);
		startPolling(runId);
	} catch (e) {
		// A run in progress, a cooldown and a bad brief share one code; only the text tells them apart.
		failure = { title: "Could not start a new edition.", detail: messageOf(e) };
	}
}

async function handleRerun(key: string) {
	if (!report || rerunningKey) return;
	rerunningKey = key;
	failure = null;
	try {
		await rerunSection(report.reportId, key);
		await loadReport();
	} catch (e) {
		failure = {
			title: "Could not rerun this section.",
			detail: messageOf(e),
		};
	} finally {
		rerunningKey = null;
	}
}

function refreshAfterUpdate() {
	pendingUpdate = false;
	void loadReport();
	void focusTitle();
}

function dismissUpdate() {
	noticeDismissed = true;
	void focusTitle();
}

function requestDelete() {
	if (isGenerating || deleting) return;
	confirmingDelete = true;
	failure = null;
}

function cancelDelete() {
	confirmingDelete = false;
}

async function confirmDelete() {
	if (!report || deleting) return;
	deleting = true;
	try {
		await deleteReport(report.reportId);
		const title = encodeURIComponent(report.title);
		await goto(`/acolyte?deleted=${title}`);
	} catch (e) {
		deleting = false;
		confirmingDelete = false;
		failure = isFailedPrecondition(e)
			? {
					title:
						"Could not delete while generation is in progress. Wait for it to finish.",
				}
			: { title: "Could not delete this report.", detail: messageOf(e) };
		await tick();
		deleteButton?.focus();
	}
}

function stripAutostartParamsFromUrl() {
	const id = page.params.id;
	if (!id) return;
	const search = page.url.search;
	if (!search) return;
	if (!/(?:^|[?&])(?:run|autostart_failed)=/.test(search)) return;
	void goto(`/acolyte/reports/${id}`, {
		replace: true,
		reset: false,
	});
}

onMount(async () => {
	await loadReport();
	const intent = resolveResumeIntent(
		new URLSearchParams(page.url.search),
		lastActiveRun,
	);
	if (intent.kind === "resume") {
		startPolling(intent.runId);
	} else if (intent.kind === "autostart-failed") {
		failure = {
			title:
				"Could not start the first edition automatically. Select Generate to retry.",
		};
	}
});

onDestroy(stopPolling);
</script>

<svelte:head>
	<title>{report ? `${report.title} - Alt` : "Report - Alt"}</title>
</svelte:head>

<div class="a-page" bind:this={rootEl}>
	<BackHeader label="Acolyte Reports" href="/acolyte">
		{#snippet aside()}
			{#if edition > 0}<span class="t-meta slate">Edition {edition}</span>{/if}
		{/snippet}
	</BackHeader>

	{#if !report && loading}
		<StateBlock state="loading" label="Loading this report" testId="detail-loading" />
	{:else if !report || loadFailed}
		<StateBlock
			state="error"
			title="Could not load this report."
			text="Nothing was changed."
			onretry={() => void retryLoad()}
		/>
	{:else}
		<div class="layout">
			{#if sections.length > 0}
				<nav class="contents" aria-label="Sections">
					<ul>
						{#each sections as sec (sec.sectionKey)}
							<li>
								<button
									type="button"
									aria-current={currentSection?.sectionKey === sec.sectionKey ? "true" : undefined}
									onclick={() => (activeSection = sec.sectionKey)}
								>
									<span class="t-ui">{humanize(sec.sectionKey)}</span>
									<span class="t-meta slate">v{sec.currentVersion}</span>
								</button>
							</li>
						{/each}
					</ul>
				</nav>
			{/if}

			<header>
				<p class="t-meta slate">
					{[humanize(report.reportType), formatDate(report.createdAt)].filter(Boolean).join(" · ")}
				</p>
				<h1 class="t-title" lang={langOf(report.title)} tabindex="-1">{report.title}</h1>
				{#if pendingUpdate && noticeDismissed}
					<div class="a-acts updated">
						<Status tone="ok" label="Updated" />
						<Button variant="quiet" onclick={refreshAfterUpdate}>Refresh</Button>
					</div>
				{/if}
			</header>

			<div class="side">
				{#if confirmingDelete}
					<Confirm
						title="Delete this report?"
						text={edition > 1
							? `All ${pluralize(edition, "edition")} will be gone for good.`
							: edition === 1
								? "Its one edition will be gone for good."
								: "It will be gone for good."}
						confirmLabel="Delete report"
						busy={deleting}
						busyLabel="Deleting…"
						returnTo={() => deleteButton}
						onconfirm={() => void confirmDelete()}
						oncancel={cancelDelete}
					/>
				{:else}
					<div class="actions">
						<Button variant="quiet" busy={isGenerating} onclick={() => void handleGenerate()}>
							<span>{#if isGenerating}Generating…{:else}Generate{#if edition > 0}<span class="wide-words">{" "}new edition</span>{/if}{/if}</span>
						</Button>
						<Button
							variant="quiet"
							aria-expanded={showBrief}
							onclick={() => (showBrief = !showBrief)}
						>
							Brief
						</Button>
						<Button variant="quiet" onclick={() => (showHistory = true)}>
							<span>History{#if edition > 0}<span class="wide-words">, {pluralize(edition, "edition")}</span>{/if}</span>
						</Button>
						<Button
							variant="quiet"
							bind:element={deleteButton}
							disabled={isGenerating}
							onclick={requestDelete}
						>
							Delete
						</Button>
					</div>
				{/if}

				{#if showBrief}
					<div class="brief">
						{#if scopeEntries.length === 0}
							<p class="t-meta slate">No brief was recorded for this report.</p>
						{:else}
							<dl>
								{#each scopeEntries as [key, value] (key)}
									<dt class="t-meta slate">{humanize(key)}</dt>
									<dd class="t-body" lang={langOf(value)}>{value}</dd>
								{/each}
							</dl>
						{/if}
					</div>
				{/if}
			</div>

			<div class="main">
				{#if failure}
					<div class="notice">
						<Notice tone="bad" data-testid="report-failure">
							{failure.title}
							{#snippet action()}
								{#if failure?.retry}
									<Button variant="quiet" onclick={failure.retry}>Retry</Button>
								{/if}
							{/snippet}
						</Notice>
						{#if failure.detail}
							<details>
								<summary class="t-ui">Details</summary>
								<p class="t-meta slate">{failure.detail}</p>
							</details>
						{/if}
					</div>
				{/if}

				{#if pendingUpdate && !noticeDismissed}
					<div class="notice">
						<Notice tone="ok" data-testid="update-notice">
							A new edition is ready.
							{#snippet action()}
								<div class="a-acts">
									<Button variant="quiet" onclick={refreshAfterUpdate}>Refresh</Button>
									<Button variant="quiet" onclick={dismissUpdate}>Dismiss</Button>
								</div>
							{/snippet}
						</Notice>
					</div>
				{/if}

				{#if isGenerating}
					<StateBlock state="loading" label="Writing edition {edition + 1}" />
					{#if edition > 0}
						<p class="t-meta slate">Edition {edition} stays here until the new one is ready.</p>
					{/if}
				{/if}

				{#if sections.length === 0 && !isGenerating}
					<StateBlock
						state="empty"
						title="No content yet."
						text="Generate an edition to write its sections."
					/>
				{:else if sections.length > 0}
					<label class="picker">
						<span class="t-section">Section</span>
						<select class="a-input" bind:value={activeSection}>
							{#each sections as sec, i (sec.sectionKey)}
								<option value={sec.sectionKey}>
									{humanize(sec.sectionKey)}, {i + 1} of {sections.length}
								</option>
							{/each}
						</select>
					</label>
					{#if currentSection}
						{#key currentSection.sectionKey}
							<ReportSection
								section={currentSection}
								rerunning={rerunningKey === currentSection.sectionKey}
								locked={isGenerating || rerunningKey !== null}
								onrerun={(key) => void handleRerun(key)}
							/>
						{/key}
					{/if}
				{/if}
			</div>
		</div>

		<EditionSheet open={showHistory} {versions} onclose={() => (showHistory = false)} />
	{/if}
</div>

<style>
	.layout {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		margin-top: var(--space-5);
	}

	.layout > * {
		min-width: 0;
	}

	h1 {
		margin-top: var(--space-1);
		overflow-wrap: anywhere;
	}

	.contents,
	.wide-words {
		display: none;
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0 var(--space-5);
		margin-top: var(--space-3);
	}

	.side :global(.a-confirm) {
		margin-top: var(--space-4);
	}

	.brief {
		margin-top: var(--space-3);
		overflow-wrap: anywhere;
	}

	.updated {
		align-items: center;
	}

	.contents button > span:last-child {
		flex: none;
	}

	dd + dt,
	.notice,
	.picker {
		margin-top: var(--space-3);
	}

	.picker {
		display: grid;
		gap: var(--space-2);
	}

	summary {
		min-height: var(--target-min);
		align-content: center;
	}

	details p {
		overflow-wrap: anywhere;
	}

	@media (width >= 64rem) {
		.layout {
			grid-template-columns:
				minmax(9rem, 12.5rem) minmax(20rem, var(--measure))
				minmax(7rem, 11.25rem);
			grid-template-rows: auto 1fr;
			column-gap: var(--space-7);
			align-items: start;
		}

		.contents {
			display: block;
			grid-column: 1;
			grid-row: 1 / span 2;
		}

		header,
		.main {
			grid-column: 2;
		}

		header {
			grid-row: 1;
		}

		.main {
			grid-row: 2;
		}

		.side {
			grid-column: 3;
			grid-row: 1 / span 2;
		}

		.actions {
			flex-direction: column;
			align-items: flex-start;
			margin-top: 0;
		}

		.wide-words {
			display: inline;
		}

		.picker {
			display: none;
		}
	}

	.contents button {
		display: flex;
		width: 100%;
		min-height: var(--target-wide);
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		padding: var(--space-2) var(--space-3);
		text-align: left;
		overflow-wrap: anywhere;
	}

	.contents button[aria-current] {
		background: var(--surface-2);
	}
</style>
