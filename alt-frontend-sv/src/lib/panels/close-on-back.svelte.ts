import { tick, untrack } from "svelte";
import { uuidv7 } from "#lib/utils/uuidv7.js";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const openPanels = new Set<string>();
let entering: Promise<void> | undefined;
let leaving: App.PageState | undefined;

/** Leaves the current history entry once the panel it was added for has closed. */
async function leaveIfClosed() {
	// Another panel may be taking its place, as when the phone is turned.
	await tick();
	await entering;
	const id = page.state.panels?.at(-1);
	if (!id || openPanels.has(id) || leaving === page.state) return;
	leaving = page.state;
	history.back();
}

/**
 * Gives an open panel a history entry of its own, so that the phone's back
 * closes the panel and not the screen under it.
 */
export function closeOnBack(isOpen: () => boolean, close: () => void) {
	const isPanelOpen = $derived(isOpen());

	$effect(() => {
		if (!isPanelOpen) return;
		const id = uuidv7();
		openPanels.add(id);
		untrack(() => {
			const panels = [...(page.state.panels ?? []), id];
			entering = goto("", {
				shallow: true,
				state: { ...page.state, panels },
				persistState: true,
			});
		});

		let entered = false;
		$effect(() => {
			if (page.state.panels?.includes(id)) entered = true;
			// An article opened over the panel has an entry of its own.
			else if (entered && !page.state.reader) untrack(close);
		});

		return () => {
			openPanels.delete(id);
			void leaveIfClosed();
		};
	});

	$effect(() => {
		if (page.state.panels) void leaveIfClosed();
	});
}
