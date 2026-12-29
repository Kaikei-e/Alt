import DOMPurify, { type Config } from "dompurify";

/** DOMPurify returns its input unchanged when the DOM is not usable, so that case has to throw here. */
function requireDom() {
	if (!DOMPurify.isSupported) {
		throw new Error("HTML can only be sanitized in a browser");
	}
}

export function purify(html: string, config: Config): string {
	requireDom();
	return DOMPurify.sanitize(html, config);
}

export function purifyToFragment(
	html: string,
	config: Config,
): DocumentFragment {
	requireDom();
	const fragment = DOMPurify.sanitize(html, {
		...config,
		RETURN_DOM_FRAGMENT: true,
	});
	if (!fragment) throw new Error("HTML could not be parsed");
	return fragment;
}
