/** Whether this key belongs to an open conversion, as when Enter confirms Japanese text. Safari closes the composition before that key and leaves only the legacy code 229. */
export function isImeKey(event: KeyboardEvent): boolean {
	return event.isComposing || event.keyCode === 229;
}
