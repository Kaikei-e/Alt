<script lang="ts">
import { onDestroy, onMount, tick } from "svelte";
import { getClientCSRFToken } from "#lib/api/client/core.js";
import AdminTabNavigation from "#lib/components/knowledge-home-admin/AdminTabNavigation.svelte";
import AlertStatusPanel from "#lib/components/knowledge-home-admin/AlertStatusPanel.svelte";
import AuditActions from "#lib/components/knowledge-home-admin/AuditActions.svelte";
import AuditResultPanel from "#lib/components/knowledge-home-admin/AuditResultPanel.svelte";
import BackfillActions from "#lib/components/knowledge-home-admin/BackfillActions.svelte";
import BackfillJobsTable from "#lib/components/knowledge-home-admin/BackfillJobsTable.svelte";
import DiffSummaryPanel from "#lib/components/knowledge-home-admin/DiffSummaryPanel.svelte";
import FeatureFlagPanel from "#lib/components/knowledge-home-admin/FeatureFlagPanel.svelte";
import GlanceFigures from "#lib/components/knowledge-home-admin/GlanceFigures.svelte";
import InteractionFunnelPanel from "#lib/components/knowledge-home-admin/InteractionFunnelPanel.svelte";
import ObservabilityPanel from "#lib/components/knowledge-home-admin/observability/ObservabilityPanel.svelte";
import {
	headline,
	isOverdue,
	lagOf,
} from "#lib/components/knowledge-home-admin/overview.js";
import ProjectionStatusPanel from "#lib/components/knowledge-home-admin/ProjectionStatusPanel.svelte";
import ProjectorPipelinePanel from "#lib/components/knowledge-home-admin/ProjectorPipelinePanel.svelte";
import ReasonDistributionChart from "#lib/components/knowledge-home-admin/ReasonDistributionChart.svelte";
import RecallPipelinePanel from "#lib/components/knowledge-home-admin/RecallPipelinePanel.svelte";
import ReprojectActions from "#lib/components/knowledge-home-admin/ReprojectActions.svelte";
import ReprojectRunsTable from "#lib/components/knowledge-home-admin/ReprojectRunsTable.svelte";
import RetentionRunResultPanel from "#lib/components/knowledge-home-admin/RetentionRunResultPanel.svelte";
import RetentionStatusPanel from "#lib/components/knowledge-home-admin/RetentionStatusPanel.svelte";
import ServiceHealthGrid from "#lib/components/knowledge-home-admin/ServiceHealthGrid.svelte";
import SLOSummaryPanel from "#lib/components/knowledge-home-admin/SLOSummaryPanel.svelte";
import SnapshotListPanel from "#lib/components/knowledge-home-admin/SnapshotListPanel.svelte";
import SovereignMutationPanel from "#lib/components/knowledge-home-admin/SovereignMutationPanel.svelte";
import StorageStatsPanel from "#lib/components/knowledge-home-admin/StorageStatsPanel.svelte";
import StreamHealthPanel from "#lib/components/knowledge-home-admin/StreamHealthPanel.svelte";
import type {
	BackfillJobData,
	ReprojectRunData,
	SLOStatusData,
} from "#lib/connect/knowledge_home_admin.js";
import {
	type KnowledgeHomeAdminActionRequest,
	useKnowledgeHomeAdmin,
} from "#lib/hooks/useKnowledgeHomeAdmin.svelte.js";
import { useSovereignAdmin } from "#lib/hooks/useSovereignAdmin.svelte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatTime } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { browser } from "$app/env";

let {
	data,
}: {
	data: {
		adminData: {
			health:
				| import("#lib/connect/knowledge_home_admin.js").ProjectionHealthData
				| null;
			flags:
				| import("#lib/connect/knowledge_home_admin.js").FeatureFlagsConfigData
				| null;
			sloStatus:
				| import("#lib/connect/knowledge_home_admin.js").SLOStatusData
				| null;
			reprojectRuns:
				| import("#lib/connect/knowledge_home_admin.js").ReprojectRunData[]
				| null;
			systemMetrics:
				| import("#lib/connect/knowledge_home_admin.js").SystemMetricsData
				| null;
		};
		error: string | null;
	};
} = $props();

let activeTab = $state("overview");

const fetchSnapshot = async () => {
	const response = await fetch("/api/admin/knowledge-home", {
		credentials: "include",
		// A request that never ends would hold back every later poll.
		signal: AbortSignal.timeout(15_000),
	});
	if (!response.ok) {
		const body = await response.json().catch(() => null);
		throw new Error(body?.error ?? "Could not load admin data.");
	}
	return await response.json();
};

const runAdminAction = async (action: KnowledgeHomeAdminActionRequest) => {
	const csrfToken = await getClientCSRFToken();
	const response = await fetch("/api/admin/knowledge-home", {
		method: "POST",
		credentials: "include",
		headers: {
			"Content-Type": "application/json",
			...(csrfToken ? { "X-CSRF-Token": csrfToken } : {}),
		},
		body: JSON.stringify(action),
	});
	if (!response.ok) {
		const body = await response.json().catch(() => null);
		throw new Error(body?.error ?? "Could not run that action.");
	}
};

const admin = useKnowledgeHomeAdmin(fetchSnapshot, runAdminAction);

const fetchSovereignSnapshot = async () => {
	const response = await fetch("/api/admin/knowledge-home/sovereign", {
		credentials: "include",
	});
	if (!response.ok) {
		const body = await response.json().catch(() => null);
		throw new Error(body?.error ?? "Could not load storage data.");
	}
	return await response.json();
};

const runSovereignAction = async (action: {
	action: string;
	dry_run?: boolean;
}) => {
	const csrfToken = await getClientCSRFToken();
	const response = await fetch("/api/admin/knowledge-home/sovereign", {
		method: "POST",
		credentials: "include",
		headers: {
			"Content-Type": "application/json",
			...(csrfToken ? { "X-CSRF-Token": csrfToken } : {}),
		},
		body: JSON.stringify(action),
	});
	if (!response.ok) {
		const body = await response.json().catch(() => null);
		throw new Error(body?.error ?? "Could not run that storage action.");
	}
};

const sovereign = useSovereignAdmin(fetchSovereignSnapshot, runSovereignAction);

$effect(() => {
	admin.seed(data.adminData, data.error ? new Error(data.error) : null);
});

let now = $state(Date.now());
onMount(() => {
	const clock = setInterval(() => {
		now = Date.now();
	}, 5000);
	return () => clearInterval(clock);
});

onMount(() => {
	if (browser) {
		admin.startPolling(10000);
		sovereign.startPolling(30000);
	}
});

onDestroy(() => {
	admin.stopPolling();
	sovereign.stopPolling();
});

// Neither is set until the server's answer, good or bad, has been taken in.
const seeded = $derived(admin.lastUpdatedAt !== null || admin.error !== null);
const checkedAt = $derived(formatTime(admin.lastUpdatedAt));
const stale = $derived(admin.stale || isOverdue(admin.lastUpdatedAt, now));
const sentence = $derived(
	headline({
		sloStatus: admin.sloStatus,
		serviceHealth: admin.systemMetrics?.serviceHealth ?? [],
		staleSince: stale ? checkedAt : null,
	}),
);
/** The failure that belongs beside these controls, if any. */
const failureOf = (
	source: typeof admin | typeof sovereign,
	...kinds: string[]
) =>
	source.actionError && kinds.includes(source.actionError.kind)
		? source.actionError
		: null;
const dismiss = () => admin.dismissActionError();
const dismissStorage = () => sovereign.dismissActionError();

const unread = $derived(
	[
		!admin.health && "the projection",
		!admin.sloStatus && "the SLOs",
		!admin.systemMetrics && "the system metrics",
		!admin.reprojectRuns && "the reprojection runs",
	].filter(Boolean),
);

let headlineElement = $state<HTMLElement>();

async function retry(source: { fetchData: () => Promise<void> } = admin) {
	await source.fetchData();
	await tick();
	// The button goes with the failure; leave the focus somewhere.
	if (document.activeElement === document.body) headlineElement?.focus();
}
</script>

<svelte:head>
	<title>Knowledge Home - Alt</title>
</svelte:head>

{#snippet menu()}
	<div class="section-menu">
		<AdminTabNavigation {activeTab} onTabChange={(tab) => (activeTab = tab)} />
	</div>
{/snippet}

{#snippet updated()}
	{#if checkedAt}
		<span class="t-meta slate num" data-role="updated-at">
			{stale ? "Loaded" : "Updated"} {checkedAt}
		</span>
	{/if}
{/snippet}

<div class="a-page" data-role="operations-page">
	{#if isDesktop()}
		<ScreenHeader title="Knowledge Home" action={menu} />
	{:else}
		<BackHeader label="Menu" href="/menu" aside={updated} />
	{/if}

	{#if seeded}
		<svelte:element
			this={isDesktop() ? "h2" : "h1"}
			bind:this={headlineElement}
			class="headline t-title"
			data-role="headline"
			tabindex="-1"
		>
			{sentence}
		</svelte:element>
		{#if isDesktop()}{@render updated()}{/if}
	{:else}
		<StateBlock state="loading" label="Loading Knowledge Home" />
	{/if}

	{#if admin.error}
		<Notice tone="bad" data-role="error-banner">
			Could not load admin data.
			{#if checkedAt}Showing what was loaded at {checkedAt}.{/if}
			<details class="details">
				<summary>Details</summary>
				{admin.error.message}
			</details>
			{#snippet action()}
				<Button variant="quiet" onclick={() => retry()}>Retry</Button>
			{/snippet}
		</Notice>
	{:else if seeded && unread.length}
		<Notice tone="warn" data-role="partial-data">
			Could not read {unread.join(", ")}.
			{#snippet action()}
				<Button variant="quiet" onclick={() => retry()}>Retry</Button>
			{/snippet}
		</Notice>
	{/if}

	{#if !isDesktop()}
		<div class="picker">
			<span class="t-section" aria-hidden="true">Section</span>
			{@render menu()}
		</div>
	{/if}

	<div class="ops-content">
		{#if activeTab === "overview"}
			<GlanceFigures
				sloStatus={admin.sloStatus}
				serviceHealth={admin.systemMetrics?.serviceHealth ?? []}
			/>
			<div class="overview">
				<div class="column">
					<ProjectionStatusPanel health={admin.health} />
					<BackfillJobsTable
						jobs={admin.health?.backfillJobs ?? []}
						disableActions={admin.acting}
						activeJobId={admin.activeJobId}
						failure={failureOf(admin, "pause", "resume")}
						ondismiss={dismiss}
						onPause={(job: BackfillJobData) => admin.pauseBackfill(job.jobId)}
						onResume={(job: BackfillJobData) => admin.resumeBackfill(job.jobId)}
					/>
					<BackfillActions
						version={admin.health?.activeVersion}
						acting={admin.acting}
						running={admin.running}
						failure={failureOf(admin, "backfill", "links")}
						ondismiss={dismiss}
						result={admin.urlBackfillResult}
						onBackfill={(version) => void admin.triggerBackfill(version)}
						onFixLinks={() => void admin.emitArticleUrlBackfill(0, false)}
					/>
				</div>
				<FeatureFlagPanel flags={admin.flags} />
			</div>
		{:else if activeTab === "slo"}
			<div class="ops-section">
				<SLOSummaryPanel sloStatus={admin.sloStatus} />
			</div>
			<div class="ops-section">
				<AlertStatusPanel alerts={admin.sloStatus?.activeAlerts ?? null} />
			</div>
			<div class="grid min-w-0 gap-6 lg:grid-cols-2 ops-section">
				<InteractionFunnelPanel funnel={admin.systemMetrics?.tracking
						? [
						{ label: "Exposed", value: admin.systemMetrics.tracking.itemsExposed },
						{ label: "Opened", value: admin.systemMetrics.tracking.itemsOpened },
						{ label: "Dismissed", value: admin.systemMetrics.tracking.itemsDismissed },
						]
					: []} />
				<ReasonDistributionChart distribution={(() => {
						try {
							if (!admin.auditResult?.detailsJson) return [];
							const details = JSON.parse(admin.auditResult.detailsJson);
							if (details.why_distribution && typeof details.why_distribution === "object") {
							return Object.entries(details.why_distribution).map(([code, count]) => ({
								code,
								count: count as number,
							}));
							}
							return [];
						} catch {
							return [];
						}
				})()} />
			</div>
		{:else if activeTab === "system"}
			<div class="ops-section">
				<ServiceHealthGrid services={admin.systemMetrics?.serviceHealth ?? []} />
			</div>
			<div class="ops-section">
				<ProjectorPipelinePanel
					projector={admin.systemMetrics?.projector ?? null}
					lag={lagOf(admin.sloStatus)}
				/>
			</div>
			<div class="ops-section">
				<StreamHealthPanel stream={admin.systemMetrics?.stream ?? null} />
			</div>
			<div class="grid min-w-0 gap-6 lg:grid-cols-2 ops-section">
				<RecallPipelinePanel recall={admin.systemMetrics?.recall ?? null} />
				<SovereignMutationPanel sovereign={admin.systemMetrics?.sovereign ?? null} />
			</div>
		{:else if activeTab === "reproject"}
			<div class="ops-section">
				<ReprojectActions
					onStart={(mode: string, fromVersion: string, toVersion: string, rangeStart?: string, rangeEnd?: string) =>
						void admin.startReproject(mode, fromVersion, toVersion, rangeStart, rangeEnd)}
					inFlight={admin.acting}
					starting={admin.running === "start"}
					failure={failureOf(admin, "start")}
					ondismiss={dismiss}
				/>
			</div>
			<div class="ops-section">
				<ReprojectRunsTable
					runs={admin.reprojectRuns}
					liveVersion={admin.health?.activeVersion}
					disableActions={admin.acting}
					running={admin.running}
					runningId={admin.activeJobId}
					failure={failureOf(admin, "compare", "swap", "rollback")}
					ondismiss={dismiss}
					onCompare={(run: ReprojectRunData) => admin.compareReproject(run.reprojectRunId)}
					onSwap={(run: ReprojectRunData) => admin.swapReproject(run.reprojectRunId)}
					onRollback={(run: ReprojectRunData) => admin.rollbackReproject(run.reprojectRunId)}
				/>
			</div>
			<div class="ops-section">
				<DiffSummaryPanel diff={admin.reprojectDiff} />
			</div>
		{:else if activeTab === "storage"}
			{#if sovereign.error}
				<Notice tone="bad" data-role="storage-error">
					{sovereign.loaded
						? "Could not refresh storage data. What is shown may be out of date."
						: "Could not load storage data."}
					<details class="details">
						<summary>Details</summary>
						{sovereign.error.message}
					</details>
					{#snippet action()}
						<Button variant="quiet" onclick={() => retry(sovereign)}>Retry</Button>
					{/snippet}
				</Notice>
			{/if}
			{#if sovereign.loaded}
			<div class="ops-section">
				<StorageStatsPanel stats={sovereign.storageStats} />
			</div>
			<div class="ops-section">
				<SnapshotListPanel
					snapshots={sovereign.snapshots}
					latestSnapshot={sovereign.latestSnapshot}
					disabled={sovereign.acting}
					running={sovereign.running}
					failure={failureOf(sovereign, "snapshot")}
					ondismiss={dismissStorage}
					onCreateSnapshot={() => sovereign.createSnapshot()}
				/>
			</div>
			<div class="ops-section">
				<RetentionStatusPanel
					retentionLogs={sovereign.retentionLogs}
					eligiblePartitions={sovereign.eligiblePartitions}
					disabled={sovereign.acting}
					running={sovereign.running}
					failure={failureOf(sovereign, "retention-dry", "retention-live")}
					ondismiss={dismissStorage}
					onRunRetention={(dryRun) => sovereign.runRetention(dryRun)}
				/>
			</div>
			<div class="ops-section">
				<RetentionRunResultPanel result={sovereign.retentionResult} />
			</div>
			{:else if !sovereign.error}
				<StateBlock state="loading" label="Loading storage data" />
			{/if}
		{:else if activeTab === "audit"}
			<div class="ops-section">
				<AuditActions
					onRunAudit={(name, version, size) => void admin.runAudit(name, version, size)}
					inFlight={admin.acting}
					running={admin.running === "audit"}
					failure={failureOf(admin, "audit")}
					ondismiss={dismiss}
				/>
			</div>
			<div class="ops-section">
				<AuditResultPanel audit={admin.auditResult} />
			</div>
		{:else if activeTab === "observability"}
			<div class="ops-section">
				<ObservabilityPanel />
			</div>
		{/if}
	</div>
</div>

<style>
	.section-menu {
		width: 100%;
	}
	.picker {
		display: grid;
		gap: var(--space-2);
		margin-top: var(--space-4);
	}
	.headline {
		margin-top: var(--space-5);
		font-family: var(--font-body);
		overflow-wrap: anywhere;
	}
	.a-page :global(.a-notice) {
		margin-top: var(--space-3);
	}
	.details {
		font-weight: 400;
	}
	.ops-content {
		display: flex;
		flex-direction: column;
		gap: var(--space-5);
		margin-top: var(--space-5);
		min-width: 0;
	}
	.ops-section,
	.column {
		min-width: 0;
	}
	.overview {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-5);
		align-items: start;
		min-width: 0;
	}
	.column {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
	}
	@media (width >= 64rem) {
		.section-menu {
			width: 16rem;
		}
		.overview {
			grid-template-columns: minmax(0, 1.5fr) minmax(0, 1fr);
			gap: var(--space-7);
		}
	}
</style>
