<script lang="ts">
import { tick } from "svelte";
import {
	AnnotationStance,
	type ArticleAnnotationItem,
} from "#lib/connect/reading.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import {
	buildArticleAugurHref,
	MAX_CURATION_TEXT_LENGTH,
} from "#lib/reading/curation-helpers.js";
import TakeawayEntry from "#lib/reading/TakeawayEntry.svelte";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import Button from "#lib/ui/Button.svelte";
import { formatDate } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import TextField from "#lib/ui/TextField.svelte";
import type { ArticleTakeaways } from "./article-takeaways.svelte.js";

interface Props {
	takeaways: ArticleTakeaways;
	articleTitle?: string | null;
}

const { takeaways, articleTitle = null }: Props = $props();

let listEl = $state<HTMLElement | null>(null);
let resolvingId = $state<string | null>(null);
let resolveNote = $state("");
let isResolving = $state(false);
let hasFailed = $state(false);
let announcement = $state("");
// A form that closes moves the rows below it up, under a second tap.
const moved = createPressHold();

keepDraft(
	() => (resolvingId ? `resolve:${resolvingId}` : null),
	() => resolveNote,
	(kept: string | undefined) => {
		resolveNote = kept ?? "";
	},
);

function augurHrefFor(ann: ArticleAnnotationItem): string {
	return buildArticleAugurHref({
		question: ann.note.trim() || ann.excerpt.trim(),
		articleTitle,
		articleId: ann.articleId,
	});
}

function questionLabel(ann: ArticleAnnotationItem): string | undefined {
	if (ann.stance !== AnnotationStance.QUESTION) return undefined;
	return ["Your question", formatDate(ann.createdAt)]
		.filter(Boolean)
		.join(", ");
}

async function focusRow(annotationId: string, selector: string) {
	await tick();
	listEl
		?.querySelector<HTMLElement>(`[data-row="${annotationId}"] ${selector}`)
		?.focus();
}

async function startResolve(annotationId: string) {
	if (resolvingId !== annotationId) {
		if (resolvingId) moved.start();
		hasFailed = false;
		resolveNote = "";
		resolvingId = annotationId;
	}
	await focusRow(annotationId, "input");
}

function cancelResolve(annotationId: string) {
	moved.start();
	dropDraft(`resolve:${annotationId}`);
	resolvingId = null;
	resolveNote = "";
	hasFailed = false;
	void focusRow(annotationId, "[data-resolve]");
}

async function submitResolve(annotationId: string) {
	if (isResolving || moved.held()) return;
	isResolving = true;
	hasFailed = false;
	if (await takeaways.resolve(annotationId, resolveNote.trim())) {
		dropDraft(`resolve:${annotationId}`);
		moved.start();
		resolvingId = null;
		resolveNote = "";
		announcement = "Question marked as resolved";
		void focusRow(annotationId, "a");
	} else {
		hasFailed = true;
	}
	isResolving = false;
}
</script>

<p class="sr-only" role="status">{announcement}</p>

{#if takeaways.items.length > 0}
	<ul data-testid="article-takeaway-list" bind:this={listEl}>
		{#each takeaways.items as ann (ann.annotationId)}
			<li data-row={ann.annotationId}>
				<TakeawayEntry
					stance={ann.stance}
					label={questionLabel(ann)}
					note={ann.note}
					excerpt={ann.excerpt}
				>
					{#snippet actions()}
						{#if takeaways.openQuestions.includes(ann.annotationId)}
							<button
								type="button"
								data-resolve
								aria-expanded={resolvingId === ann.annotationId}
								onclick={() => void startResolve(ann.annotationId)}
							>
								Resolve
							</button>
						{/if}
						<a href={augurHrefFor(ann)}>Ask Augur</a>
						<button
							type="button"
							aria-label="Remove takeaway"
							aria-disabled={takeaways.removingId === ann.annotationId}
							onclick={() => {
								if (!moved.held()) void takeaways.remove(ann.annotationId);
							}}
						>
							Remove
						</button>
					{/snippet}
				</TakeawayEntry>
				{#if resolvingId === ann.annotationId}
					<form
						data-testid="article-resolve-form"
						onsubmit={(e) => {
							e.preventDefault();
							void submitResolve(ann.annotationId);
						}}
					>
						<TextField
							label="Resolution note"
							placeholder="How was it answered?"
							maxlength={MAX_CURATION_TEXT_LENGTH}
							bind:value={resolveNote}
						/>
						<div class="a-acts">
							<Button variant="secondary" type="submit" busy={isResolving}>
								Save
							</Button>
							<Button variant="quiet" onclick={() => cancelResolve(ann.annotationId)}>
								Cancel
							</Button>
						</div>
					</form>
					{#if hasFailed}
						<div class="failed">
							<Notice tone="bad">Could not resolve this question.</Notice>
						</div>
					{/if}
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<style>
	ul {
		margin-bottom: var(--space-5);
	}

	form,
	.failed {
		margin-top: var(--space-3);
	}

	form > :global(* + *) {
		margin-top: var(--space-3);
	}
</style>
