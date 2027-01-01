import { CITE_GAP, formatDate } from "#lib/ui/format.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import { type CitationKindName, citationHref } from "./citation-href";

export type Citation = {
	URL: string;
	Title: string;
	PublishedAt?: string;
	Score?: number;
	Kind?: CitationKindName;
	RefID?: string;
};

export type Source = { title: string; href?: string; detail?: string };

function siteOf(url: string | undefined): string {
	const safe = sanitizeHrefUrl(url);
	if (!safe || !URL.canParse(safe)) return "";
	return new URL(safe).hostname.replace(/^www\./, "");
}

// Retrieval cites chunks, so one article arrives several times; `numberOf[i]` is the source of the i-th citation.
export function groupSources(citations: readonly Citation[]): {
	sources: Source[];
	numberOf: number[];
} {
	const groups: Citation[] = [];
	const places = new Map<string, number>();
	const numberOf = citations.map((cite, index) => {
		const key = cite.RefID?.trim() || cite.URL?.trim() || `#${index}`;
		const place = places.get(key);
		if (place === undefined) {
			places.set(key, groups.length);
			groups.push({ ...cite });
			return groups.length;
		}
		const group = groups[place] as Citation;
		group.Title ||= cite.Title;
		group.PublishedAt ||= cite.PublishedAt;
		return place + 1;
	});
	const sources = groups.map((cite) => {
		const site = siteOf(cite.URL);
		// Never a bare ref id: the browser would resolve it under /augur/<conversation>.
		const href =
			citationHref({
				kind: cite.Kind ?? "UNSPECIFIED",
				url: cite.URL ?? "",
				refId: cite.RefID ?? "",
			}) ?? sanitizeHrefUrl(cite.URL);
		return {
			title: cite.Title || site || "Untitled source",
			href,
			detail: [
				href?.startsWith("http") ? site : "",
				formatDate(cite.PublishedAt),
			]
				.filter(Boolean)
				.join(" · "),
		};
	});
	return { sources, numberOf };
}

const VERBATIM = /(<pre[\s\S]*?<\/pre>|<code[\s\S]*?<\/code>|<[^>]*>)/;
const MARKER = / *\[(\d+(?:\s*,\s*\d+)*)\]/g;
const REPEATED = /(<a [^>]*data-cite="\d+"[^>]*>\d+<\/a>)(?:[\s\u2060]*\1)+/g;

// Runs on sanitised HTML and adds nothing but numbers and `prefix`, which the caller makes up.
export function linkCitations(
	html: string,
	numberOf: readonly number[],
	prefix: string,
): string {
	const anchor = (n: number) =>
		`${CITE_GAP}<a class="a-cite" href="#${prefix}-${n}" data-cite="${n}" aria-label="Source ${n}">${n}</a>`;
	return html
		.split(VERBATIM)
		.map((part, index) =>
			index % 2
				? part
				: part.replace(MARKER, (marker, list: string) => {
						const found = list
							.split(",")
							.flatMap((n) => numberOf[Number(n) - 1] ?? []);
						return found.length > 0
							? [...new Set(found)].map(anchor).join("")
							: marker;
					}),
		)
		.join("")
		.replace(REPEATED, "$1");
}
