<script lang="ts">
import { Languages, Loader2, RefreshCw } from "@lucide/svelte";
import type { Snippet } from "svelte";
import RenderFeedDetails from "#lib/components/mobile/RenderFeedDetails.svelte";
import PageKicker from "#lib/components/recap/job-status/PageKicker.svelte";
import { Button } from "#lib/components/ui/button/index.js";
import {
	READ_ORIGINAL_LABEL,
	TRY_AGAIN_LABEL,
} from "#lib/utils/articleContentState.js";
import ArticleCaptureBar from "./ArticleCaptureBar.svelte";
import ArticleSummaryBlock from "./ArticleSummaryBlock.svelte";
import type { ArticleReader } from "./createArticleReader.svelte.js";

interface Props {
	reader: ArticleReader;
	showInlineSummary?: boolean;
	fallbackDescription?: string | null;
	emptyAction?: Snippet;
	connections?: Snippet<[{ articleId: string | null }]>;
}

const {
	reader,
	showInlineSummary = true,
	fallbackDescription = null,
	emptyAction,
	connections,
}: Props = $props();

const translatedParagraphs = $derived.by(() => {
	const raw = reader.translator.translation;
	if (!raw) return [];
	return raw
		.split(/\n{2,}/)
		.map((paragraph) => paragraph.trim())
		.filter(Boolean);
});

const translationLabel = $derived.by(() => {
	if (reader.translator.translationError) return "TRANSLATION INTERRUPTED";
	return reader.translator.isPartial ? "PARTIALLY TRANSLATED" : "TRANSLATED";
});
</script>

<PageKicker
	testId="article-masthead"
	kicker={reader.mastheadKicker}
	title={reader.mastheadTitle}
/>

{#if reader.queueError}
	<p class="queue-error" role="alert" data-testid="reader-queue-error">
		{reader.queueError}
	</p>
{/if}

{#if showInlineSummary}
	<ArticleSummaryBlock {reader} />
{/if}

{#if !reader.articleUrl}
	<div class="placeholder">
		<p>No article URL provided. Unable to load content.</p>
		{#if emptyAction}
			{@render emptyAction()}
		{/if}
	</div>
{:else if reader.isFetching}
	<div
		class="placeholder placeholder--center"
		data-testid="article-content-pending"
	>
		<Loader2 class="h-5 w-5 animate-spin" />
		<span>{reader.pendingLabel}</span>
	</div>
	{#if fallbackDescription}
		<p class="fallback-description" data-testid="article-fallback-summary">
			{fallbackDescription}
		</p>
	{/if}
{:else if reader.contentPhase === "failed"}
	<div class="placeholder" data-testid="article-content-failed" role="alert">
		<p class="placeholder__error">{reader.contentError}</p>
		<div class="placeholder-remedies">
			<Button
				variant="outline"
				onclick={reader.handleFetch}
				data-testid="retry-content"
				class="placeholder-cta mt-1"
			>
				{TRY_AGAIN_LABEL}
			</Button>
			<a
				href={reader.articleUrl}
				target="_blank"
				rel="noopener noreferrer"
				class="placeholder-link"
				data-testid="read-original-link"
			>
				{READ_ORIGINAL_LABEL}
			</a>
		</div>
	</div>
	{#if fallbackDescription}
		<p class="fallback-description" data-testid="article-fallback-summary">
			{fallbackDescription}
		</p>
	{/if}
{:else if reader.articleContent}
	<div
		class="article-surface"
		data-testid="article-content-surface"
		bind:this={reader.articleBodyEl}
	>
		{#if reader.translator.showTranslation}
			<section
				class="translation-banner"
				class:translation-banner--error={Boolean(
					reader.translator.translationError && !reader.translator.translation,
				)}
				data-testid="article-translation-banner"
				aria-label="Article translation controls"
			>
				<div class="translation-banner__status">
					{#if reader.translator.isTranslating}
						<Loader2 class="h-3.5 w-3.5 animate-spin" />
						<span>TRANSLATING ({reader.translator.targetLanguage.toUpperCase()})…</span>
					{:else if reader.translator.translationError && !reader.translator.translation}
						<Languages class="h-3.5 w-3.5" />
						<span>TRANSLATION ERROR</span>
					{:else}
						<Languages class="h-3.5 w-3.5" />
						<span>{translationLabel} · {reader.translator.targetLanguage.toUpperCase()}</span>
					{/if}
				</div>
				<div class="translation-banner__controls">
					<button
						type="button"
						class="translation-ctrl-btn"
						data-testid="translation-show-original"
						onclick={reader.toggleTranslationView}
					>
						Show original
					</button>
					{#if !reader.translator.isTranslating}
						<button
							type="button"
							class="translation-ctrl-btn"
							data-testid="translation-retranslate"
							onclick={reader.handleRetranslate}
						>
							<RefreshCw class="h-3 w-3" />
							<span>Re-translate</span>
						</button>
					{/if}
				</div>
			</section>

			{#if reader.translator.translationError && !reader.translator.translation}
				<div
					class="translation-error"
					role="alert"
					data-testid="article-translation-error"
				>
					<p>{reader.translator.translationError}</p>
				</div>
			{:else if reader.translator.isTranslating && translatedParagraphs.length === 0}
				<div
					class="placeholder placeholder--center"
					data-testid="article-translation-pending"
				>
					<Loader2 class="h-5 w-5 animate-spin" />
					<span>Translating article…</span>
				</div>
			{:else}
				<div
					class="article-content article-translation"
					data-testid="article-translation-body"
				>
					{#each translatedParagraphs as paragraph, index (index)}
						<p>{paragraph}</p>
					{/each}
					{#if reader.translator.translationError}
						<p
							class="translation-interrupted"
							data-testid="translation-interrupted"
							role="alert"
						>
							Stream interrupted. Translation may be incomplete.
						</p>
					{:else if reader.translator.isPartial}
						<p class="translation-partial" data-testid="translation-partial">
							This article is too long to translate in full. Only the first part is shown.
						</p>
					{/if}
				</div>
			{/if}
		{:else}
			<RenderFeedDetails
				feedDetails={{
					content: reader.articleContent,
					article_id: reader.fetchedArticleId ?? "",
					og_image_url: "",
					og_image_proxy_url: "",
				}}
				error={null}
			/>
		{/if}
		<div
			class="reading-end-sentinel"
			hidden={reader.translator.showTranslation && reader.translator.isTranslating}
			bind:this={reader.endSentinelEl}
			aria-hidden="true"
		></div>
	</div>
	<ArticleCaptureBar
		articleId={reader.effectiveArticleId}
		articleTitle={reader.articleTitle}
	/>
	{#if connections}
		{@render connections({ articleId: reader.effectiveArticleId })}
	{/if}
{:else}
	<div class="placeholder">
		<p>No content available.</p>
	</div>
{/if}

<style>
	.article-surface {
		min-width: 0;
	}

	.reading-end-sentinel {
		height: 1px;
		margin-top: -1px;
		pointer-events: none;
	}

	.placeholder {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 0.75rem;
		padding: 3rem 1rem;
		color: var(--alt-slate, #666666);
		text-align: center;
	}

	.placeholder--center {
		flex-direction: row;
	}

	.placeholder__error {
		color: var(--alt-error, #8c1d1d);
		margin: 0;
	}

	.placeholder-remedies {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 1rem;
		flex-wrap: wrap;
	}

	.placeholder-link {
		font-size: 0.8125rem;
		font-weight: 600;
		color: var(--alt-primary, #2f4f4f);
		text-decoration: underline;
		text-underline-offset: 0.2em;
		min-height: 44px;
		display: inline-flex;
		align-items: center;
	}

	.fallback-description {
		margin: 0;
		font-family: var(--font-body);
		font-size: 0.95rem;
		line-height: 1.7;
		color: var(--alt-charcoal, #1a1a1a);
	}

	.queue-error {
		margin: 0;
		padding: 0.5rem 0.75rem;
		font-family: var(--font-body);
		font-size: 0.82rem;
		color: var(--alt-error, #8c1d1d);
		background: var(--surface-2, #f5f4f1);
		border-left: 3px solid var(--alt-error, #8c1d1d);
	}

	.translation-banner {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem 0.75rem;
		margin-bottom: 1.25rem;
		padding: 0.6rem 0.85rem;
		background: var(--surface-2, #f5f4f1);
		border: 1px solid var(--surface-border, #c8c8c8);
		border-left: 3px solid var(--alt-primary, #2f4f4f);
	}

	.translation-banner--error {
		border-left-color: var(--alt-error, #8c1d1d);
	}

	.translation-banner__status {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		font-family: var(--font-mono);
		font-size: 0.68rem;
		font-weight: 600;
		letter-spacing: 0.12em;
		text-transform: uppercase;
		color: var(--alt-slate, #555555);
	}

	.translation-banner__controls {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
	}

	.translation-ctrl-btn {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
		font-family: var(--font-body);
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--alt-primary, #2f4f4f);
		background: transparent;
		border: 1px solid var(--surface-border, #c8c8c8);
		padding: 0.25rem 0.6rem;
		cursor: pointer;
		transition: background 0.15s ease;
	}

	.translation-ctrl-btn:hover {
		background: var(--surface-hover, #f3f1ed);
	}

	@media (max-width: 639px) {
		.translation-ctrl-btn {
			min-height: 36px;
			padding: 0.35rem 0.65rem;
		}
	}

	.article-translation p {
		white-space: pre-line;
	}

	.translation-error {
		padding: 0.9rem 1rem;
		background: var(--surface-2, #f5f4f1);
		border: 1px solid var(--surface-border, #c8c8c8);
		border-left: 3px solid var(--alt-error, #8c1d1d);
		color: var(--alt-error, #8c1d1d);
		font-family: var(--font-body);
		font-size: 0.92rem;
	}

	.translation-error p {
		margin: 0;
	}

	.translation-partial {
		margin: 1rem 0 0;
		padding-left: 0.75rem;
		border-left: 3px solid var(--alt-primary, #2f4f4f);
		font-family: var(--font-body);
		font-size: 0.85rem;
		color: var(--alt-slate, #555555);
	}

	.translation-interrupted {
		margin: 1rem 0 0;
		padding-left: 0.75rem;
		border-left: 3px solid var(--alt-error, #8c1d1d);
		font-family: var(--font-body);
		font-size: 0.85rem;
		color: var(--alt-error, #8c1d1d);
	}
</style>
