let pending = false;

/** Read next replaces the button it was pressed on, so the next title takes the focus. */
export function requestHeadingFocus(): void {
	pending = true;
}

export function takeHeadingFocus(): boolean {
	const wanted = pending;
	pending = false;
	return wanted;
}
