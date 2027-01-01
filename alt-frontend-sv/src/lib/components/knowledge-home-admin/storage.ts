const TONE: Record<string, "ok" | "bad"> = {
	valid: "ok",
	exported: "ok",
	success: "ok",
	completed: "ok",
	failed: "bad",
};

/** The server's status word as a label, with a mark only where it means something. */
export function runStatus(status: string) {
	const word = status.replaceAll("_", " ");
	return {
		tone: TONE[status] ?? (status === "invalidated" ? "warn" : "none"),
		label: word.charAt(0).toUpperCase() + word.slice(1),
	} as const;
}

export function formatBytes(bytes: number): string {
	if (bytes >= 1_073_741_824) return `${(bytes / 1_073_741_824).toFixed(1)} GB`;
	if (bytes >= 1_048_576) return `${(bytes / 1_048_576).toFixed(1)} MB`;
	if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`;
	return `${bytes} B`;
}
