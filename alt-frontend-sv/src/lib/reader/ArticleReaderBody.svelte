<script lang="ts">
import type { Snippet } from "svelte";
import RenderFeedDetails from "#lib/components/mobile/RenderFeedDetails.svelte";
import { isUuid } from "#lib/reading/reading-events.js";
import Button from "#lib/ui/Button.svelte";
import { formatDate, langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import ArticleCaptureBar from "./ArticleCaptureBar.svelte";
import ArticleEditorialRail from "./ArticleEditorialRail.svelte";
import ArticleReaderActions from "./ArticleReaderActions.svelte";
import ArticleSummaryBlock from "./ArticleSummaryBlock.svelte";
import { takeawaysOf } from "./article-takeaways.svelte.js";
import type { ArticleReader } from "./createArticleReader.svelte.js";
import { markExcerpts } from "./excerpt-highlight.js";
import { takeHeadingFocus } from "./heading-focus.js";
import type { NextArticle } from "./types.js";

interface Props {
	reader: ArticleReader;
	/** There is room for a side column beside the article. */
	hasRail?: boolean;
	publishedAt?: string | null;
	excerpt?: string | null;
	fallbackDescription?: string | null;
	next?: NextArticle | null;
	onMarkAsRead?: () => void;
	isMarkingAsRead?: boolean;
	emptyAction?: Snippet;
	connections?: Snippet<[{ articleId: string | null }]>;
}

const {
	reader,
	hasRail = false,
	publishedAt = null,
	excerpt = null,
	fallbackDescription = null,
	next = null,
	onMarkAsRead,
	isMarkingAsRead = false,
	emptyAction,
	connections,
}: Props = $props();

let headingEl = $state<HTMLElement | null>(null);

$effect(() => {
	void reader.articleUrl;
	if (headingEl && takeHeadingFocus()) {
		headingEl.focus({ preventScroll: true });
	}
});

$effect(() => {
	const body = reader.articleBodyEl;
	const articleId = reader.effectiveArticleId;
	void reader.articleContent;
	// A translation is not the text the passage was taken from.
	if (!body || !isUuid(articleId) || reader.translator.showTranslation) return;
	const excerpts = takeawaysOf(articleId).items.map((item) => item.excerpt);
	const content = body.querySelector(".article-content");
	return content ? markExcerpts(content, excerpts) : undefined;
});

const meta = $derived(
	[reader.sourceHost, formatDate(publishedAt)].filter(Boolean).join(" · "),
);

const hasBody = $derived(
	Boolean(reader.articleUrl) &&
		!reader.isFetching &&
		reader.contentPhase !== "failed" &&
		Boolean(reader.articleContent),
);

const translatedParagraphs = $derived.by(() => {
	const raw = reader.translator.translation;
	if (!raw) return [];
	return raw
		.split(/\n{2,}/)
		.map((paragraph) => paragraph.trim())
		.filter(Boolean);
});

const languageNames = new Intl.DisplayNames(["en"], { type: "language" });

const translationStatus = $derived.by(() => {
	const { isTranslating, translationError, translation, isPartial } =
		reader.translator;
	if (isTranslating) return "Translating…";
	const language = languageNames.of(reader.translator.targetLanguage);
	if (translationError) {
		return translation ? `Interrupted · ${language}` : "No translation";
	}
	return isPartial ? `Partly translated · ${language}` : language;
});
</script>

{#snippet fromFeed()}
	{#if fallbackDescription}
		<Section title="What the feed sent">
			<p
				class="t-reading feed-text"
				lang={langOf(fallbackDescription)}
				data-testid="article-fallback-summary"
			>
				{fallbackDescription}
			</p>
		</Section>
	{/if}
{/snippet}

<div class="reader" class:reader--rail={hasRail}>
	<div class="reader__main">
		<header class="masthead" data-testid="article-masthead">
			{#if meta}<p class="t-meta slate">{meta}</p>{/if}
			<h1 class="t-title title" tabindex="-1" bind:this={headingEl} lang={langOf(reader.mastheadTitle)}>{reader.mastheadTitle}</h1>
		</header>

		<ArticleReaderActions {reader} {hasRail} {onMarkAsRead} {isMarkingAsRead} />

		{#if reader.queueError || (reader.isSummaryOffScreen && !reader.summaryUnavailable)}
			<div class="notices">
				{#if reader.queueError}
					<Notice tone="bad" data-testid="reader-queue-error">{reader.queueError}</Notice>
				{/if}
				{#if reader.isSummaryOffScreen && !reader.summaryUnavailable}
					{@const hasFailed = Boolean(reader.summarizer.summaryError)}
					<!-- A failed summary already announces itself where it is. -->
					<Notice
						tone={hasFailed ? "bad" : "ok"}
						role={hasFailed ? undefined : "status"}
						data-testid="reader-summary-notice"
					>
						{hasFailed ? "Could not summarize this article." : "Summary added."}
						{#snippet action()}
							<Button variant="quiet" onclick={reader.showSummary}>
								{hasFailed ? "Show details" : "Show summary"}
							</Button>
						{/snippet}
					</Notice>
				{/if}
			</div>
		{/if}

		<ArticleSummaryBlock {reader} />

		{#if !reader.articleUrl}
			<StateBlock
				state="error"
				title="Could not load this article."
				text="No address was given for it."
				actions={emptyAction}
			/>
		{:else if reader.isFetching}
			<StateBlock
				state="loading"
				label={reader.pendingLabel.replace(/…$/, "")}
				testId="article-content-pending"
			/>
			{@render fromFeed()}
		{:else if reader.contentPhase === "failed"}
			<div class="failed" data-testid="article-content-failed">
				<Notice tone="bad">{reader.contentError}</Notice>
				<div class="a-btnrow">
					<Button variant="secondary" onclick={reader.handleFetch} data-testid="retry-content">
						Retry
					</Button>
					<Button
						variant="secondary"
						href={reader.articleUrl}
						target="_blank"
						rel="noopener noreferrer"
						data-testid="read-original-link"
					>
						Open original
					</Button>
				</div>
			</div>
			{@render fromFeed()}
		{:else if reader.articleContent}
			<div
				class="article-surface"
				data-testid="article-content-surface"
				bind:this={reader.articleBodyEl}
			>
				{#if reader.translator.showTranslation}
					<section
						class="translation-head"
						data-testid="article-translation-banner"
						aria-label="Article translation controls"
					>
						<h2 class="t-section">Translation by Alt</h2>
						<p class="t-meta slate" role="status">{translationStatus}</p>
						<div class="a-acts">
							<Button
								variant="quiet"
								data-testid="translation-show-original"
								onclick={reader.toggleTranslationView}
							>
								Show original
							</Button>
							{#if !reader.translator.isTranslating}
								<Button
									variant="quiet"
									data-testid="translation-retranslate"
									onclick={reader.handleRetranslate}
								>
									Translate again
								</Button>
							{/if}
						</div>
					</section>

					{#if reader.translator.translationError && !reader.translator.translation}
						<Notice tone="bad" data-testid="article-translation-error">
							Could not translate this article. The original is unchanged.
						</Notice>
					{:else if reader.translator.isTranslating && translatedParagraphs.length === 0}
						<StateBlock
							state="loading"
							label="Translating article"
							testId="article-translation-pending"
						/>
					{:else}
						<div
							class="article-content article-translation"
							data-testid="article-translation-body"
							lang={langOf(reader.translator.translation)}
						>
							{#each translatedParagraphs as paragraph, index (index)}
								<p>{paragraph}</p>
							{/each}
						</div>
						{#if reader.translator.translationError}
							<Notice tone="bad" data-testid="translation-interrupted">
								Could not finish the translation. What is shown is incomplete.
							</Notice>
						{:else if reader.translator.isPartial}
							<p class="t-meta slate" data-testid="translation-partial">
								This article is too long to translate in full. Only the first part is shown.
							</p>
						{/if}
					{/if}
				{:else}
					<RenderFeedDetails
						content={reader.articleContent}
						articleUrl={reader.articleUrl}
					/>
				{/if}
				<div
					class="reading-end-sentinel"
					hidden={reader.translator.showTranslation && reader.translator.isTranslating}
					bind:this={reader.endSentinelEl}
					aria-hidden="true"
				></div>
			</div>
		{:else}
			<StateBlock state="empty" title="No content available." />
		{/if}
	</div>

	<!-- One takeaway form at every width, so a rotation keeps what is half written. -->
	<aside
		class="reader__side"
		data-testid={hasRail ? "article-rail" : undefined}
		aria-label={hasRail ? "Article details" : "Your takeaways"}
	>
		{#if hasBody}
			<ArticleCaptureBar
				articleId={reader.effectiveArticleId}
				articleTitle={reader.articleTitle}
				quiet={hasRail}
			/>
		{/if}
		{#if hasRail}
			<ArticleEditorialRail {reader} {excerpt} {publishedAt} />
		{/if}
	</aside>

	<div class="reader__end">
		{#if next}
			<Section title={next.heading} data-testid="reader-next-article">
				{#if next.meta}<p class="t-meta slate next-meta">{next.meta}</p>{/if}
				<p class={hasBody ? "t-title" : "t-row"} lang={langOf(next.title)}>{next.title}</p>
				<div class="next-act">
					<Button
						variant={hasBody ? "primary" : "quiet"}
						class={hasBody ? "next-wide" : undefined}
						onclick={next.onread}
					>
						Read next
					</Button>
				</div>
			</Section>
		{/if}
		{#if hasBody && connections}
			{@render connections({ articleId: reader.effectiveArticleId })}
		{/if}
	</div>
</div>

<style>
	.reader {
		min-width: 0;
		max-width: var(--measure);
		margin: 0 auto;
	}

	.reader__main,
	.reader__side,
	.reader__end {
		min-width: 0;
	}

	.reader__main > :global(* + *) {
		margin-top: var(--space-4);
	}

	.masthead {
		padding-top: var(--space-5);
	}

	.title {
		margin-top: var(--space-1);
	}

	.notices {
		position: sticky;
		top: var(--notice-top, 0);
		z-index: 1;
		background: var(--surface-bg);
	}

	.failed > :global(* + *) {
		margin-top: var(--space-4);
	}

	.feed-text,
	.next-meta {
		margin-top: var(--space-2);
	}

	.article-surface {
		min-width: 0;
	}

	.article-surface :global(::highlight(yours)) {
		text-decoration: underline;
		text-decoration-color: var(--alt-pencil);
		text-decoration-thickness: var(--rule-pencil);
		text-underline-offset: 6px;
	}

	.translation-head {
		margin-bottom: var(--space-4);
		padding: var(--space-3) var(--space-4) 0;
		background: var(--surface-2);
	}

	.article-translation p {
		white-space: pre-line;
	}

	.reading-end-sentinel {
		height: 1px;
		margin-top: -1px;
		pointer-events: none;
	}

	.next-act {
		margin-top: var(--space-4);
	}

	.next-act,
	.failed > .a-btnrow {
		max-width: var(--measure);
	}

	.next-act > :global(.next-wide) {
		width: 100%;
	}

	@media (width >= 64rem) {
		.title {
			font-size: var(--text-lead);
			line-height: var(--text-lead--line-height);
		}

		.reader--rail {
			display: grid;
			max-width: var(--spread);
			margin: 0;
			grid-template-columns: minmax(0, var(--measure-wide)) minmax(16rem, 20rem);
			grid-template-rows: auto 1fr;
			grid-template-areas: "main side" "end side";
			justify-content: space-between;
			column-gap: var(--space-10);
		}

		.reader--rail .reader__main {
			grid-area: main;
		}

		.reader--rail .article-surface {
			--measure: var(--measure-wide);
		}

		.reader--rail .reader__end {
			grid-area: end;
		}

		.reader--rail .reader__side {
			grid-area: side;
			position: sticky;
			top: var(--rail-top, var(--space-4));
			align-self: start;
			max-height: var(--rail-max-height, calc(100vh - var(--space-7)));
			overflow-y: auto;
			/* The scroll box would otherwise clip the focus ring at its sides. */
			margin-inline: calc(-1 * var(--space-1));
			padding-inline: var(--space-1);
		}

		/* Beside the title, not a screenful below it. */
		.reader--rail .reader__side > :global(:first-child) {
			margin-top: var(--space-5);
			border-top: 0;
		}
	}
</style>
