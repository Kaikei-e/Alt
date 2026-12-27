import DOMPurify from "dompurify";
import { purifyToFragment } from "./purify";

/** What DOMPurify's SANITIZE_NAMED_PROPS puts before an id that lacks it. */
const ID_PREFIX = "user-content-";

/** The ids the extraction keeps: letters and digits of any language, and a little punctuation. */
const ID_PATTERN = /^[\p{L}\p{N}_:.-]+$/u;

const prefixed = (id: string) =>
	id.startsWith(ID_PREFIX) ? id : `${ID_PREFIX}${id}`;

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
 * Links open in new tabs with target="_blank" and rel="noopener noreferrer" for
 * security, except those to another place in the same text.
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
		const article = purifyArticle(html);
		dropBrokenSpans(article);
		connectInPageLinks(article);
		const holder = document.createElement("div");
		holder.append(article);
		return holder.innerHTML;
	} finally {
		linkBase = undefined;
	}
}

function dropBrokenSpans(article: DocumentFragment) {
	for (const name of ["colspan", "rowspan"]) {
		for (const cell of article.querySelectorAll(`[${name}]`)) {
			if (!/^\d+$/.test(cell.getAttribute(name) ?? "")) {
				cell.removeAttribute(name);
			}
		}
	}
}

/** The id a link points at when it leads to a place on the article's own page. */
function inPageTarget(link: Element): string | null {
	const [address, fragment] = (link.getAttribute("href") ?? "").split("#", 2);
	const isElsewhere =
		address && !(linkBase && address === resolveLink("", linkBase));
	if (!fragment || isElsewhere) return null;
	try {
		return prefixed(decodeURIComponent(fragment));
	} catch {
		return null;
	}
}

/** Keeps the ids that links in the text lead to, and drops the rest. */
function connectInPageLinks(article: DocumentFragment) {
	const targets = new Map<string, Element>();
	for (const element of article.querySelectorAll("[id]")) {
		if (ID_PATTERN.test(element.id) && !targets.has(element.id)) {
			targets.set(element.id, element);
		} else {
			element.removeAttribute("id");
		}
	}
	const wanted = new Set<string>();
	for (const link of article.querySelectorAll("a[href]")) {
		const id = inPageTarget(link);
		if (id === null || !targets.has(id)) continue;
		wanted.add(id);
		link.setAttribute("href", `#${encodeURIComponent(id)}`);
		link.removeAttribute("target");
		link.removeAttribute("rel");
		link.classList.remove("external-link");
		if (link.classList.length === 0) link.removeAttribute("class");
	}
	for (const [id, element] of targets) {
		if (!wanted.has(id)) element.removeAttribute("id");
	}
}

function purifyArticle(html: string): DocumentFragment {
	return purifyToFragment(html, {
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
		ALLOWED_ATTR: [
			"href",
			"title",
			"class",
			"target",
			"rel",
			"start",
			"value",
			"colspan",
			"rowspan",
			"id",
		],
		// Puts ID_PREFIX before every id, so that none can be one of the app's own
		SANITIZE_NAMED_PROPS: true,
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
