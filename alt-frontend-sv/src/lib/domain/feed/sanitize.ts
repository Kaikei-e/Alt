import {
	generateExcerptFromDescription,
	mergeTagsLabel,
	normalizeUrl,
} from "#lib/utils/feed.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import type { BackendFeedItem, RenderFeed, SanitizedFeed } from "./types";

function sanitizeUrl(url: string): string {
	return sanitizeHrefUrl(url) ?? "";
}

// The names that occur in our feeds. Any other name stays as written.
const NAMED_ENTITIES = new Map([
	["amp", "&"],
	["lt", "<"],
	["gt", ">"],
	["quot", '"'],
	["apos", "'"],
	["nbsp", "\u00a0"],
	["lsquo", "\u2018"],
	["rsquo", "\u2019"],
	["ldquo", "\u201c"],
	["rdquo", "\u201d"],
	["hellip", "\u2026"],
]);

function isCharacter(codePoint: number): boolean {
	const isSurrogate = codePoint >= 0xd800 && codePoint <= 0xdfff;
	return codePoint > 0 && codePoint <= 0x10ffff && !isSurrogate;
}

/** One pass, so nothing is decoded twice. The result is for text nodes, never `{@html}`. */
export function decodeHtmlEntities(text: string): string {
	return text.replace(
		/&(?:#(\d+)|#x([\da-f]+)|([a-z]+));/gi,
		(written, decimal?: string, hex?: string, name?: string) => {
			if (name) return NAMED_ENTITIES.get(name) ?? written;
			const codePoint = decimal
				? Number.parseInt(decimal, 10)
				: Number.parseInt(hex ?? "", 16);
			return isCharacter(codePoint) ? String.fromCodePoint(codePoint) : written;
		},
	);
}

// A search excerpt is cut by words, so it can start or end inside a tag.
const TAG_CUT_AT_START = /^(\s*\u2026?)(?:\/?[a-z][\w-]*|[^<>]*["'/])>/i;
const TAG_CUT_AT_END =
	/<(?:\/?[a-z][\w-]*(?:\s(?:[^<>=]*=[^<>\u2026]*|[\w-]*))?|\/)?(\u2026?)$/i;

/**
 * Reduce a feed's HTML blob to the text a reader can actually read.
 *
 * Tags are stripped BEFORE entities are decoded, never after: decoding first
 * would turn an escaped `&lt;script&gt;` into real markup that the strip pass
 * has already gone by. No length cap here — callers that need one apply it
 * themselves, so a surface with its own "read more" cut is not silently
 * shortened twice.
 */
export function stripHtmlToText(content: string | null | undefined): string {
	if (!content) return "";
	const textOnly = content
		.replace(TAG_CUT_AT_START, "$1 ")
		.replace(/<[^>]*>/g, " ")
		.replace(/\s+/g, " ")
		.trim()
		.replace(TAG_CUT_AT_END, "$1")
		.trim();
	return decodeHtmlEntities(textOnly);
}

/** List RPCs send text, so a `<T>` is a word; search hits are HTML and need `stripHtmlToText`. */
export function sanitizeFeed(
	rawFeed: BackendFeedItem,
	descriptionToText: (description: string) => string = decodeHtmlEntities,
): SanitizedFeed {
	const author = rawFeed.author?.name || rawFeed.authors?.[0]?.name || "";
	const sanitized = {
		title: decodeHtmlEntities(rawFeed.title || "").slice(0, 200),
		description: descriptionToText(rawFeed.description || "").slice(0, 500),
		author: decodeHtmlEntities(author).slice(0, 100),
		link: sanitizeUrl(rawFeed.link || ""),
	};

	return {
		// Keying identity only. The link is the last-resort fallback because a
		// keyed `{#each}` cannot hold two siblings under one key, so "" would
		// crash the list — but it means `id` is sometimes a URL, and a URL sent
		// to ResolveOgImages is a `$1::uuid[]` cast error rather than a miss.
		// That is why `feedId` below exists and why the cards read that instead.
		id: rawFeed.article_id || rawFeed.link || "",
		title: sanitized.title,
		description: sanitized.description,
		link: sanitized.link,
		published: rawFeed.published || "",
		created_at: rawFeed.created_at,
		author: sanitized.author || undefined,
		articleId: rawFeed.article_id || undefined,
		feedId: rawFeed.feed_id || undefined,
	};
}

export function toRenderFeed(feed: SanitizedFeed, tags?: string[]): RenderFeed {
	return {
		...feed,
		mergedTagsLabel: mergeTagsLabel(tags),
		normalizedUrl: normalizeUrl(feed.link),
		excerpt: generateExcerptFromDescription(feed.description),
	};
}
