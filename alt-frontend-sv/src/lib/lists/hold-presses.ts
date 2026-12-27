const HOLD_MS = 500;

/**
 * Drops presses inside `node` for a moment after a row has left it.
 *
 * The row below slides under the finger, so the second half of a double press
 * would act on an article the reader never chose. `rows` is the number of rows
 * on screen. Put it on whatever encloses everything that can slide.
 */
export function holdPresses(node: HTMLElement, rows: number) {
	let count = rows;
	let heldUntil = 0;

	const drop = (event: MouseEvent) => {
		if (performance.now() >= heldUntil) return;
		event.preventDefault();
		event.stopPropagation();
	};
	node.addEventListener("click", drop, { capture: true });

	return {
		update(next: number) {
			if (next < count) heldUntil = performance.now() + HOLD_MS;
			count = next;
		},
		destroy() {
			node.removeEventListener("click", drop, { capture: true });
		},
	};
}
