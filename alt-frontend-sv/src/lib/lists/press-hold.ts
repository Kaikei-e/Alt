const HOLD_MS = 500;

/**
 * Drops presses for a moment after a row has left the list.
 *
 * The row below slides under the finger, so the second half of a double press
 * would act on an article the reader never chose.
 */
export function createPressHold() {
	let heldUntil = 0;
	return {
		/** Call it when the row leaves the screen. */
		start() {
			heldUntil = performance.now() + HOLD_MS;
		},
		/** For `onclickcapture` on whatever encloses everything that can slide. */
		drop(event: MouseEvent) {
			if (performance.now() >= heldUntil) return;
			event.preventDefault();
			event.stopPropagation();
		},
	};
}
