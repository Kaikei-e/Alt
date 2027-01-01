import type { TagCloudEdge } from "#lib/connect/articles.js";
import {
	createClientTransport,
	fetchTagCloud,
	type TagCloudItem,
} from "#lib/connect/index.js";

/** The request is capped, so a full answer may not be all of the tags. */
export const TAG_LIMIT = 300;

export interface TagCloudSnapshot {
	tags: TagCloudItem[];
	edges: TagCloudEdge[];
	query: string;
}

/** What the list and the 3D view share, so that turning the window keeps it. */
export class TagCloud {
	tags = $state.raw<TagCloudItem[]>([]);
	edges = $state.raw<TagCloudEdge[]>([]);
	isLoading = $state(true);
	error = $state<string | null>(null);
	selectedTag = $state<string | null>(null);
	query = $state("");
	isListOpen = $state(false);
	#requested = false;

	async load() {
		this.#requested = true;
		this.isLoading = this.tags.length === 0;
		this.error = null;
		try {
			const cloud = await fetchTagCloud(createClientTransport(), TAG_LIMIT);
			this.tags = cloud.tags;
			this.edges = cloud.edges;
		} catch (e) {
			// A list already on screen stays rather than turning into a failure.
			if (this.tags.length === 0) {
				this.error =
					e instanceof Error ? e.message : "The server did not answer.";
			}
		} finally {
			this.isLoading = false;
		}
	}

	/** Asks only if nothing has asked yet. */
	start() {
		if (!this.#requested) void this.load();
	}

	snapshot(): TagCloudSnapshot | null {
		const { tags, edges, query } = this;
		return tags.length === 0 ? null : { tags, edges, query };
	}

	restore(saved: TagCloudSnapshot) {
		this.tags = saved.tags;
		this.edges = saved.edges;
		this.query = saved.query;
		this.isLoading = false;
		this.error = null;
	}
}
