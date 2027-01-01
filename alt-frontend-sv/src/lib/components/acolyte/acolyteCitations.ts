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

export function citationArticleHref(cite: AcolyteCitation): string | undefined {
	return cite.source_type === "article" && isUuid(cite.source_id)
		? `/articles/${cite.source_id}`
		: undefined;
}
