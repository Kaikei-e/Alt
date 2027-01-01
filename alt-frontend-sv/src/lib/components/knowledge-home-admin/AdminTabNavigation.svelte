<script lang="ts">
let {
	activeTab,
	onTabChange,
}: {
	activeTab: string;
	onTabChange: (tab: string) => void;
} = $props();

const tabs = [
	{ id: "overview", label: "Overview" },
	{ id: "slo", label: "SLO" },
	{ id: "system", label: "System" },
	{ id: "reproject", label: "Reproject" },
	{ id: "storage", label: "Storage" },
	{ id: "audit", label: "Audit" },
	{ id: "observability", label: "Observability" },
];
</script>

<select
	class="a-input"
	data-role="admin-tab-nav"
	aria-label="Section"
	value={activeTab}
	onchange={(event) => onTabChange(event.currentTarget.value)}
>
	{#each tabs as tab, i (tab.id)}
		<option value={tab.id}>{tab.label}, {i + 1} of {tabs.length}</option>
	{/each}
</select>
