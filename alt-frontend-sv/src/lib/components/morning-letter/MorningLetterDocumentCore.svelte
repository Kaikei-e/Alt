<script lang="ts">
import type { Snippet } from "svelte";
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
import { orderSections, stripMarkers } from "./morning-letter-document";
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
	/** The question box, which sits between the sources and the related stories. */
	ask?: Snippet;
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
	ask,
}: Props = $props();

const orderedSections = $derived(orderSections(letter.body?.sections ?? []));
const surfaceStatus = $derived(convertProtoSurfaceStatus(letter.surfaceStatus));
const isCurrent = $derived(evaluateSurfaceStatus(surfaceStatus).isCurrent);
const throughLine = $derived(letter.body?.throughLine ?? "");
const lead = $derived(stripMarkers(letter.body?.lead ?? ""));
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
</script>

<article class="letter">
	<SurfaceStatusBanner {surfaceStatus} />

	{#if about}
		<p class="t-meta slate" data-role={letter.isDegraded ? "degraded-badge" : undefined}>{about}</p>
	{/if}
	{#if throughLine}
		<ThroughLineHero {throughLine} />
	{/if}
	{#if lead}
		<p class="t-body" lang={langOf(lead)}>{lead}</p>
	{/if}

	{#if previousRef}
		<SinceYesterdayBand
			targetDate={previousRef.targetDate}
			throughLine={previousRef.throughLine}
			onNavigate={onPreviousLetterSelected}
		/>
	{/if}

	{#each orderedSections as section (section.key)}
		<MorningLetterSectionCore {section} />
	{/each}

	<LetterSources
		{named}
		unnamedCount={sourceIds.length - named.length}
		loading={sourcesLoading}
		error={sourcesError}
		onretry={onRetrySources}
	/>

	{@render ask?.()}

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
