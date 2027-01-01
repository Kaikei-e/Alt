<script lang="ts">
import SurfaceStatusBanner from "#lib/components/recap/SurfaceStatusBanner.svelte";
import { convertProtoSurfaceStatus } from "#lib/connect/recap.js";
import type {
	MorningLetterBulletEnrichment,
	MorningLetterDocument,
	MorningLetterSourceProto,
} from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import { langOf } from "#lib/ui/format.js";
import { evaluateSurfaceStatus } from "#lib/utils/surface-status.js";
import ArticleDeck from "./ArticleDeck.svelte";
import LetterSources from "./LetterSources.svelte";
import MorningLetterSectionCore from "./MorningLetterSectionCore.svelte";
import { orderSections } from "./morning-letter-document";
import SinceYesterdayBand from "./SinceYesterdayBand.svelte";
import ThroughLineHero from "./ThroughLineHero.svelte";

type Props = {
	letter: MorningLetterDocument;
	sources: MorningLetterSourceProto[];
	sourcesLoading: boolean;
	sourcesError?: boolean;
	onRetrySources?: () => void;
	enrichments?: MorningLetterBulletEnrichment[];
	enrichmentsLoading?: boolean;
	enrichmentsError?: boolean;
	onRetryEnrichments?: () => void;
	onPreviousLetterSelected?: (targetDate: string) => void;
};

let {
	letter,
	sources,
	sourcesLoading,
	sourcesError = false,
	onRetrySources,
	enrichments = [],
	enrichmentsLoading = false,
	enrichmentsError = false,
	onRetryEnrichments,
	onPreviousLetterSelected,
}: Props = $props();

const id = $props.id();
const orderedSections = $derived(orderSections(letter.body?.sections ?? []));
const surfaceStatus = $derived(convertProtoSurfaceStatus(letter.surfaceStatus));
const isCurrent = $derived(evaluateSurfaceStatus(surfaceStatus).isCurrent);
const throughLine = $derived(letter.body?.throughLine ?? "");
const previousRef = $derived(letter.body?.previousLetterRef);
const about = $derived(
	[
		letter.body?.sourceRecapWindowDays &&
			`Based on the ${letter.body.sourceRecapWindowDays}-day recap`,
		letter.editionTimezone,
		letter.isDegraded && "Partial edition",
	]
		.filter(Boolean)
		.join(" · "),
);

const sourceIds = $derived([...new Set(sources.map((s) => s.articleId))]);
const articleById = $derived(new Map(enrichments.map((e) => [e.articleId, e])));
const named = $derived(
	sourceIds.flatMap((articleId) => {
		const article = articleById.get(articleId);
		return article?.articleTitle ? [article] : [];
	}),
);
const citedBy = $derived(
	new Map(
		orderedSections.map((section) => [
			section.key,
			named.flatMap((article, i) =>
				sources.some(
					(s) =>
						s.sectionKey === section.key && s.articleId === article.articleId,
				)
					? [i + 1]
					: [],
			),
		]),
	),
);

let document_: HTMLElement;

// A followed hash would add a history entry.
function showSource(event: MouseEvent, n: number) {
	event.preventDefault();
	const source = document_.querySelector(`#${id}-${n}`);
	source?.scrollIntoView({ block: "nearest" });
	source?.querySelector<HTMLElement>("a")?.focus();
}
</script>

<article bind:this={document_} class="letter">
	<SurfaceStatusBanner {surfaceStatus} />

	{#if about}
		<p class="t-meta slate" data-role={letter.isDegraded ? "degraded-badge" : undefined}>{about}</p>
	{/if}
	{#if throughLine}
		<ThroughLineHero {throughLine} />
	{/if}
	{#if letter.body?.lead}
		<p class="t-body" lang={langOf(letter.body.lead)}>{letter.body.lead}</p>
	{/if}

	{#if previousRef}
		<SinceYesterdayBand
			targetDate={previousRef.targetDate}
			throughLine={previousRef.throughLine}
			onNavigate={onPreviousLetterSelected}
		/>
	{/if}

	{#each orderedSections as section (section.key)}
		<MorningLetterSectionCore {section} cited={citedBy.get(section.key)} idPrefix={id} oncite={showSource} />
	{/each}

	<LetterSources
		{named}
		unnamedCount={sourceIds.length - named.length}
		loading={sourcesLoading}
		error={sourcesError}
		onretry={onRetrySources}
		idPrefix={id}
	/>

	<ArticleDeck
		{enrichments}
		loading={enrichmentsLoading}
		error={enrichmentsError}
		onretry={onRetryEnrichments}
	/>

	{#if letter.generationRevision > 1}
		<!-- The model name is for debugging and is never shown. -->
		<footer class="t-meta slate" data-model={letter.model}>
			Revised {letter.generationRevision} times{isCurrent ? " today" : ""}
		</footer>
	{/if}
</article>

<style>
	.letter {
		padding-top: var(--space-4);
		overflow-wrap: anywhere;
	}
	.letter > :global(h2),
	.letter > p {
		margin-top: var(--space-2);
	}
	footer {
		margin-top: var(--space-5);
	}
</style>
