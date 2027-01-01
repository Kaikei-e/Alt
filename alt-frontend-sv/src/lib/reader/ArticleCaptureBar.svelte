<script lang="ts">
import {
	type AnnotationStance,
	type ArticleAnnotationItem,
} from "#lib/connect/reading.js";
import {
	ANNOTATION_STANCE_OPTIONS,
	buildArticleAugurHref,
	clampMicroText,
	MAX_CURATION_TEXT_LENGTH,
} from "#lib/reading/curation-helpers.js";
import { isUuid } from "#lib/reading/reading-events.js";
import TakeawayEntry from "#lib/reading/TakeawayEntry.svelte";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import Segmented from "#lib/ui/Segmented.svelte";
import TextField from "#lib/ui/TextField.svelte";
import { takeawaysOf } from "./article-takeaways.svelte.js";

interface Props {
	articleId: string | null;
	articleTitle?: string | null;
	/** Beside the article, saving stays a quiet button. */
	quiet?: boolean;
}

const { articleId, articleTitle = null, quiet = false }: Props = $props();

const validArticleId = $derived(isUuid(articleId) ? articleId : null);
const takeaways = $derived(validArticleId ? takeawaysOf(validArticleId) : null);

let activeStance = $state<AnnotationStance | null>(null);
let excerpt = $state("");
let note = $state("");
let quoteOpenFor = $state<string | null>(null);

const activeOption = $derived(
	ANNOTATION_STANCE_OPTIONS.find((opt) => opt.stance === activeStance) ?? null,
);

const canSave = $derived(
	Boolean(
		takeaways &&
			activeStance !== null &&
			!takeaways.isSaving &&
			(excerpt.trim().length > 0 || note.trim().length > 0),
	),
);

$effect(() => {
	void takeaways?.load();
});

const draftName = (field: string) =>
	validArticleId && `takeaway:${validArticleId}:${field}`;

function forgetTakeaway(id: string) {
	for (const field of ["stance", "excerpt", "note"]) {
		dropDraft(`takeaway:${id}:${field}`);
	}
	if (id === validArticleId) handleCancel();
}

keepDraft(
	() => draftName("stance"),
	() => (activeStance === null ? "" : String(activeStance)),
	(saved) => {
		activeStance = saved ? Number(saved) : null;
	},
);
keepDraft(
	() => draftName("excerpt"),
	() => excerpt,
	(saved) => {
		excerpt = saved;
	},
);
keepDraft(
	() => draftName("note"),
	() => note,
	(saved) => {
		note = saved;
	},
);

function readWindowSelection(): string {
	if (typeof window === "undefined") return "";
	const raw = window.getSelection?.()?.toString() ?? "";
	return clampMicroText(raw, MAX_CURATION_TEXT_LENGTH);
}

function selectStance(stance: AnnotationStance) {
	if (takeaways) takeaways.errorMessage = null;
	if (activeStance === stance && !excerpt.trim() && !note.trim()) {
		activeStance = null;
		return;
	}
	activeStance = stance;
	if (!excerpt.trim()) {
		const selected = readWindowSelection();
		if (selected) {
			excerpt = selected;
		}
	}
}

function handleUseSelection() {
	const selected = readWindowSelection();
	if (selected) {
		excerpt = selected;
	}
}

function addQuote() {
	quoteOpenFor = validArticleId;
	handleUseSelection();
}

function handleCancel() {
	activeStance = null;
	quoteOpenFor = null;
	excerpt = "";
	note = "";
	if (takeaways) takeaways.errorMessage = null;
}

async function handleSave() {
	const target = takeaways;
	if (!target || activeStance === null || target.isSaving) return;
	const cleanedExcerpt = clampMicroText(excerpt, MAX_CURATION_TEXT_LENGTH);
	const cleanedNote = clampMicroText(note, MAX_CURATION_TEXT_LENGTH);
	if (!cleanedExcerpt && !cleanedNote) {
		target.errorMessage = "Add a quote or a short note before saving.";
		return;
	}

	const isSaved = await target.save({
		stance: activeStance,
		excerpt: cleanedExcerpt,
		note: cleanedNote,
	});
	if (isSaved) forgetTakeaway(target.articleId);
}

function augurHrefFor(ann: ArticleAnnotationItem): string {
	const question = ann.note.trim() || ann.excerpt.trim();
	return buildArticleAugurHref({
		question,
		articleTitle,
		articleId: ann.articleId,
	});
}
</script>

{#if takeaways}
	<section
		class="a-section capture"
		aria-label="Article takeaways"
		data-testid="article-capture-bar"
	>
		<h2 class="t-section">Add a takeaway</h2>
		<div class="stances">
			<Segmented
				label="Capture stance"
				yours
				options={ANNOTATION_STANCE_OPTIONS.map((o) => ({ value: o.stance, label: o.label }))}
				value={activeStance ?? undefined}
				onchange={selectStance}
			/>
		</div>

		{#if activeOption}
			<form
				class="composer"
				data-testid="article-capture-composer"
				onsubmit={(e) => {
					e.preventDefault();
					void handleSave();
				}}
			>
				<TextField
					label="Your note"
					type="text"
					maxlength={MAX_CURATION_TEXT_LENGTH}
					placeholder={activeOption.placeholder}
					lang={langOf(note)}
					readonly={takeaways.isSaving}
					bind:value={note}
				/>

				{#if quoteOpenFor === articleId || excerpt}
					<div>
						<TextField
							label="Quote (optional)"
							multiline
							rows={2}
							placeholder="Optional quote from the article"
							maxlength={MAX_CURATION_TEXT_LENGTH}
							lang={langOf(excerpt)}
							readonly={takeaways.isSaving}
							bind:value={excerpt}
						/>
						<Button variant="quiet" onclick={handleUseSelection}>
							Use selection as quote
						</Button>
					</div>
				{:else}
					<Button variant="quiet" onclick={addQuote}>Add a quote</Button>
				{/if}

				<div class="a-acts">
					<Button variant={quiet ? "quiet" : "secondary"} type="submit" disabled={!canSave}>
						{takeaways.isSaving ? "Saving…" : "Save takeaway"}
					</Button>
					<Button variant="quiet" onclick={handleCancel}>Cancel</Button>
				</div>
			</form>
		{/if}

		{#if takeaways.errorMessage}
			<Notice tone="bad" data-testid="article-capture-error">
				{takeaways.errorMessage}
			</Notice>
		{/if}

		{#if takeaways.hasLoadFailed}
			<Notice tone="bad">
				Could not load takeaways.
				{#snippet action()}
					<Button variant="quiet" onclick={() => void takeaways.load()}>
						Retry
					</Button>
				{/snippet}
			</Notice>
		{/if}

		{#if takeaways.items.length > 0}
			<ul data-testid="article-takeaway-list">
				{#each takeaways.items as ann (ann.annotationId)}
					<li>
						<TakeawayEntry
							stance={ann.stance}
							note={ann.note}
							excerpt={ann.excerpt}
						>
							{#snippet actions()}
								<a href={augurHrefFor(ann)}>Ask Augur</a>
								<button
									type="button"
									aria-label="Remove takeaway"
									aria-disabled={takeaways.removingId === ann.annotationId}
									onclick={() => void takeaways.remove(ann.annotationId)}
								>
									Remove
								</button>
							{/snippet}
						</TakeawayEntry>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{/if}

<style>
	.stances,
	.composer {
		margin-top: var(--space-3);
	}

	.composer > :global(* + *) {
		margin-top: var(--space-3);
	}

	/* Four stances do not fit one line of the side column. */
	@media (width >= 64rem) {
		.stances :global(.a-seg) {
			grid-auto-flow: row;
			grid-template-columns: repeat(2, minmax(0, 1fr));
		}

		.stances :global(.a-seg > :nth-child(3)) {
			border-left: 0;
		}

		.stances :global(.a-seg > :nth-child(n + 3)) {
			border-top: var(--rule-control) solid var(--alt-charcoal);
		}
	}
</style>
