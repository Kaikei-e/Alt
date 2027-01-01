import type { RecapReference } from "#lib/connect/recap.js";
import type { EvidenceLink, RecapGenre } from "#lib/schema/recap.js";
import { formatDate } from "#lib/ui/format.js";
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
	return {
		sources: [
			...cited.map((ref, i) => toSource(links[i], ref.url, ref.domain)),
			...evidenceLinks
				.filter((link) => !links.includes(link))
				.map((link) => toSource(link, link.sourceUrl)),
		],
		numberOf: new Map(cited.map((ref, i) => [ref.id, i + 1])),
	};
}
