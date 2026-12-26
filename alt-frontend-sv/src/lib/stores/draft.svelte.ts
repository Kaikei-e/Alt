import { page } from "$app/state";

const storageKey = (name: string) =>
	`alt:draft:${page.data.user?.id ?? ""}:${name}`;

/** A browser that blocks its storage, or has no room left, costs the reader the saved copy and nothing else. */
function inStorage<T>(use: (storage: Storage) => T): T | null {
	try {
		return use(sessionStorage);
	} catch {
		return null;
	}
}

/** Forgets a text that was sent or given up while its field is no longer on the screen. */
export function dropDraft(name: string): void {
	inStorage((storage) => storage.removeItem(storageKey(name)));
}

/** Keeps unsent text in this tab until it is sent or emptied. Under a new name the field starts with the text of that name, or empty. Call it after any effect that resets the field. */
export function keepDraft(
	name: () => string | null,
	get: () => string,
	set: (text: string) => void,
): void {
	const key = $derived.by(() => {
		const current = name();
		return current && storageKey(current);
	});
	let previous: string | null = null;
	$effect(() => {
		const saved = key && inStorage((storage) => storage.getItem(key));
		if (saved || previous) set(saved || "");
		previous = key;
	});
	$effect(() => {
		if (!key) return;
		const text = get();
		inStorage((storage) =>
			text ? storage.setItem(key, text) : storage.removeItem(key),
		);
	});
}
