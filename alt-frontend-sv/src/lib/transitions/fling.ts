import { cubicOut } from "svelte/easing";
import { prefersReducedMotion } from "#lib/stores/motion.svelte.js";

const FLIGHT_MS = 200;

/** The inline style of a card that is `x` px off its place. */
export function slidBy(x: number): string {
	const opacity = Math.max(0.4, 1 - Math.abs(x) / 500);
	return `transform: translate3d(${x}px, 0, 0); opacity: ${opacity}`;
}

/** Lets a flicked card fly off after the next one has taken its place, so the reader never waits for the picture to finish. */
export function createFling() {
	let from = 0;
	let to = 0;
	return {
		/** Call it before the card is replaced. A card that was not aimed just goes. */
		aim(start: number, end: number) {
			from = start;
			to = end;
		},
		/** For `out:`. An undo revives the card with these options, so `css` reads the latest aim. */
		leave: (_card: Element) => ({
			duration: to === 0 || prefersReducedMotion() ? 0 : FLIGHT_MS,
			easing: cubicOut,
			css: (t: number) => `${slidBy(to + (from - to) * t)}; z-index: 1`,
		}),
	};
}
