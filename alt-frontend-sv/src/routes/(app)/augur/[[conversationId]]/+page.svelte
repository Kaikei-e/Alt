<script lang="ts">
import { untrack } from "svelte";
import AugurChat from "#lib/components/desktop/augur/AugurChat.svelte";
import {
	type AugurStoredConversation,
	createClientTransport,
	getAugurConversation,
} from "#lib/connect/index.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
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

const takeawayId = $derived(page.url.searchParams.get("takeaway"));
const conversationId = $derived(page.params.conversationId ?? "");
let conversation = $state<AugurStoredConversation | null>(null);
let isReady = $state(untrack(() => conversationId === ""));
let loadFailed = $state(false);
let chatNumber = $state(0);
// The conversation on screen, "" for one the server has not named yet. Plain, because the effect below also writes it.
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
		createdAt: m.createdAt,
		citations: m.citations.map(toCitation),
		relatedCitations: m.relatedCitations.map(toCitation),
	}));
}

async function load(id: string) {
	isReady = false;
	loadFailed = false;
	try {
		const loaded = await getAugurConversation(createClientTransport(), id);
		if (shownId !== id) return;
		conversation = loaded;
		isReady = true;
	} catch {
		if (shownId !== id) return;
		loadFailed = true;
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
	loadFailed = false;
	isReady = true;
	untrack(() => chatNumber++);
});

async function startNew() {
	await goto("/augur");
	chatNumber++;
}

function dropQuestion() {
	// An address that names a conversation holds no question to ask again.
	if (conversationId) return;
	const params = new URLSearchParams(page.url.search);
	for (const key of ["q", "context", "articleId"]) params.delete(key);
	const qs = params.toString();
	void goto(qs ? `/augur?${qs}` : "/augur", { replace: true, reset: false });
}

function showInUrl(id: string, afresh = false) {
	shownId = id;
	// The title was that of the conversation left behind.
	if (conversation?.id !== id) conversation = null;
	const params = new URLSearchParams();
	if (takeawayId && !afresh) params.set("takeaway", takeawayId);
	if (themeLink.themeId) {
		params.set("themeId", themeLink.themeId);
		if (themeLink.themeTitle) {
			params.set("themeTitle", themeLink.themeTitle);
		}
	}
	const qs = params.toString();
	// Not shallow: the history entry would still open `/augur?q=…`, and coming back to it would ask the question again.
	void goto(qs ? `/augur/${id}?${qs}` : `/augur/${id}`, {
		replace: true,
		reset: false,
	});
}

// `augur-page` keeps the document from scrolling behind the fixed phone shell. It follows the viewport, or it would stay on after a rotation.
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
		{conversationLabel
			? `${conversationLabel} · Ask Augur - Alt`
			: "Ask Augur - Alt"}
	</title>
</svelte:head>

<!-- One chat, mounted once: a rotation or the URL of the conversation just started must not destroy the thread and ask `?q=` again. -->
{#if loadFailed}
	<div class="a-page">
		<ScreenHeader title="Ask Augur" />
		<StateBlock
			state="error"
			title="Could not load this conversation."
			onretry={() => load(conversationId)}
		/>
	</div>
{:else if !isReady}
	<div class="a-page">
		<ScreenHeader title="Ask Augur" />
		<StateBlock state="loading" label="Loading conversation" />
	</div>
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
				resolvesId={takeawayId}
				onConversationIdChange={showInUrl}
				onNew={() => void startNew()}
				onStopUnnamed={dropQuestion}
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

	.augur-frame {
		position: fixed;
		top: 0;
		left: 0;
		right: 0;
		bottom: var(--bottom-nav);
		overflow: hidden;
	}

	@media (width >= 64rem) {
		.augur-frame {
			position: static;
			overflow: visible;
		}
	}
</style>
