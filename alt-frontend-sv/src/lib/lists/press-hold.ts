const HOLD_MS = 500;

/** A moment after the layout moved, when a press may land on something other than what the finger aimed at. */
export function createPressHold() {
	let heldUntil = 0;
	const held = () => performance.now() < heldUntil;
	return {
		/** Call it when something on screen moves. */
		start() {
			heldUntil = performance.now() + HOLD_MS;
		},
		/** For a handler that guards only itself. */
		held,
		/** For `onclickcapture` on whatever encloses everything that can slide. */
		drop(event: MouseEvent) {
			if (!held()) return;
			event.preventDefault();
			event.stopPropagation();
		},
	};
}
