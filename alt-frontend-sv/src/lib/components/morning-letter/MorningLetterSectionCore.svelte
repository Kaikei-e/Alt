<script lang="ts">
import WhySurfacedBadge from "#lib/components/knowledge-home/WhySurfacedBadge.svelte";
import type { WhyReasonData } from "#lib/connect/knowledge_home.js";
import type { MorningLetterSection } from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import { parseMarkdown } from "#lib/utils/simpleMarkdown.js";
import { getSectionDisplayTitle } from "./morning-letter-document";

type Props = {
	section: MorningLetterSection;
};

let { section }: Props = $props();

const title = $derived(getSectionDisplayTitle(section));
const narrative = $derived(section.narrative ?? "");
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

<section class="letter-section">
	<div class="section-rule"></div>

	<h2 class="section-heading">{title}</h2>

	{#if narrative}
		<p class="section-narrative" data-role="section-narrative">{narrative}</p>
	{/if}

	<ul class="section-bullets">
		{#each section.bullets as bullet, bulletIdx}
			<li class="section-bullet">
				<div class="section-bullet-text">
					{@html parseMarkdown(bullet)}
				</div>
				{#if whyByBullet}
					<div class="section-bullet-why">
						<WhySurfacedBadge reason={whyByBullet[bulletIdx]!} />
					</div>
				{/if}
			</li>
		{/each}
	</ul>
</section>

<style>
	.letter-section {
		margin-bottom: 1.5rem;
	}

	.section-rule {
		height: 1px;
		background: var(--surface-border, #c8c8c8);
		margin-bottom: 1rem;
	}

	.section-heading {
		font-family: var(--font-display, "Playfair Display", serif);
		font-size: 1.15rem;
		font-weight: 700;
		line-height: 1.3;
		color: var(--alt-charcoal, #1a1a1a);
		margin: 0 0 0.75rem;
	}

	.section-bullets {
		list-style: none;
		padding: 0;
		margin: 0 0 0.75rem;
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
	}

	.section-bullet {
		font-family: var(--font-body, "Source Sans 3", sans-serif);
		font-size: 0.9rem;
		line-height: 1.6;
		color: var(--alt-charcoal, #1a1a1a);
		padding-left: 0.75rem;
		border-left: 1px solid var(--surface-border, #c8c8c8);
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
	}

	.section-bullet-text {
		display: block;
	}

	.section-bullet-why {
		display: inline-flex;
	}

	.section-narrative {
		font-family: var(--font-body, "Source Sans 3", sans-serif);
		font-size: 0.85rem;
		line-height: 1.65;
		color: var(--alt-slate, #555);
		font-style: italic;
		margin: 0 0 0.75rem;
		border-left: 2px solid var(--alt-ink, #1a1a1a);
		padding-left: 0.75rem;
	}

	.section-bullet :global(strong) {
		font-weight: 600;
	}

	.section-bullet :global(a) {
		color: var(--alt-primary, #2f4f4f);
		text-decoration: underline;
		text-underline-offset: 2px;
	}
</style>
