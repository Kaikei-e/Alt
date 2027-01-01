<script lang="ts">
import { onDestroy, onMount, tick } from "svelte";
import { getClientCSRFToken } from "#lib/api/client/core.js";
import AdminTabNavigation from "#lib/components/knowledge-home-admin/AdminTabNavigation.svelte";
import AlertStatusPanel from "#lib/components/knowledge-home-admin/AlertStatusPanel.svelte";
import AuditActions from "#lib/components/knowledge-home-admin/AuditActions.svelte";
import AuditResultPanel from "#lib/components/knowledge-home-admin/AuditResultPanel.svelte";
import BackfillJobsTable from "#lib/components/knowledge-home-admin/BackfillJobsTable.svelte";
import DiffSummaryPanel from "#lib/components/knowledge-home-admin/DiffSummaryPanel.svelte";
import ErrorBudgetBurnRatePanel from "#lib/components/knowledge-home-admin/ErrorBudgetBurnRatePanel.svelte";
import FeatureFlagPanel from "#lib/components/knowledge-home-admin/FeatureFlagPanel.svelte";
import GlanceFigures from "#lib/components/knowledge-home-admin/GlanceFigures.svelte";
import InteractionFunnelPanel from "#lib/components/knowledge-home-admin/InteractionFunnelPanel.svelte";
import ObservabilityPanel from "#lib/components/knowledge-home-admin/observability/ObservabilityPanel.svelte";
import { headline } from "#lib/components/knowledge-home-admin/overview.js";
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
import { formatCount, formatTime } from "#lib/ui/format.js";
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
			reprojectRuns: import("#lib/connect/knowledge_home_admin.js").ReprojectRunData[];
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
const sentence = $derived(
	headline({
		sloStatus: admin.sloStatus,
		serviceHealth: admin.systemMetrics?.serviceHealth ?? [],
		staleSince: admin.stale ? checkedAt : null,
	}),
);
const unread = $derived(
	[
		!admin.health && "the projection",
		!admin.sloStatus && "the SLOs",
		!admin.systemMetrics && "the system metrics",
	].filter(Boolean),
);

let headlineElement = $state<HTMLElement>();

async function retry() {
	await admin.fetchData();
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
			{admin.stale ? "Loaded" : "Updated"} {checkedAt}
		</span>
	{/if}
{/snippet}

<div class="a-page" data-role="operations-page">
	{#if isDesktop()}
		<ScreenHeader plain title="Knowledge Home" action={menu} />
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
			{admin.stale ? "Could not load admin data." : "Could not complete that action."}
			{#if admin.stale && checkedAt}Showing what was loaded at {checkedAt}.{/if}
			<details class="details">
				<summary>Details</summary>
				{admin.error.message}
			</details>
			{#snippet action()}
				<Button variant="quiet" onclick={retry}>Retry</Button>
			{/snippet}
		</Notice>
	{:else if seeded && unread.length}
		<Notice tone="warn" data-role="partial-data">
			Could not read {unread.join(", ")}.
			{#snippet action()}
				<Button variant="quiet" onclick={retry}>Retry</Button>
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
						onPause={(job: BackfillJobData) => admin.pauseBackfill(job.jobId)}
						onResume={(job: BackfillJobData) => admin.resumeBackfill(job.jobId)}
					/>
					<div class="acts">
						<Button
							variant="secondary"
							busy={admin.acting && admin.activeJobId === null}
							busyLabel="Starting…"
							aria-disabled={admin.acting || !admin.health || undefined}
							onclick={() => {
								if (admin.acting || !admin.health) return;
								void admin.triggerBackfill(admin.health.activeVersion);
							}}
						>
							Start backfill
						</Button>
						<Button
							variant="secondary"
							aria-disabled={admin.acting || undefined}
							data-testid="emit-article-url-backfill-button"
							onclick={() => {
								if (admin.acting) return;
								void admin.emitArticleUrlBackfill(0, false);
							}}
						>
							Fix empty links
						</Button>
					</div>
					{#if admin.urlBackfillResult}
						<p class="t-ui num" role="status" data-testid="url-backfill-result-summary">
							URL backfill: {formatCount(admin.urlBackfillResult.eventsAppended)} appended /
							{formatCount(admin.urlBackfillResult.articlesScanned)} scanned
							{admin.urlBackfillResult.skippedBlockedScheme > 0
								? ` · ${formatCount(admin.urlBackfillResult.skippedBlockedScheme)} blocked-scheme`
								: ""}
							{admin.urlBackfillResult.moreRemaining ? " · more remaining" : ""}
						</p>
					{/if}
					<p class="t-meta slate">
						Fix empty links adds a correcting event to each article that has no address.
						Run a full reproject and swap afterwards to land the addresses.
					</p>
				</div>
				<FeatureFlagPanel flags={admin.flags} />
			</div>
		{:else if activeTab === "slo"}
			<div class="ops-section">
				<SLOSummaryPanel sloStatus={admin.sloStatus} />
			</div>
			<div class="ops-section">
				<ErrorBudgetBurnRatePanel slis={admin.sloStatus?.slis ?? []} />
			</div>
			<div class="ops-section">
				<AlertStatusPanel alerts={admin.sloStatus?.activeAlerts ?? []} />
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
				<ProjectorPipelinePanel projector={admin.systemMetrics?.projector ?? null} />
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
				/>
			</div>
			<div class="ops-section">
				<ReprojectRunsTable
					runs={admin.reprojectRuns}
					disableActions={admin.acting}
					onCompare={(run: ReprojectRunData) => admin.compareReproject(run.reprojectRunId)}
					onSwap={(run: ReprojectRunData) => admin.swapReproject(run.reprojectRunId)}
					onRollback={(run: ReprojectRunData) => admin.rollbackReproject(run.reprojectRunId)}
				/>
			</div>
			<div class="ops-section">
				<DiffSummaryPanel diff={admin.reprojectDiff} />
			</div>
		{:else if activeTab === "storage"}
			<div class="ops-section">
				<StorageStatsPanel stats={sovereign.storageStats} />
			</div>
			<div class="ops-section">
				<SnapshotListPanel
					snapshots={sovereign.snapshots}
					latestSnapshot={sovereign.latestSnapshot}
					disabled={sovereign.acting}
					onCreateSnapshot={() => sovereign.createSnapshot()}
				/>
			</div>
			<div class="ops-section">
				<RetentionStatusPanel
					retentionLogs={sovereign.retentionLogs}
					eligiblePartitions={sovereign.eligiblePartitions}
					disabled={sovereign.acting}
					onRunRetention={(dryRun) => sovereign.runRetention(dryRun)}
				/>
			</div>
			<div class="ops-section">
				<RetentionRunResultPanel result={sovereign.retentionResult} />
			</div>
		{:else if activeTab === "audit"}
			<div class="ops-section">
				<AuditActions
					onRunAudit={(name, version, size) => void admin.runAudit(name, version, size)}
					inFlight={admin.acting}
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
	.acts {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
	}
	.acts > :global(*) {
		flex: 1 1 auto;
		white-space: nowrap;
	}
	@media (width >= 64rem) {
		.section-menu {
			width: 16rem;
		}
		.overview {
			grid-template-columns: minmax(0, 1.5fr) minmax(0, 1fr);
			gap: var(--space-7);
		}
		.acts > :global(*) {
			flex: 0 0 auto;
		}
	}
</style>
