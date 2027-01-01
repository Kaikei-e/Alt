import {
	AnnotationStance,
	type ArticleAnnotationItem,
	deleteArticleAnnotation,
	listArticleAnnotations,
	listTakeaways,
	resolveTakeawayQuestion,
	saveArticleAnnotation,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { uuidv7 } from "#lib/utils/uuidv7.js";

// The list lags a few seconds behind writes, so what this tab just saved or removed is laid over what the server returns.
const LOCAL_OVERLAY_TTL_MS = 15_000;
// After a removal the next row moves up under the pointer.
const DOUBLE_PRESS_MS = 500;
const LIST_LIMIT = 20;
const TAKEAWAY_PAGE_SIZE = 50;
const TAKEAWAY_PAGES = 5;

export interface TakeawayInput {
	stance: AnnotationStance;
	excerpt: string;
	note: string;
}

/** One article's takeaways, kept apart so that a late answer lands here and not in the article now on the screen. */
export class ArticleTakeaways {
	items = $state<ArticleAnnotationItem[]>([]);
	hasLoadFailed = $state(false);
	isSaving = $state(false);
	removingId = $state<string | null>(null);
	errorMessage = $state<string | null>(null);
	/** Questions known to be unanswered. */
	openQuestions = $state<string[]>([]);
	/** Holds presses while a Resolve that arrived late moves the buttons beside it. */
	readonly presses = createPressHold();

	#loadSeq = 0;
	#removedAt = -Infinity;
	#unsent: { content: string; clientEventId: string } | null = null;
	#saved = new Map<string, { item: ArticleAnnotationItem; until: number }>();
	#removed = new Map<string, number>();
	#open = new Set<string>();
	#answered = new Set<string>();

	constructor(readonly articleId: string) {}

	async load(): Promise<void> {
		const seq = ++this.#loadSeq;
		try {
			const listed = await listArticleAnnotations(
				getReadingTransport(),
				[this.articleId],
				LIST_LIMIT,
			);
			if (seq !== this.#loadSeq) return;
			this.items = this.#withLocalChanges(listed);
			this.hasLoadFailed = false;
			if (
				this.items.some((item) => item.stance === AnnotationStance.QUESTION)
			) {
				void this.#loadOpenQuestions();
			}
		} catch {
			if (seq === this.#loadSeq) this.hasLoadFailed = true;
		}
	}

	// Newest first, so the search can stop once it is past the oldest question.
	async #loadOpenQuestions(): Promise<void> {
		const questions = this.items.filter(
			(item) =>
				item.stance === AnnotationStance.QUESTION &&
				!this.#answered.has(item.annotationId),
		);
		const wanted = new Set(questions.map((item) => item.annotationId));
		const oldest = Math.min(
			...questions.map((item) => item.createdAt?.getTime() ?? 0),
		);
		let pageToken = "";
		try {
			for (let page = 0; wanted.size > 0 && page < TAKEAWAY_PAGES; page++) {
				const listed = await listTakeaways(getReadingTransport(), {
					pageSize: TAKEAWAY_PAGE_SIZE,
					pageToken,
				});
				for (const { annotationId, resolvedAt } of listed.items) {
					if (!wanted.delete(annotationId)) continue;
					if (resolvedAt) this.#open.delete(annotationId);
					else this.#open.add(annotationId);
				}
				if (this.#showOpenQuestions()) this.presses.start();
				const last = listed.items.at(-1)?.createdAt?.getTime();
				pageToken = listed.nextPageToken;
				if (!pageToken || (last !== undefined && last < oldest)) return;
			}
		} catch {
			// What was read before the failure stands.
		}
	}

	/** Returns whether a question joined the list. */
	#showOpenQuestions(): boolean {
		const open = [...this.#open].filter((id) => !this.#answered.has(id));
		const hasNew = open.some((id) => !this.openQuestions.includes(id));
		this.openQuestions = open;
		return hasNew;
	}

	async resolve(annotationId: string, note: string): Promise<boolean> {
		try {
			await resolveTakeawayQuestion(getReadingTransport(), annotationId, note);
		} catch {
			return false;
		}
		this.#answered.add(annotationId);
		this.#showOpenQuestions();
		return true;
	}

	async save(input: TakeawayInput): Promise<boolean> {
		const content = JSON.stringify([input.stance, input.excerpt, input.note]);
		// A lost answer may hide a write that succeeded; the server folds a retry under the same id into it.
		if (this.#unsent?.content !== content) {
			this.#unsent = { content, clientEventId: uuidv7() };
		}
		this.isSaving = true;
		this.errorMessage = null;
		try {
			const item = await saveArticleAnnotation(getReadingTransport(), {
				articleId: this.articleId,
				...input,
				clientEventId: this.#unsent.clientEventId,
			});
			this.#unsent = null;
			this.#saved.set(item.annotationId, {
				item,
				until: Date.now() + LOCAL_OVERLAY_TTL_MS,
			});
			this.items = this.#withLocalChanges(this.items);
			if (item.stance === AnnotationStance.QUESTION) {
				this.#open.add(item.annotationId);
				this.#showOpenQuestions();
			}
			return true;
		} catch {
			this.errorMessage =
				"Could not save your takeaway. Your text is still here.";
			return false;
		} finally {
			this.isSaving = false;
		}
	}

	async remove(annotationId: string): Promise<void> {
		if (this.removingId) return;
		if (performance.now() - this.#removedAt < DOUBLE_PRESS_MS) return;
		this.removingId = annotationId;
		this.errorMessage = null;
		try {
			await deleteArticleAnnotation(getReadingTransport(), annotationId);
			this.#removed.set(annotationId, Date.now() + LOCAL_OVERLAY_TTL_MS);
			this.items = this.#withLocalChanges(this.items);
			this.#removedAt = performance.now();
		} catch {
			this.errorMessage = "Could not remove the takeaway. It is still saved.";
		} finally {
			this.removingId = null;
		}
	}

	#withLocalChanges(items: ArticleAnnotationItem[]): ArticleAnnotationItem[] {
		const now = Date.now();
		for (const [id, { until }] of this.#saved) {
			if (until <= now) this.#saved.delete(id);
		}
		for (const [id, until] of this.#removed) {
			if (until <= now) this.#removed.delete(id);
		}
		const known = new Set(items.map((item) => item.annotationId));
		const missing = [...this.#saved.values()]
			.map(({ item }) => item)
			.filter((item) => !known.has(item.annotationId))
			.reverse();
		return [...missing, ...items].filter(
			(item) => !this.#removed.has(item.annotationId),
		);
	}
}

const byArticle = new Map<string, ArticleTakeaways>();

export function takeawaysOf(articleId: string): ArticleTakeaways {
	let takeaways = byArticle.get(articleId);
	if (!takeaways) {
		takeaways = new ArticleTakeaways(articleId);
		byArticle.set(articleId, takeaways);
	}
	return takeaways;
}
