import { page } from "$app/state";

const storageKey = (name: string) =>
	`alt:draft:${page.data.user?.id ?? ""}:${name}`;

/** Forgets a text that was sent or given up while its field is no longer on the screen. */
export function dropDraft(name: string): void {
	sessionStorage.removeItem(storageKey(name));
}

/** Keeps unsent text in this tab until it is sent or emptied. Call it after any effect that resets the field. */
export function keepDraft(
	name: () => string | null,
	get: () => string,
	set: (text: string) => void,
): void {
	$effect(() => {
		const current = name();
		const saved = current && sessionStorage.getItem(storageKey(current));
		if (saved) set(saved);
	});
	$effect(() => {
		const current = name();
		if (!current) return;
		const text = get();
		if (text) sessionStorage.setItem(storageKey(current), text);
		else dropDraft(current);
	});
}
