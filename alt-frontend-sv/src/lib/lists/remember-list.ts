import { tick } from "svelte";
import { afterNavigate, snapshot } from "$app/navigation";

/** Feeds are collected hourly, so a list this old has missed one round at most. */
const FRESH_MS = 30 * 60 * 1000;

/**
 * Gives a screen its state back when the reader returns to it from another one
 * with back or forward.
 *
 * SvelteKit also hands a snapshot back when an article opened over the screen
 * is closed, and after a reload. The first would undo what the reader did in
 * the article, and the second is a request for something new.
 */
export function rememberOnBack<T>(
	id: string,
	capture: () => T,
	restore: (saved: T) => void,
) {
	let cameBack = false;
	afterNavigate(({ type, shallow }) => {
		cameBack = type === "popstate" && !shallow;
	});
	snapshot<T>({
		id,
		capture() {
			cameBack = false;
			return capture();
		},
		restore(saved) {
			if (!cameBack) return;
			cameBack = false;
			restore(saved);
		},
	});
}

/** `capture` returns null while there is no list worth coming back to. */
export function rememberList<T extends object>(
	id: string,
	capture: () => T | null,
	restore: (list: T) => void,
) {
	rememberOnBack(
		id,
		() => {
			const list = capture();
			return list && { list, scrollY: window.scrollY, savedAt: Date.now() };
		},
		(saved) => {
			if (!saved || Date.now() - saved.savedAt > FRESH_MS) return;
			restore(saved.list);
			// SvelteKit scrolled before the list was here to scroll through.
			void tick().then(() => window.scrollTo(0, saved.scrollY));
		},
	);
}
