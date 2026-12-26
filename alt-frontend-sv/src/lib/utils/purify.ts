import DOMPurify, { type Config } from "dompurify";

/** DOMPurify returns its input unchanged when the DOM is not usable, so that case has to throw here. */
export function purify(html: string, config: Config): string {
	if (!DOMPurify.isSupported) {
		throw new Error("HTML can only be sanitized in a browser");
	}
	return DOMPurify.sanitize(html, config);
}
