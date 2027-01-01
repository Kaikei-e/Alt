import type { RecapReference } from "#lib/connect/recap.js";
import { ReadingSurface } from "#lib/gen/alt/reading/v1/reading_pb.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import type { ReaderArticleItem } from "#lib/reader/types.js";
import type { EvidenceLink, RecapGenre } from "#lib/schema/recap.js";
import { formatDate } from "#lib/ui/format.js";
import { safeArticleHref } from "#lib/utils/safeHref.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import { linesOf } from "./recap-summary.js";

export type RecapTopicGenre = RecapGenre & { references?: RecapReference[] };

/** The headline is null when the summary starts straight with its first point. */
export function readRecapTopic({
	summary,
	bullets,
}: Pick<RecapGenre, "summary" | "bullets">) {
	const lines = linesOf(summary);
	const headline =
		(lines.length > 1 || bullets.length > 0) && lines[0] !== bullets[0]?.trim()
			? (lines[0] ?? null)
			: null;
	return {
		headline,
		points: bullets.length ? bullets : headline ? lines.slice(1) : lines,
	};
}

/** Text at the even places, the number of each `[n]` marker at the odd ones. */
export function splitCitations(point: string): (string | number)[] {
	return point
		.split(/\[(\d+)\]/)
		.map((part, i) => (i % 2 ? Number(part) : part));
}

/** Null when the app's reader has neither an id nor a safe address to open. */
function toArticle(
	link: EvidenceLink | undefined,
	url: string,
	articleId = link?.articleId,
	title = link?.title,
): ReaderArticleItem | null {
	const address = safeArticleHref(link?.sourceUrl || url);
	return address || articleId
		? {
				articleId: articleId || null,
				url: address ?? "",
				title: title || null,
				publishedAt: link?.publishedAt || null,
			}
		: null;
}

function toSource(link: EvidenceLink | undefined, url: string, domain = "") {
	const address = link?.sourceUrl || url;
	const host = URL.canParse(address) ? new URL(address).hostname : domain;
	const lang = link?.lang === "unknown" ? "" : link?.lang;
	return {
		title: link?.title || domain || host,
		detail: [host, formatDate(link?.publishedAt), lang]
			.filter(Boolean)
			.join(" · "),
		href: sanitizeHrefUrl(address) ?? undefined,
	};
}

/** Cited articles come first, so that a marker and its place in the list agree. */
export function listRecapSources({
	evidenceLinks,
	references = [],
}: Pick<RecapTopicGenre, "evidenceLinks" | "references">) {
	const cited = [...references].sort((a, b) => a.id - b.id);
	const links = cited.map((ref) =>
		evidenceLinks.find(
			(link) => link.articleId === ref.articleId || link.sourceUrl === ref.url,
		),
	);
	const rest = evidenceLinks.filter((link) => !links.includes(link));
	return {
		articles: [
			...cited.map((ref, i) =>
				toArticle(links[i], ref.url, ref.articleId || links[i]?.articleId),
			),
			...rest.map((link) => toArticle(link, link.sourceUrl)),
		],
		sources: [
			...cited.map((ref, i) => toSource(links[i], ref.url, ref.domain)),
			...rest.map((link) => toSource(link, link.sourceUrl)),
		],
		numberOf: new Map(cited.map((ref, i) => [ref.id, i + 1])),
	};
}

/** Rows the reader can take lose their address; `open` is absent if a row would end up a dead button. */
export function splitByReader(
	sources: ReturnType<typeof toSource>[],
	articles: (ReaderArticleItem | null)[],
) {
	if (articles.some((article, i) => !article && !sources[i]?.href)) {
		return { rows: sources, open: undefined };
	}
	const items = articles.filter((article) => article !== null);
	return {
		rows: sources.map((source, i) =>
			articles[i] ? { ...source, href: undefined } : source,
		),
		open: (index: number) => {
			const article = articles[index];
			if (!article) return;
			openReaderOverlay({
				surface: ReadingSurface.OTHER,
				items,
				currentIndex: items.indexOf(article),
			});
		},
	};
}
