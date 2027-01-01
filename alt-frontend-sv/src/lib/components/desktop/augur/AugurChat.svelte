<script lang="ts">
/**
 * The Ask Augur consultation — one implementation, every viewport.
 *
 * This used to be two components: this one and `mobile/search/ChatWindow`,
 * written separately against the same `streamAugurChat`, and swapped by
 * `{#if isDesktop()}` in the route. Once that branch became genuinely reactive
 * (1f83bb5), turning a phone destroyed one chat and mounted the other, which
 * threw the thread away and re-sent the question the URL still carried: one
 * question, three answers billed. The layout difference — a 720px column with
 * a citation rail beside it, versus a full-bleed phone shell — is a difference
 * in width, so it is settled in CSS below and never by mounting a second chat.
 */
import { Code, ConnectError } from "@connectrpc/connect";
import { onDestroy, onMount, tick, untrack } from "svelte";
import {
	type AugurCitation,
	createClientTransport,
	streamAugurChat,
} from "#lib/connect/index.js";
import {
	AnnotationStance,
	curateThemeItem,
	listTakeaways,
	type TakeawayView,
	ThemeCurationKind,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import {
	clampMicroText,
	MAX_CURATION_TEXT_LENGTH,
} from "#lib/reading/curation-helpers.js";
import { keepDraft } from "#lib/stores/draft.svelte.js";
import { prefersReducedMotion } from "#lib/stores/motion.svelte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatCount } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import { parseAugurUserMessage } from "#lib/utils/augur-entry.js";
import { formatAugurFallbackMessage } from "#lib/utils/augurFallback.js";
import { isImeKey } from "#lib/utils/ime.js";
import {
	createTypewriterReveal,
	type TypewriterReveal,
} from "#lib/utils/typewriterReveal.js";
import CitationRail from "./CitationRail.svelte";
import OpenQuestions from "./OpenQuestions.svelte";
import ResolveQuestion from "./ResolveQuestion.svelte";
import { type Citation, groupSources } from "./sources";
import ThreadEntry from "./ThreadEntry.svelte";

type Message = {
	id: string;
	message: string;
	role: "user" | "assistant";
	timestamp?: string;
	/** Only stored messages have it. */
	createdAt?: Date | null;
	citations?: Citation[];
	relatedCitations?: Citation[];
	// failed marks a bubble whose text we wrote ourselves (a fallback notice or
	// an error), so it can be shown to the reader without being replayed to the
	// model as something it said.
	failed?: boolean;
	// What went wrong with this turn, shown under whatever part of the answer arrived.
	note?: {
		tone: "bad" | "warn";
		text: string;
		detail?: string;
		retry?: boolean;
		/** The sentence goes on to name History, as a link. */
		history?: boolean;
	};
};

interface Props {
	initialContext?: string;
	initialQuestion?: string;
	initialMessages?: Message[];
	initialConversationId?: string;
	themeId?: string | null;
	themeTitle?: string | null;
	/** The saved question this conversation was opened from. */
	resolvesId?: string | null;
	/** `afresh` when it leaves behind what the address was opened from. */
	onConversationIdChange?: (id: string, afresh?: boolean) => void;
	/** The address still holds the question that was stopped, and going back to it would ask again. */
	onStopUnnamed?: () => void;
	/** Clears the screen when the address alone would not. */
	onNew?: () => void;
}

const {
	initialContext = "",
	initialQuestion = "",
	initialMessages = [],
	initialConversationId = "",
	themeId = null,
	themeTitle = null,
	resolvesId = null,
	onConversationIdChange,
	onNew,
	onStopUnnamed,
}: Props = $props();

let messages = $state<Message[]>(untrack(() => [...initialMessages]));
let conversationId = $state<string>(untrack(() => initialConversationId));
let promotedMessageIds = $state<Record<string, boolean>>({});
let promotingMessageId = $state<string | null>(null);
let promoteError = $state<string | null>(null);

let inputValue = $state("");
let isLoading = $state(false);
let progressStage = $state<string>("");
let statusText = $state("");
let isProvisional = $state(false);
let threadContainer = $state<HTMLDivElement | undefined>(undefined);
let currentAbortController: AbortController | null = null;
// The paced reveal for the assistant turn in flight. One per turn; stopped on
// error, fallback, destroy — the cancel the old ChatWindow never did.
let reveal: TypewriterReveal | null = null;
let takeaways = $state<TakeawayView[] | null>(null);
let takeawaysFailed = $state(false);
let olderTakeaways = $state(false);
let resolved = $state(false);
// A stopped answer is saved when the server finishes it, which would file it under whatever was asked next.
let stopped = $state(false);
const settled = createPressHold();
// A loaded thread that ends on a question is still being answered for as long as the server gives an answer.
const ANSWER_DEADLINE_MS = 10 * 60_000;
const lastStored = untrack(() => initialMessages.at(-1));
const unanswered =
	lastStored?.role !== "user"
		? null
		: Date.now() - (lastStored.createdAt?.getTime() ?? 0) <= ANSWER_DEADLINE_MS
			? "writing"
			: "lost";
const storedCount = untrack(() => initialMessages.length);
// Its answer would be filed after anything asked now.
if (unanswered === "writing") stopped = true;
let afresh = $state(false);
let stopTurn: (() => void) | null = null;
let inputEl = $state<HTMLTextAreaElement | null>(null);
let stopEl = $state<HTMLElement | null>(null);

// A plain `let`, deliberately: the auto-send effect both reads and writes this,
// and `$state` would make it a dependency of the effect that maintains it.
let lastAutoSentQuestion = "";

let hasMessages = $derived(messages.length > 0);

// The latest assistant turn drives the rail; earlier turns keep their own list under the answer.
const latestAnswer = $derived(messages.findLast((m) => m.role === "assistant"));
const sourceCount = $derived(
	groupSources(latestAnswer?.citations ?? []).sources.length,
);
const isPhoneThread = $derived(hasMessages && !isDesktop());
const firstQuestionId = $derived(messages.find((m) => m.role === "user")?.id);

const openQuestions = $derived(
	takeaways?.filter(
		(t) => t.stance === AnnotationStance.QUESTION && !t.resolvedAt,
	) ?? null,
);
const resolvable = $derived(
	openQuestions?.find((t) => t.annotationId === resolvesId),
);
const otherQuestions = $derived(
	openQuestions?.filter((t) => t.annotationId !== resolvesId) ?? null,
);
// Until the server names the thread, following a question would add it to this one.
const canLeaveForQuestion = $derived(!hasMessages || conversationId !== "");

async function loadQuestions() {
	takeawaysFailed = false;
	try {
		const listed = await listTakeaways(getReadingTransport(), { pageSize: 50 });
		takeaways = listed.items;
		olderTakeaways = Boolean(listed.nextPageToken);
	} catch {
		takeawaysFailed = true;
	}
}

function markResolved() {
	takeaways = takeaways?.filter((t) => t.annotationId !== resolvesId) ?? null;
	resolved = true;
	inputEl?.focus();
}

// Before the server names the conversation the address may still hold `?q=`, which a link would not clear.
function leave(event?: MouseEvent) {
	if (conversationId || !hasMessages || !onNew) return;
	if (event?.metaKey || event?.ctrlKey || event?.shiftKey) return;
	event?.preventDefault();
	onNew();
}

const fieldName = $derived(
	!hasMessages
		? "Your question"
		: stopped
			? "Ask a new question"
			: "Ask a follow-up",
);

async function retry() {
	const failed = messages.at(-1);
	const question = messages.at(-2);
	if (isLoading || !failed?.note || question?.role !== "user") return;
	if (failed.message) {
		messages[messages.length - 2] = { ...question, failed: true };
	} else {
		messages = messages.slice(0, -2);
		if (inputValue === question.message) inputValue = "";
	}
	await handleSend(question.message, true);
	await tick();
	stopEl?.focus();
}

function precedingUserQuestionFor(assistantIndex: number): string {
	for (let i = assistantIndex - 1; i >= 0; i--) {
		const prev = messages[i];
		if (prev?.role === "user" && prev.message.trim()) {
			return parseAugurUserMessage(prev.message).question.trim();
		}
	}
	return "";
}

async function handlePromoteInsight(msg: Message, assistantIndex: number) {
	if (!themeId || !msg.message.trim() || promotedMessageIds[msg.id]) return;
	if (promotingMessageId !== null) return;

	promotingMessageId = msg.id;
	promoteError = null;
	try {
		const userQuestion = precedingUserQuestionFor(assistantIndex);
		const insightNote = clampMicroText(msg.message, MAX_CURATION_TEXT_LENGTH);
		const targetText = clampMicroText(
			userQuestion || insightNote,
			MAX_CURATION_TEXT_LENGTH,
		);
		await curateThemeItem(createClientTransport(), {
			themeId,
			kind: ThemeCurationKind.PROMOTE_AUGUR_INSIGHT,
			targetText,
			userNote: insightNote,
			augurConversationId: conversationId,
		});
		promotedMessageIds = { ...promotedMessageIds, [msg.id]: true };
	} catch {
		promoteError =
			"Could not save the insight to the theme. Your answer is still here.";
	} finally {
		promotingMessageId = null;
	}
}

// Auto-scroll, suppressed when the reader scrolls up
let userScrolledUp = false;
// pinToBottom writes scrollTop once per revealed frame; without this flag its
// own scroll event would run the three layout reads below at 60Hz and could
// be mistaken for the reader scrolling.
let programmaticScroll = false;

function handleScroll() {
	if (programmaticScroll) {
		programmaticScroll = false;
		return;
	}
	if (!threadContainer) return;
	const { scrollTop, scrollHeight, clientHeight } = threadContainer;
	userScrolledUp = scrollHeight - scrollTop - clientHeight > 100;
}

// The synchronous pin for the reveal loop. The async scrollToBottom() below
// queues a setTimeout per call — fine for discrete events, ruinous per frame.
function pinToBottom() {
	if (userScrolledUp || !threadContainer) return;
	programmaticScroll = true;
	threadContainer.scrollTop = threadContainer.scrollHeight;
}

async function scrollToBottom() {
	await tick();
	const container = threadContainer;
	if (container) {
		setTimeout(() => {
			container.scrollTop = container.scrollHeight;
		}, 100);
	}
}

/**
 * Convert AugurCitation from Connect-RPC to component Citation format
 */
function convertCitations(citations: AugurCitation[] | undefined): Citation[] {
	if (!citations) return [];
	return citations.map((c) => ({
		URL: c.url,
		Title: c.title,
		PublishedAt: c.publishedAt,
		Kind: c.kind,
		RefID: c.refId,
	}));
}

function stageStatus(stage: string): string {
	switch (stage) {
		case "planning":
			return "Planning search…";
		case "searching":
			return "Searching evidence…";
		case "reranking":
			return "Checking evidence quality…";
		case "drafting":
			return "Drafting answer…";
		case "validating":
			return "Validating answer…";
		case "refining":
			return "Refining answer…";
		default:
			return "";
	}
}

function handleKeydown(event: KeyboardEvent) {
	if (isImeKey(event)) return;
	if (event.key === "Enter" && !event.shiftKey) {
		event.preventDefault();
		void handleSubmit();
	}
}

async function handleSubmit() {
	const typed = inputValue.trim();
	if (!typed) inputEl?.focus();
	if (!typed || isLoading) return;
	inputValue = "";
	await handleSend(typed);
}

function failureText(error: unknown, arrived: string, wrapped: boolean) {
	if (arrived) return "Could not finish the answer.";
	const kept = wrapped ? "" : " Your question is still here.";
	return error instanceof ConnectError && error.code === Code.ResourceExhausted
		? `Could not ask yet. Augur is still answering your earlier questions.${kept}`
		: `Could not get an answer.${kept}`;
}

const isEnvelope = (text: string) =>
	/^(Regarding the article:|Context:\n)/.test(text);

// The sources land under a finished answer, so following the foot of the thread would scroll the answer away.
async function showAnswerEnd(takeFocus: boolean) {
	await tick();
	const ends = threadContainer?.querySelectorAll(".entry-prose, .turn-note");
	if (!userScrolledUp)
		ends?.[ends.length - 1]?.scrollIntoView({ block: "end" });
	if (!takeFocus || document.activeElement !== document.body) return;
	const answers = threadContainer?.querySelectorAll<HTMLElement>(
		'[data-role="assistant"]',
	);
	const answer = answers?.[answers.length - 1];
	if (!answer) return;
	answer.tabIndex = -1;
	answer.focus({ preventScroll: true });
}

async function handleSend(messageText: string, again = false) {
	const text = messageText.trim();
	if (!text || isLoading) return;

	if (stopped) {
		stopped = false;
		// The same question asked again is still the one the address names.
		afresh = !again;
		messages = [];
		conversationId = "";
		resolved = false;
		promoteError = null;
	}

	// Add user message
	const userMessage: Message = {
		id: `user-${Date.now()}`,
		message: text,
		role: "user",
	};

	messages = [...messages, userMessage];
	await scrollToBottom();

	isLoading = true;
	statusText = "";
	isProvisional = false;

	// Add placeholder for assistant message
	messages = [
		...messages,
		{
			id: `assistant-${Date.now()}`,
			message: "",
			role: "assistant",
		},
	];
	const currentAssistantMessageIndex = messages.length - 1;
	const questionIndex = currentAssistantMessageIndex - 1;

	// Accumulated deltas: feeds the onComplete fallback and the history builder.
	let bufferedContent = "";

	progressStage = "";
	userScrolledUp = false;

	const patchAssistantMessage = (
		updater: (prev: Message) => Partial<Message>,
	) => {
		const current = messages[currentAssistantMessageIndex];
		if (!current) return;
		messages[currentAssistantMessageIndex] = {
			...current,
			...updater(current),
		};
	};

	const endTurn = (patch: Partial<Message>) => {
		const heldStop = stopEl !== null && document.activeElement === stopEl;
		patchAssistantMessage(() => patch);
		isLoading = false;
		progressStage = "";
		statusText = "";
		isProvisional = false;
		currentAbortController = null;
		stopTurn = null;
		// "Save insight" can appear where Stop was.
		settled.start();
		void showAnswerEnd(heldStop);
	};

	// Kept out of the history as well, or the model would read the question twice.
	const returnQuestion = () => {
		const question = messages[questionIndex];
		if (bufferedContent || !question) return;
		messages[questionIndex] = { ...question, failed: true };
		// Only what was typed goes back; an envelope built around an article or a passage is for Retry.
		if (!isEnvelope(text)) inputValue ||= text;
	};

	// Whatever had arrived stays on screen; only an empty turn hands the question back.
	const breakOff = (error: unknown) => {
		reveal?.stop();
		console.error("Chat error:", error);
		returnQuestion();
		endTurn({
			message: bufferedContent,
			failed: true,
			note: {
				tone: "bad",
				text: failureText(error, bufferedContent, isEnvelope(text)),
				detail: error instanceof Error ? error.message : "Unknown error",
				retry: true,
			},
		});
	};

	// One reveal per turn. It is the only writer of the streaming bubble's
	// text, so the loading pulse (gated on message === "") clears with the
	// first revealed character, exactly as it did with the throttled writes.
	reveal?.stop();
	reveal = createTypewriterReveal({
		immediate: prefersReducedMotion(),
		onReveal: (text) => {
			patchAssistantMessage(() => ({ message: text }));
			pinToBottom();
		},
	});

	try {
		const transport = createClientTransport();

		// Build message history (excluding the empty placeholder), and excluding
		// any turn that failed. A fallback or error bubble is our own apology
		// text, not something the model produced.
		const chatHistory = messages
			.slice(0, -1)
			.filter((m) => !m.failed)
			.map((m) => ({
				role: m.role as "user" | "assistant",
				content: m.message,
			}));

		currentAbortController = streamAugurChat(
			transport,
			{ messages: chatHistory, conversationId },
			// onDelta: text chunk received — the reveal paces it onto the screen
			(text) => {
				progressStage = "";
				bufferedContent += text;
				isProvisional = true;
				reveal?.push(text);
			},
			// onThinking: update live status text
			(text) => {
				statusText = text;
			},
			// onMeta: citations received
			(citations) => {
				patchAssistantMessage(() => ({
					citations: convertCitations(citations),
				}));
			},
			// onComplete: streaming finished
			(result) => {
				// Hard flush, same value as the message write below: revealed
				// text and message state must never disagree, and the e2e specs
				// assert the answer the moment the loading pulse clears.
				reveal?.finish(result.answer || bufferedContent);
				// Ensure final content is rendered
				endTurn({
					message: result.answer || bufferedContent,
					citations: convertCitations(result.citations),
					relatedCitations: convertCitations(result.relatedCitations),
				});
			},
			// onFallback: insufficient context
			(code) => {
				reveal?.stop();
				endTurn({
					message: "",
					failed: true,
					note: {
						tone: "warn",
						text: formatAugurFallbackMessage(code),
						retry: true,
					},
				});
			},
			// onError: error occurred
			breakOff,
			// onProgress: stage updates
			(stage) => {
				progressStage = stage;
				statusText = stageStatus(stage);
			},
			// onConversationId: server confirms the persisted id
			(id) => {
				if (!id || id === conversationId) return;
				const wasNewChat = conversationId === "";
				conversationId = id;
				if (!wasNewChat) return;
				if (afresh) onConversationIdChange?.(id, true);
				else onConversationIdChange?.(id);
			},
		);

		// The server writes the answer out even when nobody is reading, so History gets it.
		stopTurn = () => {
			currentAbortController?.abort();
			reveal?.stop();
			stopped = true;
			returnQuestion();
			endTurn({
				message: bufferedContent,
				failed: !bufferedContent,
				note: {
					tone: "warn",
					text: "Stopped. Your next question starts a new conversation. This one stays in",
					history: true,
					retry: isEnvelope(text),
				},
			});
			if (!conversationId) onStopUnnamed?.();
			void tick().then(() => inputEl?.focus());
		};
	} catch (error) {
		breakOff(error);
	}
}

onMount(() => {
	void loadQuestions();
	// A stored thread opens on its last answer, not on the sources under it.
	void showAnswerEnd(false);
});

// The stream is billed for as long as it runs, so it does not outlive the
// component that asked for it. Neither does the reveal loop: leaving it
// running past destroy is the exact leak that killed the old ChatWindow
// typewriter (ADR-000985).
onDestroy(() => {
	currentAbortController?.abort();
	currentAbortController = null;
	reveal?.stop();
	reveal = null;
});

// A draft handed over in the URL (`?context=`) belongs in the box, but only
// while the box is still the start of the conversation — never on top of what
// the reader is typing in turn three.
$effect(() => {
	const draft = initialContext;
	untrack(() => {
		if (messages.length === 0) {
			inputValue = draft;
		}
	});
});

keepDraft(
	() => `augur:${conversationId || `new:${initialContext}`}`,
	() => inputValue,
	(text) => {
		// Without a saved text, the box keeps what the effect above put there.
		if (text) inputValue = text;
	},
);

// A question handed over in the URL (`?q=`) is asked once. The guard survives a
// rotation because this component now does.
$effect(() => {
	const question = initialQuestion.trim();
	if (!question) return;
	if (question === lastAutoSentQuestion) return;
	// `?q=` starts a conversation; a screen that already holds one is about to be replaced.
	if (untrack(() => conversationId)) return;
	lastAutoSentQuestion = question;
	untrack(() => {
		void handleSend(initialQuestion);
	});
});
</script>

{#snippet questions()}
	<div class="augur-questions">
		<OpenQuestions
			questions={otherQuestions}
			failed={takeawaysFailed}
			more={olderTakeaways}
			onretry={() => void loadQuestions()}
		/>
	</div>
{/snippet}

<div class="augur-shell a-page" class:is-empty={!hasMessages}>
	{#if isPhoneThread}
		<div class="augur-back">
			<BackHeader label="Ask Augur" href="/augur" onback={leave}>
				{#snippet aside()}
					{#if sourceCount > 0 && !isLoading}
						<span class="t-meta slate">
							{formatCount(sourceCount)} {sourceCount === 1 ? "source" : "sources"}
						</span>
					{/if}
				{/snippet}
			</BackHeader>
		</div>
	{:else}
		<ScreenHeader title="Ask Augur">
			{#snippet action()}
				<div class="augur-nav">
					{#if hasMessages}
						<Button variant="quiet" href="/augur" onclick={leave}>New question</Button>
					{/if}
					<Button variant="quiet" href="/augur/history">History</Button>
				</div>
			{/snippet}
		</ScreenHeader>
	{/if}

	<div class="augur-body">
		<div class="augur-column">
			{#if themeId}
				<div class="theme-context t-meta" data-testid="augur-theme-banner">
					<span class="theme-context__name slate">
						Theme: {themeTitle || "Linked Theme"}
					</span>
					<a href={`/knowledge/themes/${encodeURIComponent(themeId)}`}>Back to theme</a>
				</div>
			{/if}
			{#if promoteError}
				<Notice tone="bad" data-testid="augur-promote-error">{promoteError}</Notice>
			{/if}
			<div bind:this={threadContainer} class="augur-thread wide" onscroll={handleScroll}>
				{#each messages as msg, idx (msg.id)}
					{@const isLast = idx === messages.length - 1}
					{@const isTurnStreaming = isLast && msg.role === "assistant" && isLoading}
					<ThreadEntry
						message={msg.message}
						role={msg.role}
						citations={msg.citations}
						index={idx}
						headingLevel={isPhoneThread && msg.id === firstQuestionId ? 1 : 2}
						streaming={isTurnStreaming}
						sourcesInRail={msg.id === latestAnswer?.id}
						canPromoteToTheme={Boolean(
							themeId &&
								msg.role === "assistant" &&
								!msg.failed &&
								msg.message.trim(),
						)}
						isPromotedToTheme={Boolean(promotedMessageIds[msg.id])}
						isPromotingToTheme={promotingMessageId === msg.id}
						onPromoteToTheme={() => {
							if (!settled.held()) void handlePromoteInsight(msg, idx);
						}}
					>
						{#snippet after()}
							{#if msg.note}
								<div class="turn-note">
									<Notice tone={msg.note.tone} role="status">
										{msg.note.text}
										{#if msg.note.history}
											<a href="/augur/history">History</a>.
										{/if}
										{#snippet action()}
											{#if isLast && msg.note?.retry}
												<Button variant="quiet" onclick={() => void retry()}>Retry</Button>
											{/if}
										{/snippet}
									</Notice>
									{#if msg.note.detail}
										<details class="t-meta slate">
											<summary>Details</summary>
											<p>{msg.note.detail}</p>
										</details>
									{/if}
								</div>
							{/if}
						{/snippet}
						{#snippet actions()}
							{#if resolvable && !afresh && msg.id === latestAnswer?.id && !isLoading && !msg.failed}
								<ResolveQuestion
									annotationId={resolvable.annotationId}
									onresolved={markResolved}
								/>
							{/if}
						{/snippet}
					</ThreadEntry>
					{#if isTurnStreaming && isProvisional && statusText}
						<div class="stage-hint t-meta slate" role="status">{statusText}</div>
					{/if}
				{/each}

				{#if unanswered && messages.length === storedCount && !isLoading}
					<div class="turn-note">
						<Notice tone="warn">
							{#if unanswered === "writing"}
								The answer is still being written. Open this conversation again from
								<a href="/augur/history">History</a> in a moment. Your next question starts a
								new conversation.
							{:else}
								No answer was saved for this question. You can ask it again here.
							{/if}
						</Notice>
					</div>
				{/if}
				{#if resolved}
					<p class="t-meta slate" role="status">Question resolved.</p>
				{/if}

				{#if isLoading && messages[messages.length - 1]?.message === ""}
					<div class="augur-loading">
						<p class="a-wait" role="status">
							<i></i>
							<span class="loading-text">
								{statusText || stageStatus(progressStage) || "Consulting the evidence…"}
							</span>
						</p>
					</div>
				{/if}
				{#if isLoading}
					<Button variant="quiet" bind:element={stopEl} onclick={() => stopTurn?.()}>Stop</Button>
				{/if}
			</div>

			<div class="augur-input-area">
				<form
					class={["ask", hasMessages && "is-follow"]}
					onsubmit={(e) => {
						e.preventDefault();
						void handleSubmit();
					}}
				>
					<label for="augur-input" class={hasMessages ? "sr-only" : "t-section"}>
						{fieldName}
					</label>
					<textarea
						bind:this={inputEl}
						id="augur-input"
						class="a-input"
						bind:value={inputValue}
						onkeydown={handleKeydown}
						placeholder={hasMessages ? fieldName : "What would you like to know?"}
						disabled={isLoading}
						rows={hasMessages ? 1 : 3}
					></textarea>
					<Button type="submit" disabled={isLoading}>Ask</Button>
				</form>
				<p class="hint t-meta slate">Enter sends. Shift and Enter adds a line.</p>
			</div>
			{#if !hasMessages && !isDesktop()}
				{@render questions()}
			{/if}
		</div>

		<div class="augur-rail-slot">
			<CitationRail
				citations={latestAnswer?.citations ?? []}
				relatedCitations={latestAnswer?.relatedCitations ?? []}
				answered={Boolean(latestAnswer?.message) && !latestAnswer?.failed && !isLoading}
			/>
			{#if isDesktop() && canLeaveForQuestion}
				{@render questions()}
			{/if}
		</div>
	</div>
</div>

<style>
	/* ===== Shell + column =====
	   Written phone-first: below 64rem the thread scrolls and the field stays under it. */
	.augur-shell {
		display: flex;
		flex-direction: column;
		height: 100%;
		background: var(--surface-bg);
		overflow: hidden;
		overscroll-behavior: none;
	}
	.augur-shell.a-page {
		padding-bottom: 0;
		padding-top: env(safe-area-inset-top, 0px);
	}
	.augur-back {
		margin: 0 calc(-1 * var(--space-5));
		padding: 0 var(--space-5) 0 var(--space-3);
		border-bottom: var(--rule-head) solid var(--alt-charcoal);
	}
	.augur-back > :global(.a-back) {
		border-bottom: 0;
	}
	.augur-nav {
		display: flex;
		gap: var(--space-5);
	}
	.augur-body,
	.augur-column {
		display: flex;
		flex: 1;
		flex-direction: column;
		min-height: 0;
		min-width: 0;
	}
	.augur-rail-slot {
		display: none;
	}

	.theme-context {
		display: flex;
		flex-shrink: 0;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		min-height: var(--target-min);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.theme-context__name {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.theme-context > a {
		flex-shrink: 0;
		color: var(--alt-primary);
		text-underline-offset: 4px;
	}

	/* ===== Thread ===== */
	.augur-thread {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		overflow-x: hidden;
		/* Room for the focus ring, which the clipping would otherwise cut. */
		margin: 0 calc(-1 * var(--space-2));
		padding: 0 var(--space-2) var(--space-5);
		overscroll-behavior-y: contain;
		-webkit-overflow-scrolling: touch;
		/* pinToBottom() owns the pin; Chrome's scroll anchoring fighting the
		   explicit scrollTop writes makes the reveal judder. */
		overflow-anchor: none;
	}
	.turn-note {
		margin-top: var(--space-3);
	}
	.turn-note a {
		color: var(--alt-primary);
		text-decoration: underline;
		text-underline-offset: 4px;
	}
	details > p {
		overflow-wrap: anywhere;
	}
	details > summary {
		min-height: var(--target-min);
		align-content: center;
	}
	.augur-loading {
		padding-top: var(--space-5);
	}
	.stage-hint {
		margin-top: var(--space-2);
	}

	/* ===== Question field ===== */
	.augur-input-area {
		flex-shrink: 0;
		padding: var(--space-3) 0;
		border-top: var(--rule-row) solid var(--surface-border);
	}
	.ask {
		display: grid;
		gap: var(--space-2);
	}
	.ask.is-follow {
		grid-template-columns: minmax(0, 1fr) auto;
		gap: var(--space-3);
		align-items: end;
	}
	.ask > textarea {
		resize: none;
		max-height: calc(2 * var(--space-16));
	}
	.ask.is-follow > textarea {
		field-sizing: content;
	}
	.hint {
		display: none;
		margin-top: var(--space-2);
	}

	/* Before the first question the field leads the screen. */
	.is-empty .augur-column {
		overflow-y: auto;
	}
	.is-empty .augur-thread {
		display: none;
	}
	.is-empty .augur-input-area {
		border-top: 0;
		padding: var(--space-5) 0 0;
	}

	@media (width >= 64rem) {
		.augur-shell {
			/* What <main> leaves of the window. */
			height: calc(100dvh - var(--space-2) - var(--space-10));
			overflow: visible;
		}
		.augur-body {
			display: grid;
			grid-template-columns: minmax(0, 1.92fr) minmax(0, 1fr);
			grid-template-rows: minmax(0, 1fr);
			column-gap: calc(var(--space-16) + var(--space-5));
		}
		/* A short thread leaves the field right under it; a long one pins it to the foot. */
		.augur-thread {
			flex: 0 1 auto;
		}
		.augur-input-area {
			border-top: 0;
			padding-top: var(--space-5);
		}
		.augur-input-area,
		.theme-context {
			max-width: var(--measure);
		}
		.hint {
			display: block;
		}
		.augur-rail-slot {
			display: block;
			min-height: 0;
			overflow-y: auto;
			margin: 0 calc(-1 * var(--space-2));
			padding: 0 var(--space-2);
		}
		.augur-rail-slot :global(.t-note) {
			font-size: var(--text-ui);
			line-height: var(--text-ui--line-height);
		}
	}
</style>
