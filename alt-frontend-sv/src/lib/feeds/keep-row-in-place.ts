import { tick } from "svelte";

/** How long after a change of width the browser may still move the page on its own. */
const SETTLE_MS = 500;
const READER_MOVES = [
	"wheel",
	"touchstart",
	"touchmove",
	"pointerdown",
	"keydown",
];

/** Keeps the first row or tile in view through a change of width, where scroll anchoring gives up. */
export function keepRowInPlace(rows: () => HTMLElement[]) {
	const root = document.documentElement;
	let width = window.innerWidth;
	let held: { row: HTMLElement; top: number; height: number } | undefined;
	/** Where the last correction left the page, whose own scroll event says nothing new. */
	let put: number | undefined;
	let settling: ReturnType<typeof setTimeout> | undefined;

	function note() {
		// Scrolling that a change of width causes is not the reader's.
		if (window.innerWidth !== width) return;
		if (settling) {
			correct();
			return;
		}
		if (put !== undefined && Math.abs(window.scrollY - put) < 1) return;
		put = undefined;
		const row =
			window.scrollY > 0
				? rows().find((r) => r.getBoundingClientRect().bottom > 1)
				: undefined;
		const box = row?.getBoundingClientRect();
		held = row && box && { row, top: box.top, height: box.height };
	}

	function correct() {
		if (!held?.row.isConnected) return;
		const box = held.row.getBoundingClientRect();
		// A row cut by the top edge stays cut by the same share, or a shorter one would leave the view.
		const top = held.top < 0 ? (held.top / held.height) * box.height : held.top;
		const off = box.top - top;
		// Less than a pixel cannot be scrolled, and chasing it would walk the page.
		if (Math.abs(off) >= 1) window.scrollBy(0, off);
		put = window.scrollY;
	}

	function release() {
		clearTimeout(settling);
		settling = undefined;
		root.style.overflowAnchor = "";
	}

	async function restore() {
		if (window.innerWidth === width) return;
		// Taken now: the window may turn back before the next frame.
		width = window.innerWidth;
		// The browser's own anchoring would move the page again after the correction.
		root.style.overflowAnchor = "none";
		clearTimeout(settling);
		settling = setTimeout(release, SETTLE_MS);
		// By the next frame the media queries have answered and the rows are redrawn.
		await new Promise(requestAnimationFrame);
		await tick();
		correct();
	}

	// A row can leave without the page scrolling, and another takes its place.
	const rowsChanged = new MutationObserver(() => {
		if (!held || held.row.isConnected) return;
		put = undefined;
		note();
	});
	rowsChanged.observe(document.body, { childList: true, subtree: true });

	window.addEventListener("scroll", note, { passive: true });
	window.addEventListener("resize", restore);
	for (const type of READER_MOVES) {
		window.addEventListener(type, release, { passive: true });
	}
	return () => {
		release();
		rowsChanged.disconnect();
		window.removeEventListener("scroll", note);
		window.removeEventListener("resize", restore);
		for (const type of READER_MOVES) {
			window.removeEventListener(type, release);
		}
	};
}
