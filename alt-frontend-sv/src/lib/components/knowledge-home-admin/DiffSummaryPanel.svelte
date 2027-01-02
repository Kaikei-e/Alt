<script lang="ts">
import type { ReprojectDiffSummaryData } from "#lib/connect/knowledge_home_admin.js";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

let {
	diff,
}: {
	diff:
		| (ReprojectDiffSummaryData & { fromVersion?: string; toVersion?: string })
		| null;
} = $props();

const parse = $derived((json: string): Record<string, number> | undefined => {
	try {
		// The server sends `null` when it counted no reasons.
		const value = JSON.parse(json || "null") ?? {};
		if (Object.values(value).every((n) => typeof n === "number")) return value;
	} catch {}
});

const rows = $derived.by(() => {
	if (!diff) return [];
	const row = (
		label: string,
		from: number,
		to: number,
		better: number,
		digits = 0,
	) => ({
		label,
		from: digits ? from.toFixed(digits) : formatCount(from),
		to: digits ? to.toFixed(digits) : formatCount(to),
		tone:
			to === from
				? "slate"
				: Math.sign(to - from) === better
					? "is-ok"
					: "is-bad",
	});
	const from = parse(diff.fromWhyDistribution);
	const to = parse(diff.toWhyDistribution);
	const reasons = from && to ? Object.keys({ ...from, ...to }) : [];
	return [
		row("Items", diff.fromItemCount, diff.toItemCount, 1),
		row("Empty items", diff.fromEmptyCount, diff.toEmptyCount, -1),
		row("Average score", diff.fromAvgScore, diff.toAvgScore, 1, 3),
		...reasons.map((why) => ({
			label: `Why: ${why}`,
			from: formatCount(from?.[why] ?? 0),
			to: formatCount(to?.[why] ?? 0),
			tone: "slate",
		})),
	];
});
// A distribution that is not a table of counts is shown as it came.
const raw = $derived(
	diff && !(parse(diff.fromWhyDistribution) && parse(diff.toWhyDistribution))
		? `From ${diff.fromWhyDistribution}\nTo ${diff.toWhyDistribution}`
		: "",
);
</script>

<Section title="Differences" data-role="diff-summary">
	{#if !diff}
		<p class="t-body slate">Press Compare on a run to see what would change.</p>
	{:else}
		<table class="a-table">
			<thead>
				<tr>
					<th scope="col">Measure</th>
					<th scope="col" class="r">{diff.fromVersion ?? "From"}</th>
					<th scope="col" class="r">{diff.toVersion ?? "To"}</th>
				</tr>
			</thead>
			<tbody>
				{#each rows as row (row.label)}
					<tr>
						<td>{row.label}</td>
						<td class="r">{row.from}</td>
						<td class={["r", row.tone]}>{row.to}</td>
					</tr>
				{/each}
			</tbody>
		</table>
		{#if raw}<pre class="t-code">{raw}</pre>{/if}
	{/if}
</Section>

<style>
	table {
		margin-top: var(--space-3);
	}
	td:first-child {
		overflow-wrap: anywhere;
	}
	pre {
		margin-top: var(--space-3);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
</style>
