<script lang="ts">
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

let { distribution }: { distribution: { code: string; count: number }[] } =
	$props();

const max = $derived(Math.max(1, ...distribution.map((step) => step.count)));
</script>

{#if distribution.length}
	<Section title="Reasons" data-role="reason-distribution">
		<table class="a-table">
			<thead>
				<tr>
					<th scope="col">Reason</th>
					<th aria-hidden="true"></th>
					<th scope="col" class="r">Count</th>
				</tr>
			</thead>
			<tbody>
				{#each distribution as step (step.code)}
					<tr>
						<td>{step.code}</td>
						<td class="bar" aria-hidden="true">
							<i style:width="{(step.count / max) * 100}%"></i>
						</td>
						<td class="r">{formatCount(step.count)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</Section>
{/if}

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
