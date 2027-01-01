<script lang="ts">
import {
	buildTopicsKeyRows,
	type TopicClusterSummary,
} from "./scene/sceneModel.js";

interface Props {
	clusters: readonly TopicClusterSummary[];
	focusedClusterId?: number | null;
	onFocusCluster: (clusterId: number | null) => void;
}

let { clusters, focusedClusterId = null, onFocusCluster }: Props = $props();

const rows = $derived(buildTopicsKeyRows(clusters));

function handleEnter(clusterId: number) {
	onFocusCluster(clusterId);
}

function handleLeave() {
	onFocusCluster(null);
}
</script>

{#if rows.length > 0}
	<section aria-label="Topics">
		<h2 class="t-meta slate">Topics</h2>
		<ul>
			{#each rows as row (row.clusterId)}
				<li>
					<button
						type="button"
						class="t-meta row"
						aria-label={row.ariaLabel}
						data-emphasized={focusedClusterId === row.clusterId ? "true" : "false"}
						onmouseenter={() => handleEnter(row.clusterId)}
						onmouseleave={() => handleLeave()}
						onfocus={() => handleEnter(row.clusterId)}
						onblur={() => handleLeave()}
					>
						<span class="swatch" aria-hidden="true" style:background-color={row.ink}></span>
						<span class="name">{row.label}</span>
					</button>
				</li>
			{/each}
		</ul>
	</section>
{/if}

<style>
	section {
		position: absolute;
		top: var(--space-3);
		right: 0;
		z-index: 10;
		max-width: calc(var(--space-16) * 3);
		background: var(--surface-bg);
	}

	.row {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		width: 100%;
		min-height: var(--target-min);
		text-align: left;
	}

	.row[data-emphasized="true"] {
		background: var(--surface-2);
	}

	.swatch {
		flex: none;
		width: var(--space-2);
		height: var(--space-2);
	}

	.name {
		min-width: 0;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
	}
</style>
