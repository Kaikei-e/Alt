<script lang="ts">
import AdminJobsTab from "#lib/components/dashboard/AdminJobsTab.svelte";
import ClassificationTab from "#lib/components/dashboard/ClassificationTab.svelte";
import ClusteringTab from "#lib/components/dashboard/ClusteringTab.svelte";
import LogAnalysisTab from "#lib/components/dashboard/LogAnalysisTab.svelte";
import OverviewTab from "#lib/components/dashboard/OverviewTab.svelte";
import RecapJobsTab from "#lib/components/dashboard/RecapJobsTab.svelte";
import SummarizationTab from "#lib/components/dashboard/SummarizationTab.svelte";
import SystemMonitorTab from "#lib/components/dashboard/SystemMonitorTab.svelte";
import type { TimeWindow } from "#lib/schema/dashboard.js";
import { TIME_WINDOWS } from "#lib/schema/dashboard.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Segmented from "#lib/ui/Segmented.svelte";

let selectedTab = $state(0);
let timeWindow = $state<TimeWindow>("4h");

const windowSeconds = $derived(TIME_WINDOWS[timeWindow]);

const timeWindowOptions = (["4h", "24h", "3d", "7d"] as const).map((value) => ({
	value,
	label: `${value.slice(0, -1)} ${value.slice(-1)}`,
}));

// Overview, the three processing stages, monitoring, then jobs.
const tabs = [
	"Overview",
	"Classification",
	"Clustering",
	"Summarization",
	"System Monitor",
	"Log Analysis",
	"Admin Jobs",
	"Recap Jobs",
];
</script>

<svelte:head>
	<title>Recap Evaluation - Alt</title>
</svelte:head>

<main class="a-page evaluation">
	<ScreenHeader title="Recap Evaluation" />

	<div class="controls">
		<select
			class="a-input"
			aria-label="Section"
			value={selectedTab}
			onchange={(event) => {
				selectedTab = Number(event.currentTarget.value);
			}}
		>
			{#each tabs as tab, index (tab)}
				<option value={index}>{tab}, {index + 1} of {tabs.length}</option>
			{/each}
		</select>
		<!-- The system monitor is live: a window changes nothing there. -->
		{#if selectedTab !== 4}
			<Segmented
				label="Time window"
				options={timeWindowOptions}
				value={timeWindow}
				onchange={(value) => {
					timeWindow = value;
				}}
			/>
		{/if}
	</div>

	{#if selectedTab === 0}
		<OverviewTab {windowSeconds} />
	{:else if selectedTab === 1}
		<ClassificationTab {windowSeconds} />
	{:else if selectedTab === 2}
		<ClusteringTab {windowSeconds} />
	{:else if selectedTab === 3}
		<SummarizationTab {windowSeconds} />
	{:else if selectedTab === 4}
		<SystemMonitorTab />
	{:else if selectedTab === 5}
		<LogAnalysisTab {windowSeconds} />
	{:else if selectedTab === 6}
		<AdminJobsTab {windowSeconds} />
	{:else if selectedTab === 7}
		<RecapJobsTab {windowSeconds} />
{/if}
</main>

<style>
	.controls {
		display: grid;
		gap: var(--space-3);
		margin-top: var(--space-4);
	}
	@media (width >= 64rem) {
		.evaluation {
			max-width: 72rem;
			margin: 0 auto;
			padding: var(--space-7) var(--space-10);
		}
		.controls {
			grid-template-columns: 20rem 20rem;
			justify-content: space-between;
		}
	}
</style>
