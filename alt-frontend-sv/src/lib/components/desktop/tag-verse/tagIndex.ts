import type { TagCloudItem } from "#lib/connect/index.js";

export const DETAIL_PANEL_WIDTH_PX = 400;

export function sortTagsForIndex(
	tags: readonly TagCloudItem[],
): TagCloudItem[] {
	return [...tags].sort((a, b) => {
		if (b.articleCount !== a.articleCount) {
			return b.articleCount - a.articleCount;
		}
		return a.tagName.localeCompare(b.tagName);
	});
}

export function filterTagsForIndex(
	tags: readonly TagCloudItem[],
	query: string,
): TagCloudItem[] {
	const sorted = sortTagsForIndex(tags);
	const normalized = query.trim().toLowerCase();
	if (!normalized) {
		return sorted;
	}
	return sorted.filter((tag) => tag.tagName.toLowerCase().includes(normalized));
}

export function sumTagArticleCounts(tags: readonly TagCloudItem[]): number {
	let sum = 0;
	for (const tag of tags) {
		sum += tag.articleCount;
	}
	return sum;
}

export function formatCountLabel(
	count: number,
	singular: string,
	plural = `${singular}s`,
): string {
	return `${count} ${count === 1 ? singular : plural}`;
}

export interface TagTopic {
	clusterId: number;
	label: string;
	tags: TagCloudItem[];
}

// Named like the 3D view's Topics key, without pulling three.js in with its scene model.
export function groupTagsByTopic(
	all: readonly TagCloudItem[],
	shown: readonly TagCloudItem[],
): TagTopic[] {
	const named = sortTagsForIndex(all);
	const ids = [...new Set(shown.map((tag) => Math.max(0, tag.clusterId)))];
	return ids
		.sort((a, b) => (a || Infinity) - (b || Infinity))
		.map((clusterId) => ({
			clusterId,
			label: clusterId
				? named
						.filter((tag) => tag.clusterId === clusterId)
						.slice(0, 2)
						.map((tag) => tag.tagName)
						.join(" · ")
				: "Other tags",
			tags: shown.filter((tag) => Math.max(0, tag.clusterId) === clusterId),
		}));
}
