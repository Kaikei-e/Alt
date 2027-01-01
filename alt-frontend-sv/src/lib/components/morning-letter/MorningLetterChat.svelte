<script lang="ts">
import { onDestroy, tick } from "svelte";
import { on } from "svelte/events";
import { linkCitations } from "#lib/components/desktop/augur/sources.js";
import {
	createClientTransport,
	type MorningLetterCitation,
	streamMorningLetterChat,
} from "#lib/connect/index.js";
import { keepDraft } from "#lib/stores/draft.svelte.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount, langOf } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import SourceList from "#lib/ui/SourceList.svelte";
import TextField from "#lib/ui/TextField.svelte";
import { isImeKey } from "#lib/utils/ime.js";
import { parseMarkdown } from "#lib/utils/simpleMarkdown.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import { groupCitations } from "./morning-letter-document";

type Message = {
	role: "user" | "assistant";
	text: string;
	failure?: string;
	question?: string;
	citations?: MorningLetterCitation[];
	scanned?: number;
};

type Props = {
	withinHours?: number;
	targetDate?: string;
};

let { withinHours = 24, targetDate }: Props = $props();

const id = $props.id();
let messages = $state<Message[]>([]);
let isLoading = $state(false);
let inputValue = $state("");
let box = $state<HTMLInputElement | HTMLTextAreaElement | null>(null);
let stream: AbortController | null = null;

keepDraft(
	() => "morning-letter",
	() => inputValue,
	(text) => {
		inputValue = text;
	},
);

let thread: HTMLElement;

const onScreen = (node: Element | null | undefined) => {
	const rect = node?.getBoundingClientRect();
	return Boolean(rect && rect.bottom > 0 && rect.top < window.innerHeight);
};

// The answer grows above the box; a reader who has scrolled elsewhere is left there.
async function follow() {
	const watching = onScreen(box) || onScreen(thread.lastElementChild);
	await tick();
	if (watching) box?.scrollIntoView({ block: "nearest" });
}

function finish(change: Partial<Message>) {
	Object.assign(messages.at(-1) ?? {}, change);
	isLoading = false;
	stream = null;
}

function fail(question: string, error: unknown) {
	console.error("Chat error:", error);
	const partial = Boolean(messages.at(-1)?.text);
	if (!partial) inputValue ||= question;
	finish({
		question,
		failure: partial
			? "Could not finish the answer."
			: "Could not answer. Your question is still in the box.",
	});
	// The Retry button appears under the answer.
	void follow();
}

function send(event?: Event) {
	event?.preventDefault();
	const question = inputValue.trim();
	if (!question || isLoading) return;
	inputValue = "";
	submit(question);
}

function retry(question: string) {
	messages.splice(-2);
	if (inputValue.trim() === question) inputValue = "";
	box?.focus();
	submit(question);
}

function submit(question: string) {
	stream?.abort();
	isLoading = true;
	messages.push({ role: "user", text: question });
	const history = messages.map((m) => ({ role: m.role, content: m.text }));
	messages.push({ role: "assistant", text: "" });
	void follow();

	let buffered = "";
	let lastUpdate = 0;
	try {
		stream = streamMorningLetterChat(
			createClientTransport(),
			{ messages: history, withinHours, targetDate },
			(text) => {
				buffered += text;
				if (Date.now() - lastUpdate <= 50) return;
				lastUpdate = Date.now();
				Object.assign(messages.at(-1) ?? {}, { text: buffered });
			},
			(meta) => {
				// A second note carries no counts, and must not take the first ones away.
				Object.assign(messages.at(-1) ?? {}, {
					...(meta.citations.length > 0 && { citations: meta.citations }),
					...(meta.articlesScanned && { scanned: meta.articlesScanned }),
				});
			},
			(result) =>
				finish({
					text: result.answer || buffered,
					...(result.citations.length > 0 && { citations: result.citations }),
				}),
			() =>
				finish({
					text: "I couldn't find enough recent news to answer that. Try asking about a different topic from this edition's news.",
				}),
			(error) => {
				if (buffered) Object.assign(messages.at(-1) ?? {}, { text: buffered });
				fail(question, error);
			},
		);
	} catch (error) {
		fail(question, error);
	}
}

// A followed hash would add a history entry.
function showSource(node: HTMLElement) {
	return on(node, "click", (event) => {
		const mark = (event.target as Element).closest("a[data-cite]");
		if (!mark) return;
		event.preventDefault();
		const id = mark.getAttribute("href")?.slice(1);
		node.querySelector<HTMLElement>(`#${id} a`)?.focus();
	});
}

function handleKeydown(event: KeyboardEvent) {
	if (isImeKey(event)) return;
	if (event.key === "Enter" && !event.shiftKey) send(event);
}

onDestroy(() => stream?.abort());
</script>

<Section title="Develop from here">
	<div bind:this={thread} role="log" aria-live="polite" aria-busy={isLoading}>
		{#each messages as message, i (i)}
			{@const grouped = groupCitations(message.citations ?? [])}
			<article data-role={message.role} {@attach showSource}>
				{#if message.role === "user"}
					<h3 class="t-ui yours" lang={langOf(message.text)}>{message.text}</h3>
				{:else}
					{#if message.text}
						<div class="t-body answer" lang={langOf(message.text)}>
							{@html linkCitations(parseMarkdown(message.text), grouped.numberOf, `${id}-${i}`)}
						</div>
					{/if}
					{#if message.failure}
						<p class="t-ui failure" role="alert">{message.failure}</p>
						{#if message.question && i === messages.length - 1}
							<Button variant="secondary" onclick={() => retry(message.question ?? "")}>Retry</Button>
						{/if}
					{/if}
					{#if message.scanned}
						<p class="t-meta slate">{formatCount(message.scanned)} articles scanned</p>
					{/if}
					{#if grouped.cited.length}
						<SourceList
							idPrefix="{id}-{i}"
							sources={grouped.cited.map((c) => ({
								title: c.title || "Untitled",
								href: sanitizeHrefUrl(c.url) ?? undefined,
							}))}
						/>
					{/if}
				{/if}
			</article>
		{/each}
	</div>
	{#if isLoading && !messages.at(-1)?.text}
		<p class="a-wait" role="status"><i></i><span>Searching recent news…</span></p>
	{/if}

	<form onsubmit={send}>
		<TextField
			label="Ask about this letter"
			hideLabel
			multiline
			rows={1}
			placeholder="Ask about this letter"
			readonly={isLoading}
			bind:value={inputValue}
			bind:element={box}
			onkeydown={handleKeydown}
		/>
		<Button type="submit" busy={isLoading}>Ask</Button>
	</form>
	<p class="t-meta slate">Searches news from the past {withinHours} hours.</p>
</Section>

<style>
	article {
		padding: var(--space-3) 0;
		overflow-wrap: anywhere;
	}
	.answer :global(p + p) {
		margin-top: var(--space-2);
	}
	.failure {
		color: var(--alt-error);
	}
	form {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		align-items: end;
		gap: var(--space-3);
		margin: var(--space-3) 0 var(--space-2);
	}
</style>
