<script lang="ts">
import { on } from "svelte/events";
import { langOf } from "#lib/ui/format.js";
import { EMPTY_CONTENT_ERROR } from "#lib/utils/articleContentState.js";
import { articleContentErrorMessage } from "#lib/utils/errorClassification.js";
import { sanitizeHtml } from "#lib/utils/sanitizeHtml.js";

interface Props {
	/** The article body as the source sent it. */
	content: string;
	/** The article's own URL, which its relative links are written against. */
	articleUrl?: string | null;
}

const { content, articleUrl = null }: Props = $props();

const safeContent = $derived(content ? sanitizeHtml(content, articleUrl) : "");

/** Follows a footnote without the history entry a browser would add, which would put the reader's Close one step off. */
function followInPageLinks(body: HTMLElement) {
	return on(body, "click", (event) => {
		const link = (event.target as Element).closest<HTMLAnchorElement>(
			'a[href^="#"]:not([target])',
		);
		if (!link) return;
		event.preventDefault();
		const id = decodeURIComponent(link.hash.slice(1));
		const target = body.querySelector<HTMLElement>(`#${CSS.escape(id)}`);
		if (!target) return;
		target.scrollIntoView({ block: "center" });
		target.tabIndex = -1;
		target.focus({ preventScroll: true });
	});
}
</script>

{#if content}
	<div class="article-content" lang={langOf(content)} {@attach followInPageLinks}>
		{@html safeContent}
	</div>
{:else}
	<p class="t-body slate">{articleContentErrorMessage(EMPTY_CONTENT_ERROR)}</p>
{/if}

<style>
	:global(.article-content) {
		max-width: var(--measure);
		font-family: var(--font-body);
		font-size: var(--text-reading);
		line-height: var(--text-reading--line-height);
		color: var(--alt-charcoal);
		word-break: break-word;
		overflow-wrap: anywhere;
	}

	:global(.article-content p) {
		margin: 0 0 1em;
	}

	/* Lays out a long article as it is scrolled, not all at once. Not in a list, whose marker lines up with the first line of its text. */
	:global(.article-content :is(p, pre, table):not(li *)) {
		content-visibility: auto;
		contain-intrinsic-size: auto 90px;
		/* Room for the focus ring of a link at the edge of its paragraph. */
		overflow-clip-margin: 6px;
	}

	:global(.article-content :is(h1, h2, h3, h4, h5, h6)) {
		margin: 1.4em 0 0.5em;
		font-family: var(--font-display);
		font-weight: 700;
		font-variant-numeric: lining-nums;
		line-height: var(--text-title--line-height);
		text-wrap: balance;
	}

	:global(.article-content h1) {
		font-size: var(--text-title);
	}

	:global(.article-content h2) {
		font-size: var(--text-screen);
	}

	:global(.article-content h3) {
		font-size: var(--text-row);
	}

	:global(.article-content :is(h4, h5, h6)) {
		font-size: var(--text-reading);
	}

	:global(.article-content :is(ul, ol)) {
		margin: 0 0 1em 1.4em;
		list-style: revert;
	}

	:global(.article-content li) {
		margin-bottom: 0.3em;
	}

	:global(.article-content a) {
		color: var(--alt-primary);
		text-decoration: underline;
		text-underline-offset: 4px;
	}

	:global(.article-content :is(a:hover, a:focus-visible)) {
		color: var(--alt-primary-strong);
	}

	:global(.article-content blockquote) {
		margin: 1em 0;
		padding-left: var(--space-4);
		border-left: var(--rule-row) solid var(--alt-charcoal);
		font-family: var(--font-display);
	}

	:global(.article-content figcaption) {
		font-size: var(--text-meta);
		line-height: var(--text-meta--line-height);
		color: var(--alt-slate);
	}

	:global(.article-content pre) {
		margin: 1em 0;
		padding: var(--space-3) var(--space-4);
		overflow-x: auto;
		background: var(--surface-2);
		font-family: var(--font-mono);
		font-size: var(--text-code);
		line-height: var(--text-code--line-height);
	}

	:global(.article-content code) {
		padding: 0.15em 0.35em;
		background: var(--surface-2);
		font-family: var(--font-mono);
		font-size: var(--text-ui);
	}

	:global(.article-content pre code) {
		padding: 0;
		background: transparent;
		font-size: inherit;
	}

	:global(.article-content hr) {
		margin: var(--space-7) 0;
		border: 0;
		border-top: var(--rule-row) solid var(--surface-border);
	}

	:global(.article-content sup) {
		font-size: var(--text-meta);
		line-height: 0;
	}

	:global(.article-content .footnotes) {
		margin-top: var(--space-7);
		padding-top: var(--space-3);
		border-top: var(--rule-head) solid var(--alt-charcoal);
		font-size: var(--text-ui);
		line-height: var(--text-body--line-height);
	}

	/* A block box, so a wide table scrolls inside itself. */
	:global(.article-content table) {
		display: block;
		width: max-content;
		max-width: 100%;
		margin: 1em 0;
		overflow-x: auto;
		border-collapse: collapse;
		font-size: var(--text-ui);
		line-height: var(--text-ui--line-height);
	}

	:global(.article-content :is(th, td)) {
		min-width: 7em;
		max-width: 20em;
		padding: var(--space-2) var(--space-3) var(--space-2) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		text-align: left;
		vertical-align: top;
		word-break: normal;
		overflow-wrap: break-word;
	}

	:global(.article-content th) {
		border-bottom: var(--rule-head) solid var(--alt-charcoal);
		font-weight: 600;
	}
</style>
