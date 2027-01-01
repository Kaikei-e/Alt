/** Labels for the WHY reason codes, used by WhySurfacedBadge.svelte. */

export interface WhyReasonDisplay {
	label: string;
}

const WHY_REASON_MAP: Record<string, WhyReasonDisplay> = {
	pulse_need_to_know: { label: "Need to Know" },
	new_unread: { label: "New" },
	summary_completed: { label: "Summarized" },
	in_weekly_recap: { label: "In Recap" },
	tag_hotspot: { label: "Trending" },
	recent_interest_match: { label: "Interest" },
	related_to_recent_search: { label: "Search related" },
};

const FALLBACK: WhyReasonDisplay = { label: "Info" };

/**
 * Resolves a WHY reason code to its display properties.
 * For `tag_hotspot`, appends the tag name to the label.
 */
export function resolveWhyReason(code: string, tag?: string): WhyReasonDisplay {
	const base = WHY_REASON_MAP[code] ?? FALLBACK;
	if (code === "tag_hotspot" && tag) {
		return { ...base, label: `Trending: ${tag}` };
	}
	return base;
}
