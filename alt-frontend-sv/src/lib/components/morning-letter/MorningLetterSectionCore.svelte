<script lang="ts">
import WhySurfacedBadge from "#lib/components/knowledge-home/WhySurfacedBadge.svelte";
import type { WhyReasonData } from "#lib/connect/knowledge_home.js";
import type { MorningLetterSection } from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import { langOf } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import { parseMarkdown } from "#lib/utils/simpleMarkdown.js";
import {
	getSectionDisplayTitle,
	stripMarkers,
} from "./morning-letter-document";

type Props = {
	section: MorningLetterSection;
};

let { section }: Props = $props();

const title = $derived(getSectionDisplayTitle(section));
const narrative = $derived(stripMarkers(section.narrative ?? ""));
// why_reasons are considered valid only when 1:1 with bullets.
const whyByBullet = $derived<WhyReasonData[] | null>(
	section.whyReasons && section.whyReasons.length === section.bullets.length
		? section.whyReasons.map((w) => ({
				code: w.code,
				refId: w.refId ?? undefined,
				tag: w.tag ?? undefined,
			}))
		: null,
);
</script>

<Section {title}>
	{#if narrative}
		<p class="t-body" lang={langOf(narrative)} data-role="section-narrative">{narrative}</p>
	{/if}

	<ul>
		{#each section.bullets as bullet, bulletIdx}
			<li>
				<div class="t-body" lang={langOf(bullet)}>
					{@html parseMarkdown(stripMarkers(bullet))}
				</div>
				{#if whyByBullet?.[bulletIdx]}
					<div class="section-bullet-why">
						<WhySurfacedBadge reason={whyByBullet[bulletIdx]} />
					</div>
				{/if}
			</li>
		{/each}
	</ul>
</Section>

<style>
	p {
		margin-top: var(--space-2);
	}
	li {
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}
</style>
