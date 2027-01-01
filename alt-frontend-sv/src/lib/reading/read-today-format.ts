export function sourceLabelOf(
	sourceName: string | null | undefined,
	url: string | null | undefined,
): string {
	const trimmed = sourceName?.trim();
	if (trimmed) return trimmed;
	if (!url) return "";
	try {
		return new URL(url).host;
	} catch {
		return "";
	}
}
