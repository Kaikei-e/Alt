import type {
	AcolyteChangeItem,
	AcolyteCitation,
} from "#lib/connect/acolyte.js";
import { sourceHostOf } from "#lib/reading/themes-format.js";
import { CITE_GAP, formatDate } from "#lib/ui/format.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import { citationArticleHref } from "./acolyteCitations.js";

/** An internal key such as `executive_summary`, as words. */
export function humanize(key: string): string {
	const words = key.replace(/_/g, " ").trim();
	return words.charAt(0).toUpperCase() + words.slice(1);
}

const FOOTER = "\n\n---\nSources:\n";

/** The pipeline appends its source list to the body; the screen draws its own from the citations. */
export function stripFooter(
	body: string,
	citations: readonly AcolyteCitation[],
): string {
	const at = body.lastIndexOf(FOOTER);
	if (at < 0) return body;
	const covered = new Set(citations.map((c) => c.short_id));
	for (const line of body.slice(at + FOOTER.length).split("\n")) {
		const id = /^- \[(S\d+)\] /.exec(line)?.[1];
		if (!id || !covered.has(id)) return body;
	}
	return body.slice(0, at);
}

export interface ReportSource {
	key: string;
	/** Only a source the text marks has one; older reports stored no marker. */
	n: number | undefined;
	shortId: string | undefined;
	title: string;
	/** Whether the title is the article's own rather than the screen's stand-in. */
	named: boolean;
	articleId: string | undefined;
	href: string | undefined;
	original: string | undefined;
	host: string;
	date: string;
	quotes: string[];
}

/** One entry for each source, the marked ones in the order of their numbers. */
export function reportSources(
	citations: readonly AcolyteCitation[],
): ReportSource[] {
	const sources = new Map<string, ReportSource>();
	for (const cite of citations) {
		const key = `${cite.source_type}:${cite.source_id}`;
		let source = sources.get(key);
		if (!source) {
			const marked = /^S(\d+)$/.exec(cite.short_id ?? "")?.[1];
			const href = citationArticleHref(cite);
			const original = sanitizeHrefUrl(cite.url) || undefined;
			source = {
				key,
				n: marked ? Number(marked) : undefined,
				shortId: cite.short_id,
				title: cite.title || (href ? "Open article" : key),
				named: Boolean(cite.title),
				articleId: href ? cite.source_id : undefined,
				href,
				original,
				host: sourceHostOf(original),
				date: formatDate(cite.published_at),
				quotes: [],
			};
			sources.set(key, source);
		}
		if (cite.quote && !source.quotes.includes(cite.quote)) {
			source.quotes.push(cite.quote);
		}
	}
	const last = Number.MAX_SAFE_INTEGER;
	return [...sources.values()].sort((a, b) => (a.n ?? last) - (b.n ?? last));
}

/** Runs on sanitized HTML and writes only digits into what it adds. */
export function linkMarkers(
	html: string,
	numbers: ReadonlyMap<string, number>,
): string {
	return html.replace(
		/ *\[(S\d+(?:\s*,\s*S\d+)*)\]/g,
		(marker, list: string) => {
			const found = list.split(",").map((id) => numbers.get(id.trim()));
			if (found.some((n) => n === undefined)) return marker;
			return found
				.map(
					(n) =>
						`${CITE_GAP}<a class="a-cite" href="#source-${n}" aria-label="Source ${n}">${n}</a>`,
				)
				.join("");
		},
	);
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
