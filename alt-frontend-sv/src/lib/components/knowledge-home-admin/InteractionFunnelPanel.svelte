<script lang="ts">
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

let { funnel }: { funnel: { label: string; value: number }[] } = $props();

const max = $derived(Math.max(1, ...funnel.map((step) => step.value)));
</script>

<Section title="Interactions" data-role="interaction-funnel">
	{#if funnel.length === 0}
		<p class="t-body slate">No interaction counts to show.</p>
	{:else}
		<table class="a-table">
			<thead>
				<tr>
					<th scope="col">Step</th>
					<th aria-hidden="true"></th>
					<th scope="col" class="r">Count</th>
				</tr>
			</thead>
			<tbody>
				{#each funnel as step (step.label)}
					<tr>
						<td>{step.label}</td>
						<td class="bar" aria-hidden="true">
							<i style:width="{(step.value / max) * 100}%"></i>
						</td>
						<td class="r">{formatCount(step.value)}</td>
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
	.bar {
		width: 40%;
	}
	.bar i {
		display: block;
		height: var(--space-2);
		background: var(--alt-charcoal);
	}
</style>
