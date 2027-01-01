import type {
	AcolyteChangeItem,
	AcolyteCitation,
} from "#lib/connect/acolyte.js";
import { formatDate } from "#lib/ui/format.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import { citationArticleHref, citationMarker } from "./acolyteCitations.js";

/** An internal key such as `executive_summary`, as words. */
export function humanize(key: string): string {
	const words = key.replace(/_/g, " ").trim();
	return words.charAt(0).toUpperCase() + words.slice(1);
}

const FOOTER = "\n\n---\nSources:\n";

/** The pipeline appends its source list to the body; the screen draws its own, so only the publisher is kept. */
export function splitFooter(
	body: string,
	citations: readonly AcolyteCitation[],
): { prose: string; publishers: Map<string, string> } {
	const publishers = new Map<string, string>();
	const at = body.lastIndexOf(FOOTER);
	if (at < 0) return { prose: body, publishers };
	const covered = new Set(citations.map((c) => c.short_id));
	for (const line of body.slice(at + FOOTER.length).split("\n")) {
		const entry = /^- \[(S\d+)\] (.*?)(?: \((https?:.*)\))?$/.exec(line);
		if (!entry?.[1] || !covered.has(entry[1])) {
			return { prose: body, publishers: new Map() };
		}
		const dash = entry[2]?.lastIndexOf(" — ") ?? -1;
		if (dash >= 0) {
			const publisher = entry[2]?.slice(dash + 3).replace(/\\(.)/g, "$1");
			if (publisher) publishers.set(entry[1], publisher);
		}
	}
	return { prose: body.slice(0, at), publishers };
}

export interface ReportSource {
	n: number;
	shortId: string | undefined;
	title: string;
	articleId: string | undefined;
	href: string | undefined;
	original: string | undefined;
	publisher: string;
	date: string;
	quotes: string[];
}

/** One entry for each source, numbered as the text marks it. */
export function reportSources(
	citations: readonly AcolyteCitation[],
	publishers: ReadonlyMap<string, string>,
): ReportSource[] {
	const sources = new Map<string, ReportSource>();
	for (const cite of citations) {
		const key = `${cite.source_type}:${cite.source_id}`;
		let source = sources.get(key);
		if (!source) {
			const marked = /^S(\d+)$/.exec(citationMarker(cite))?.[1];
			const href = citationArticleHref(cite);
			source = {
				n: marked ? Number(marked) : sources.size + 1,
				shortId: cite.short_id,
				title: cite.title || (href ? "Open article" : key),
				articleId: href ? cite.source_id : undefined,
				href,
				original: sanitizeHrefUrl(cite.url) || undefined,
				publisher: publishers.get(cite.short_id ?? "") ?? "",
				date: formatDate(cite.published_at),
				quotes: [],
			};
			sources.set(key, source);
		}
		if (cite.quote) source.quotes.push(cite.quote);
	}
	return [...sources.values()].sort((a, b) => a.n - b.n);
}

/** Runs on sanitized HTML and writes only digits into what it adds. */
export function linkMarkers(
	html: string,
	numbers: ReadonlyMap<string, number>,
): string {
	return html.replace(/\[(S\d+(?:\s*,\s*S\d+)*)\]/g, (marker, list: string) => {
		const found = list.split(",").map((id) => numbers.get(id.trim()));
		if (found.some((n) => n === undefined)) return marker;
		return found
			.map(
				(n) =>
					`<a class="a-cite" href="#source-${n}" aria-label="Source ${n}">${n}</a>`,
			)
			.join("");
	});
}

export function reasonLabel(reason: string): string {
	if (reason.startsWith("Section rerun:")) return "Section rerun";
	if (!reason.startsWith("LangGraph pipeline generation")) return reason;
	const revisions = /forced-accept-after-(\d+)-revisions/.exec(reason)?.[1];
	return revisions
		? `Full generation, accepted after ${revisions} revisions`
		: "Full generation";
}

const KINDS: Record<string, string> = {
	added: "Added",
	updated: "Updated",
	removed: "Removed",
	regenerated: "Rewrote",
};

export function changeLines(items: readonly AcolyteChangeItem[]): string[] {
	const byKind = new Map<string, string[]>();
	for (const item of items) {
		const kind = KINDS[item.changeKind] ?? humanize(item.changeKind);
		const name = humanize(item.fieldName.replace(/^section:/, ""));
		byKind.set(kind, [...(byKind.get(kind) ?? []), name]);
	}
	return [...byKind].map(([kind, names]) => `${kind} ${names.join(", ")}`);
}
