// The list is projected a few seconds behind, so a screen opened again at once still gets the row.
const REMEMBER_MS = 15_000;

const removed = new Map<string, number>();

export function rememberRemoval(curationId: string): void {
	removed.set(curationId, Date.now() + REMEMBER_MS);
}

export function forgetRemoval(curationId: string): void {
	removed.delete(curationId);
}

export function wasRemoved(curationId: string): boolean {
	return (removed.get(curationId) ?? 0) > Date.now();
}

export function forgetRemovals(): void {
	removed.clear();
}
