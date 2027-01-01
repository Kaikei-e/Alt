<script lang="ts">
import type { TableStorageInfo } from "#lib/types/sovereign-admin.js";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";

let { stats }: { stats: TableStorageInfo[] } = $props();
</script>

<Section title="Table storage" data-role="storage-stats" data-testid="storage-stats-panel">
	{#if stats.length === 0}
		<p class="t-body slate">No storage data.</p>
	{:else}
		<table class="a-table">
			<thead>
				<tr>
					<th scope="col">Table</th>
					<th scope="col" class="r">Rows</th>
					<th scope="col" class="r">Size</th>
				</tr>
			</thead>
			<tbody>
				{#each stats as stat (stat.table_name)}
					<tr>
						<td>
							<span class="t-code">{stat.table_name}</span>
							{#if stat.is_partitioned}<span class="t-meta slate">partitioned</span>{/if}
						</td>
						<td class="r">{formatCount(stat.row_count)}</td>
						<td class="r">
							{stat.total_size}
							{#if stat.total_bytes > 1_000_000_000}
								<Status tone="bad" label="Over 1 GB" />
							{:else if stat.total_bytes > 500_000_000}
								<Status tone="warn" label="Over 500 MB" />
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}
</Section>

<style>
	table {
		margin-top: var(--space-3);
	}
	td:first-child {
		overflow-wrap: anywhere;
	}
	td:first-child > span {
		display: block;
	}
	td :global(.a-status) {
		display: flex;
		justify-content: flex-end;
	}
</style>
