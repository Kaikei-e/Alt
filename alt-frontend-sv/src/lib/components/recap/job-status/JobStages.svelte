<script lang="ts">
import type { ActiveJobInfo, StatusTransition } from "#lib/schema/dashboard.js";
import { pluralize } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import { filterGenreProgress } from "#lib/utils/genreProgress.js";
import { genreName, stageRows, stateOf } from "./jobView";

interface Props {
	job: ActiveJobInfo;
	/** The same job's transitions, where the list of recent jobs has them. */
	history: StatusTransition[];
}

const { job, history }: Props = $props();

const rows = $derived(stageRows(job, history));
const genres = $derived(filterGenreProgress(job.genre_progress));
const failed = $derived(genres.filter(([, info]) => info.status === "failed"));
const rest = $derived(genres.filter(([, info]) => info.status !== "failed"));
</script>

<ol class="stages" data-testid="pipeline-progress" aria-label="Pipeline stages">
	{#each rows as row (row.stage)}
		<li data-stage-status={row.status}>
			<span class="name t-ui">{row.name}</span>
			<span class="state"><Status tone={row.tone} label={row.state} /></span>
			<span class="detail t-meta slate num">{row.detail}</span>
		</li>
	{/each}
</ol>

{#snippet list(shown: typeof genres)}
	<ul class="genres">
		{#each shown as [genre, info] (genre)}
			<li>
				<Status {...stateOf(info.status)} />
				<span class="t-ui">{genreName(genre)}</span>
				{#if info.cluster_count !== null}
					<span class="t-meta slate num">{pluralize(info.cluster_count, "cluster")}</span>
				{/if}
			</li>
		{/each}
	</ul>
{/snippet}

{#if genres.length > 0}
	<Section title="By genre" data-testid="genre-progress">
		{@render list(failed)}
		{#if rest.length > 0}
			<details>
				<summary class="t-ui">{pluralize(rest.length, failed.length ? "other genre" : "genre")}</summary>
				{@render list(rest)}
			</details>
		{/if}
	</Section>
{/if}

<style>
	.stages {
		margin-top: var(--space-3);
		border-top: var(--rule-head) solid var(--alt-charcoal);
	}
	.stages li {
		display: grid;
		grid-template-columns: 6rem minmax(0, 1fr) auto;
		grid-template-areas: "state name detail";
		align-items: center;
		gap: var(--space-2);
		min-height: var(--target);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.name {
		grid-area: name;
	}
	.state {
		grid-area: state;
	}
	.detail {
		grid-area: detail;
	}
	summary {
		min-height: var(--target-min);
		align-content: center;
		color: var(--alt-primary);
		cursor: pointer;
	}
	.genres li {
		display: grid;
		grid-template-columns: 6rem minmax(0, 1fr) auto;
		align-items: center;
		gap: var(--space-2);
		min-height: var(--target-min);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.genres li:last-child {
		border-bottom: 0;
	}
	@media (width >= 64rem) {
		.stages {
			display: grid;
			grid-template-columns: repeat(8, minmax(min-content, 1fr));
			align-items: start;
			gap: var(--space-2);
			border-top: 0;
		}
		.stages li {
			display: flex;
			flex-direction: column;
			align-items: flex-start;
			gap: var(--space-1);
			padding-top: var(--space-2);
			border-top: var(--rule-pencil) solid var(--alt-charcoal);
			border-bottom: 0;
		}
		.stages li[data-stage-status="pending"] {
			border-top: var(--rule-row) solid var(--surface-border);
		}
		.genres {
			display: grid;
			grid-template-columns: repeat(2, minmax(0, 1fr));
			column-gap: var(--space-7);
		}
	}
</style>
