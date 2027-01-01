<script lang="ts">
import { onDestroy, tick } from "svelte";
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

type Message = {
	role: "user" | "assistant";
	text: string;
	failure?: string;
	citations?: MorningLetterCitation[];
	scanned?: number;
};

type Props = {
	withinHours?: number;
	targetDate?: string;
	/** Where the screen already has its one primary button. */
	secondary?: boolean;
};

let { withinHours = 24, targetDate, secondary = false }: Props = $props();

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

// The answer grows above the box, which the page has to keep on screen.
async function follow() {
	await tick();
	box?.scrollIntoView({ block: "nearest" });
}

function finish(change: Partial<Message>) {
	Object.assign(messages.at(-1) ?? {}, change);
	isLoading = false;
	stream = null;
	void follow();
}

function fail(question: string, error: unknown) {
	console.error("Chat error:", error);
	const partial = Boolean(messages.at(-1)?.text);
	if (!partial) inputValue ||= question;
	finish({
		failure: partial
			? "Could not finish the answer."
			: "Could not answer. Your question is still in the box.",
	});
}

function send(event?: Event) {
	event?.preventDefault();
	const question = inputValue.trim();
	if (!question || isLoading) return;

	stream?.abort();
	inputValue = "";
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
				Object.assign(messages.at(-1) ?? {}, {
					citations: meta.citations,
					scanned: meta.articlesScanned,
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

function handleKeydown(event: KeyboardEvent) {
	if (isImeKey(event)) return;
	if (event.key === "Enter" && !event.shiftKey) send(event);
}

onDestroy(() => stream?.abort());
</script>

<Section title="Develop from here">
	<div role="log" aria-live="polite" aria-busy={isLoading}>
		{#each messages as message, i (i)}
			<article data-role={message.role}>
				{#if message.role === "user"}
					<h3 class="t-ui yours" lang={langOf(message.text)}>{message.text}</h3>
				{:else}
					{#if message.text}
						<div class="t-body answer" lang={langOf(message.text)}>
							{@html parseMarkdown(message.text)}
						</div>
					{/if}
					{#if message.failure}
						<p class="t-ui failure" role="alert">{message.failure}</p>
					{/if}
					{#if message.scanned}
						<p class="t-meta slate">{formatCount(message.scanned)} articles scanned</p>
					{/if}
					{#if message.citations?.length}
						<SourceList
							idPrefix="{id}-{i}"
							sources={message.citations.map((c) => ({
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
		<Button type="submit" variant={secondary ? "secondary" : "primary"} busy={isLoading}>Ask</Button>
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
