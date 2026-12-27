import type { AcolyteCitation } from "#lib/connect/acolyte.js";
import { isUuid } from "#lib/reading/reading-events.js";

export function parseCitations(citationsJson: string): AcolyteCitation[] {
	try {
		const parsed = JSON.parse(citationsJson || "[]");
		return Array.isArray(parsed) ? parsed : [];
	} catch {
		return [];
	}
}

/** The marker the report body uses for this source, such as `S1`. */
export function citationMarker(cite: AcolyteCitation): string {
	return cite.short_id || cite.claim_id;
}

export function citationArticleHref(cite: AcolyteCitation): string | undefined {
	return cite.source_type === "article" && isUuid(cite.source_id)
		? `/articles/${cite.source_id}`
		: undefined;
}

export function citationDate(cite: AcolyteCitation): string {
	const published = new Date(cite.published_at ?? "");
	return Number.isNaN(published.getTime())
		? ""
		: published.toLocaleDateString("en-US", {
				year: "numeric",
				month: "short",
				day: "numeric",
			});
}
