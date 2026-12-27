import DOMPurify from "dompurify";
import { purify } from "./purify";

const LINK_PROTOCOLS = new Set(["http:", "https:", "mailto:"]);

function resolveLink(href: string, base: string): string | null {
	try {
		const url = new URL(href, base);
		return LINK_PROTOCOLS.has(url.protocol) ? url.href : null;
	} catch {
		return null;
	}
}

// DOMPurify hooks are global and synchronous, so the hook below reads the
// current call's base from here.
let linkBase: string | undefined;

// Add hook to force target="_blank", rel="noopener noreferrer nofollow ugc",
// and external-link class on external links for security against injection / phishing
if (DOMPurify.isSupported) {
	DOMPurify.addHook("afterSanitizeAttributes", (node) => {
		if (node.tagName === "A") {
			node.setAttribute("target", "_blank");
			node.setAttribute("rel", "noopener noreferrer nofollow ugc");
			let href = node.getAttribute("href");
			if (href !== null && linkBase) {
				href = resolveLink(href, linkBase);
				if (href === null) node.removeAttribute("href");
				else node.setAttribute("href", href);
			}
			if (/^https?:\/\//i.test(href ?? "") && node.textContent?.trim()) {
				node.classList.add("external-link");
			}
		}
	});
}

/**
 * Sanitizes HTML content using DOMPurify to prevent XSS attacks.
 * Preserves structural elements like headers, lists, code blocks, images, and links
 * while removing potentially dangerous content like scripts and event handlers.
 *
 * All links (<a> tags) are automatically modified to open in new tabs with
 * target="_blank" and rel="noopener noreferrer" for security.
 *
 * @param html - Raw HTML string to sanitize
 * @param baseUrl - Where the HTML came from. Relative links resolve against it;
 *   without it they are left as they are.
 * @returns Sanitized HTML string safe for rendering with {@html}
 */
export function sanitizeHtml(html: string, baseUrl?: string | null): string {
	if (!html) return "";

	linkBase = baseUrl || undefined;
	try {
		return purifyArticle(html);
	} finally {
		linkBase = undefined;
	}
}

function purifyArticle(html: string): string {
	return purify(html, {
		// Allowed tags - preserve rich content structure
		// NOTE: img tags are intentionally excluded as Alt doesn't fetch images
		// and img tags are a common XSS vector (onerror, onload events)
		ALLOWED_TAGS: [
			// Structural elements
			"p",
			"br",
			"div",
			"span",
			"article",
			"section",
			// Headers
			"h1",
			"h2",
			"h3",
			"h4",
			"h5",
			"h6",
			// Lists
			"ul",
			"ol",
			"li",
			// Quotes and code
			"blockquote",
			"pre",
			"code",
			// Text formatting
			"strong",
			"em",
			"b",
			"i",
			"u",
			"s",
			"del",
			"ins",
			"mark",
			"sub",
			"sup",
			// Links (no images - security risk and not fetched anyway)
			"a",
			// Tables
			"table",
			"thead",
			"tbody",
			"tfoot",
			"tr",
			"th",
			"td",
			"caption",
			// Other
			"hr",
			"figure",
			"figcaption",
			"dl",
			"dt",
			"dd",
		],
		// Allowed attributes - only essential ones (no src/alt since img is removed)
		// target and rel are needed for opening links in new tabs safely
		// start and value carry the numbers an ordered list continues from
		ALLOWED_ATTR: ["href", "title", "class", "target", "rel", "start", "value"],
		// Allow the hook to add target and rel attributes
		ADD_ATTR: ["target", "rel"],
		// Prevent data: URLs which can be used for XSS
		ALLOW_DATA_ATTR: false,
		// Allow only safe URL protocols (http, https, and mailto)
		// Note: hyphen escaped as \- to avoid ambiguous character range (CodeQL js/overly-large-range)
		ALLOWED_URI_REGEXP:
			/^(?:(?:https?|mailto):|[^a-z]|[a-z+.-]+(?:[^a-z+.\-:]|$))/i,
	});
}
