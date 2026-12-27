<script lang="ts">
import { untrack } from "svelte";
import AugurChat from "#lib/components/desktop/augur/AugurChat.svelte";
import {
	type AugurStoredConversation,
	createClientTransport,
	getAugurConversation,
} from "#lib/connect/index.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import {
	formatAugurConversationLabel,
	resolveAugurEntry,
	resolveAugurThemeLink,
} from "#lib/utils/augur-entry.js";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const augurEntry = $derived(
	resolveAugurEntry({
		q: page.url.searchParams.get("q"),
		context: page.url.searchParams.get("context"),
		articleId: page.url.searchParams.get("articleId"),
	}),
);

const themeLink = $derived(
	resolveAugurThemeLink({
		themeId: page.url.searchParams.get("themeId"),
		themeTitle: page.url.searchParams.get("themeTitle"),
	}),
);

const conversationId = $derived(page.params.conversationId ?? "");
let conversation = $state<AugurStoredConversation | null>(null);
let isReady = $state(untrack(() => conversationId === ""));
let errorMessage = $state("");
let chatNumber = $state(0);
// The conversation on screen, "" for one the server has not named yet. Plain,
// because the effect below also writes it.
let shownId = "";

// The stored title is the first user turn verbatim, marker and all.
const conversationLabel = $derived(
	formatAugurConversationLabel(conversation?.title ?? ""),
);

function toMessages(conv: AugurStoredConversation) {
	const toCitation = (
		c: AugurStoredConversation["messages"][number]["citations"][number],
	) => ({
		URL: c.url,
		Title: c.title,
		PublishedAt: c.publishedAt,
		Kind: c.kind,
		RefID: c.refId,
	});
	return conv.messages.map((m, index) => ({
		id: `${m.role}-${conv.id}-${index}`,
		message: m.content,
		role: m.role,
		timestamp: m.createdAt ? m.createdAt.toLocaleTimeString() : "",
		citations: m.citations.map(toCitation),
		relatedCitations: m.relatedCitations.map(toCitation),
	}));
}

async function load(id: string) {
	isReady = false;
	errorMessage = "";
	try {
		const loaded = await getAugurConversation(createClientTransport(), id);
		if (shownId !== id) return;
		conversation = loaded;
		isReady = true;
	} catch (err) {
		if (shownId !== id) return;
		errorMessage = err instanceof Error ? err.message : "Failed to load";
	}
}

$effect(() => {
	const id = conversationId;
	if (id === shownId) return;
	shownId = id;
	conversation = null;
	if (id) {
		void load(id);
		return;
	}
	errorMessage = "";
	isReady = true;
	untrack(() => chatNumber++);
});

function showInUrl(id: string) {
	shownId = id;
	const params = new URLSearchParams();
	if (themeLink.themeId) {
		params.set("themeId", themeLink.themeId);
		if (themeLink.themeTitle) {
			params.set("themeTitle", themeLink.themeTitle);
		}
	}
	const qs = params.toString();
	// Not shallow: the history entry would still open `/augur?q=…`, and coming
	// back to it would ask the question again.
	void goto(qs ? `/augur/${id}?${qs}` : `/augur/${id}`, {
		replace: true,
		reset: false,
	});
}

// `augur-page` pins `overflow: hidden` on <html> so the phone shell — which is
// `position: fixed` — does not scroll the document behind itself. That is a
// property of the viewport, not of the mount, so it has to follow the viewport:
// `onMount` added it once and only dropped it on unmount, which left the class
// stuck on after a rotation into landscape (a desktop layout that could not
// scroll) and never applied it when a desktop session was rotated onto a phone.
$effect(() => {
	if (isDesktop()) return;

	document.documentElement.classList.add("augur-page");

	return () => {
		document.documentElement.classList.remove("augur-page");
	};
});
</script>

<svelte:head>
	<title>
		{conversationLabel ? `Augur · ${conversationLabel}` : "Ask Augur - Alt"}
	</title>
</svelte:head>

<!--
	One chat, mounted once. It used to be `{#if isDesktop()}` over two separately
	written chats, so every rotation destroyed the thread and re-asked the
	question still sitting in `?q=`. The phone's full-bleed shell is a width, so
	it is a media query here rather than a second component. New and stored
	conversations share this route for the same reason: moving to the URL of the
	conversation just started leaves the streaming chat alone.
-->
{#if errorMessage}
	<div class="status">
		<p class="status-error" role="alert">{errorMessage}</p>
		<button type="button" class="retry" onclick={() => load(conversationId)}>
			Retry
		</button>
	</div>
{:else if !isReady}
	<p class="status">Loading conversation…</p>
{:else}
	<div class="augur-frame">
		{#key chatNumber}
			<AugurChat
				initialContext={augurEntry.initialDraft}
				initialQuestion={augurEntry.initialMessage}
				initialMessages={conversation ? toMessages(conversation) : []}
				initialConversationId={conversation?.id ?? ""}
				themeId={themeLink.themeId}
				themeTitle={themeLink.themeTitle}
				onConversationIdChange={showInUrl}
			/>
		{/key}
	</div>
{/if}

<style>
	/* Prevent body overflow on iOS — no position:fixed, just overflow control */
	:global(html.augur-page),
	:global(html.augur-page body) {
		overflow: hidden !important;
	}

	.status {
		font-family: var(--font-mono);
		font-size: 0.75rem;
		letter-spacing: 0.18em;
		text-transform: uppercase;
		color: var(--text-muted);
		text-align: center;
		padding: 3rem 1rem;
	}

	.status-error {
		color: #b91c1c;
	}

	.retry {
		min-height: 44px;
		margin-top: 1rem;
		padding: 0.5rem 1.25rem;
		border: 1px solid currentColor;
		text-transform: inherit;
		letter-spacing: inherit;
	}

	.augur-frame {
		position: fixed;
		top: 0;
		left: 0;
		right: 0;
		bottom: calc(2.75rem + env(safe-area-inset-bottom, 0px));
		overflow: hidden;
	}

	/* The same 48rem the `md:` utilities and `isDesktop()` use. */
	@media (min-width: 48rem) {
		.augur-frame {
			position: static;
			overflow: visible;
		}
	}
</style>
