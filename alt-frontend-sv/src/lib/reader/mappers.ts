import type { TagTrailArticle } from "#lib/connect/index.js";
import type { KnowledgeHomeItemData } from "#lib/connect/knowledge_home.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import type { SearchFeedItem } from "#lib/schema/search.js";
import { formatPublishedDate } from "#lib/utils/feed.js";
import type { ReaderArticleItem } from "./types.js";

const arrivalTime = (feed: { created_at?: string; published?: string }) =>
	formatPublishedDate(feed.created_at || feed.published) ||
	feed.published ||
	null;

export function renderFeedToReaderItem(feed: RenderFeed): ReaderArticleItem {
	return {
		articleId: feed.articleId ?? null,
		url: feed.normalizedUrl || feed.link,
		title: feed.title ?? null,
		author: feed.author ?? null,
		publishedAt: arrivalTime(feed),
		tagsLabel: feed.mergedTagsLabel || null,
		fallbackDescription: feed.description || null,
		excerpt: feed.excerpt || null,
	};
}

export function searchFeedItemToReaderItem(
	item: SearchFeedItem,
): ReaderArticleItem {
	return {
		articleId: item.article_id ?? null,
		url: item.link,
		title: item.title ?? null,
		author: item.author?.name || item.authors?.[0]?.name || null,
		publishedAt: arrivalTime(item),
		tagsLabel: item.tags?.join(" · ") || null,
		fallbackDescription: item.description || null,
		excerpt: item.description || null,
	};
}

export function tagTrailArticleToReaderItem(
	article: TagTrailArticle,
): ReaderArticleItem {
	return {
		articleId: article.id || null,
		url: article.link,
		title: article.title ?? null,
		author: article.feedTitle ?? null,
		publishedAt: article.publishedAt ?? null,
	};
}

export function knowledgeHomeItemToReaderItem(
	item: KnowledgeHomeItemData,
): ReaderArticleItem {
	const articleId = item.itemKey.startsWith("article:")
		? item.itemKey.slice(8)
		: item.articleId;
	const url = item.url ?? "";
	const readySummary =
		item.summaryState === "ready" ? item.summaryExcerpt?.trim() || null : null;
	return {
		articleId: articleId || null,
		url,
		title: item.title ?? null,
		publishedAt: item.publishedAt
			? new Date(item.publishedAt).toLocaleDateString()
			: null,
		tagsLabel: (item.tags ?? []).join(" · ") || null,
		fallbackDescription: null,
		excerpt: null,
		initialSummary: readySummary,
	};
}
