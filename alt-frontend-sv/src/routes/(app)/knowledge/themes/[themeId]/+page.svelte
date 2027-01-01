<script lang="ts">
import { Code, ConnectError } from "@connectrpc/connect";
import { tick, untrack } from "svelte";
import ThemeSources from "#lib/components/theme/ThemeSources.svelte";
import ThemeText from "#lib/components/theme/ThemeText.svelte";
import ThemeTimeline from "#lib/components/theme/ThemeTimeline.svelte";
import ThemeVersions from "#lib/components/theme/ThemeVersions.svelte";
import {
	AnnotationStance,
	type ArticleAnnotationItem,
	curateThemeItem,
	getTheme,
	listArticleAnnotations,
	listThemeCurations,
	recordThemeOpened,
	removeThemeCuration,
	type ThemeCurationItem,
	ThemeCurationKind,
	type ThemePageData,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import {
	buildThemeAugurHref,
	clampMicroText,
	deriveThemeCurationView,
	MAX_CURATION_TEXT_LENGTH,
} from "#lib/reading/curation-helpers.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import TakeawayEntry from "#lib/reading/TakeawayEntry.svelte";
import {
	forgetRemoval,
	rememberRemoval,
	wasRemoved,
} from "#lib/reading/theme-removals.js";
import {
	parseVersionParam,
	sourceHostOf,
	sourceTitleOf,
	toThemeReaderItems,
} from "#lib/reading/themes-format.js";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import { useToastStore } from "#lib/stores/toast.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatArticles, formatDate, langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import Section from "#lib/ui/Section.svelte";
import Segmented from "#lib/ui/Segmented.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import TextField from "#lib/ui/TextField.svelte";
import Toast from "#lib/ui/Toast.svelte";
import { page } from "$app/state";

type LoadState = "loading" | "ready" | "not-found" | "error";
type AddMode = "question" | "note";
type Place = "key-points" | "questions" | "augur" | "notes";
const ADD_MODES = [
	{ value: "question" as const, label: "Question" },
	{ value: "note" as const, label: "Note" },
];
const REMOVED: Partial<Record<ThemeCurationKind, [Place, string]>> = {
	[ThemeCurationKind.ADD_QUESTION]: ["questions", "Question removed"],
	[ThemeCurationKind.ADD_SEED_NOTE]: ["notes", "Note removed"],
	[ThemeCurationKind.PROMOTE_AUGUR_INSIGHT]: ["augur", "Saved answer removed"],
};
const HEADINGS = {
	questions: "open-questions",
	augur: "promoted-insights",
	notes: "seed-notes",
	"key-points": "key-points",
};
const toast = useToastStore();
// A removed row takes the rows below it up, under a second tap.
const moved = createPressHold();
// A removal is only sent once Undo is gone, so the item keeps its id, date and place.
let pendingRemoval: {
	item: ThemeCurationItem;
	where: Place;
	toastId: string;
} | null = null;
let hiddenIds = $state<string[]>([]);
let movedWhere: Place | null = null;
let curationsState = $state<"loading" | "ready" | "failed">("loading");
let isRetrying = $state(false);

const themeId = $derived(page.params.themeId ?? "");
const requestedVersion = $derived(
	parseVersionParam(page.url.searchParams.get("version")),
);
const latestHref = $derived(`/knowledge/themes/${encodeURIComponent(themeId)}`);

// A long title is set one size down on a wide screen.
const isShortTitle = (title: string) =>
	[...title].length <= (langOf(title) ? 24 : 60);

let theme = $state<ThemePageData | null>(null);
let curations = $state<ThemeCurationItem[]>([]);
let sourceAnnotations = $state<ArticleAnnotationItem[]>([]);
let loadState = $state<LoadState>("loading");
// It is shown in the section it happened in, which can be far from the top.
let curationError = $state<{ where: Place; message: string } | null>(null);
let rootEl = $state<HTMLElement | null>(null);
let readerItemsFailed = $state(false);
let showDismissed = $state(false);

let showAddComposer = $state(false);
let addMode = $state<AddMode>("question");
let addText = $state("");
let isSubmittingAdd = $state(false);

let resolvingQuestionHash = $state<string | null>(null);
let resolveNote = $state("");

keepDraft(
	() => resolvingQuestionHash && `resolve:${resolvingQuestionHash}`,
	() => resolveNote,
	(text) => {
		resolveNote = text;
	},
);
keepDraft(
	() => `theme-note:${themeId}`,
	() => addText,
	(text) => {
		addText = text;
	},
);

function closeResolve(hash = resolvingQuestionHash) {
	dropDraft(`resolve:${hash}`);
	if (hash !== resolvingQuestionHash) return;
	resolvingQuestionHash = null;
	resolveNote = "";
}
let isSubmittingResolve = $state(false);
let pendingCurationKeys = $state<Record<string, boolean>>({});

function isPending(key: string): boolean {
	return Boolean(pendingCurationKeys[key]);
}

function setPending(key: string, value: boolean) {
	if (value) {
		pendingCurationKeys = { ...pendingCurationKeys, [key]: true };
	} else {
		const next = { ...pendingCurationKeys };
		delete next[key];
		pendingCurationKeys = next;
	}
}

let requestSeq = 0;
let lastRecordedKey: string | null = null;

const shown = $derived(
	curations.filter((c) => !hiddenIds.includes(c.curationId)),
);

const curationView = $derived(
	theme
		? deriveThemeCurationView(theme.keyPoints, theme.openQuestions, shown)
		: null,
);

const sourceIndexById = $derived.by(() => {
	const map = new Map<string, number>();
	if (!theme) return map;
	for (let i = 0; i < theme.sources.length; i++) {
		const src = theme.sources[i];
		if (src) map.set(src.articleId, i);
	}
	return map;
});

async function loadThemePage(id: string, version: number | undefined) {
	const seq = ++requestSeq;
	loadState = "loading";
	theme = null;
	curations = [];
	curationsState = "loading";
	sourceAnnotations = [];
	curationError = null;
	readerItemsFailed = false;
	showDismissed = false;
	showAddComposer = false;
	resolvingQuestionHash = null;

	try {
		const transport = getReadingTransport();
		const data = await getTheme(transport, id, version);
		if (seq !== requestSeq) return;
		theme = data;
		loadState = "ready";

		const key = `${data.themeId}:${data.version}`;
		if (lastRecordedKey !== key) {
			lastRecordedKey = key;
			void recordThemeOpened(
				getReadingTransport(true),
				data.themeId,
				data.version,
			);
		}

		await loadReaderItems(data);
	} catch (err) {
		if (seq !== requestSeq) return;
		if (err instanceof ConnectError && err.code === Code.NotFound) {
			loadState = "not-found";
		} else {
			loadState = "error";
		}
	}
}

async function loadReaderItems(data: ThemePageData) {
	const seq = requestSeq;
	const transport = getReadingTransport();
	const sourceIds = data.sources.map((s) => s.articleId).filter(Boolean);
	const [loadedCurations, loadedAnnotations] = await Promise.allSettled([
		listThemeCurations(transport, data.themeId, 100),
		sourceIds.length > 0
			? listArticleAnnotations(transport, sourceIds, 50)
			: [],
	]);
	if (seq !== requestSeq) return;
	if (loadedCurations.status === "fulfilled") {
		curations = loadedCurations.value.filter((c) => !wasRemoved(c.curationId));
		curationsState = "ready";
	} else if (curationsState === "loading") {
		curationsState = "failed";
	}
	if (loadedAnnotations.status === "fulfilled") {
		sourceAnnotations = loadedAnnotations.value;
	}
	readerItemsFailed =
		loadedCurations.status === "rejected" ||
		loadedAnnotations.status === "rejected";
}

function failCuration(target: string, where: Place, message: string) {
	if (target === themeId) curationError = { where, message };
}

// What held the focus may be gone or replaced; only then is it moved.
async function focusOn(name: string) {
	await tick();
	const held = document.activeElement;
	if (held && held !== document.body) return;
	const target =
		rootEl?.querySelector<HTMLElement>(
			name.startsWith("[") ? name : `[data-focus="${name}"]`,
		) ?? rootEl?.querySelector<HTMLElement>("h1");
	target?.focus();
}

// Leaving the screen, the theme or the version takes Undo away, so what waits is sent.
$effect(() => {
	void themeId;
	void requestedVersion;
	return () => untrack(() => void commitRemoval(true));
});

$effect(() => {
	if (!themeId) {
		loadState = "not-found";
		theme = null;
		return;
	}
	void loadThemePage(themeId, requestedVersion);
});

function openSourceAt(sourceIndex: number) {
	if (!theme || theme.sources.length === 0) return;
	openReaderOverlay({
		surface: ReadingSurface.THEME_PAGE,
		items: toThemeReaderItems(theme.sources),
		currentIndex: sourceIndex,
	});
}

async function handleTogglePin(
	text: string,
	hash: string,
	existingPins: readonly ThemeCurationItem[],
) {
	if (!theme) return;
	const key = `kp:${hash}`;
	if (isPending(key)) return;
	const target = themeId;
	setPending(key, true);
	curationError = null;
	try {
		const transport = getReadingTransport();
		if (existingPins.length > 0) {
			const ids = new Set(existingPins.map((p) => p.curationId));
			await Promise.all(
				existingPins.map((p) => removeThemeCuration(transport, p.curationId)),
			);
			curations = curations.filter((c) => !ids.has(c.curationId));
		} else {
			const saved = await curateThemeItem(transport, {
				themeId: theme.themeId,
				kind: ThemeCurationKind.PIN_KEY_POINT,
				targetHash: hash,
				targetText: clampMicroText(text),
			});
			if (target === themeId) curations = [saved, ...curations];
		}
		await focusOn(`pin:${hash}`);
	} catch {
		failCuration(
			target,
			"key-points",
			"Could not update the pin. Nothing else changed.",
		);
	} finally {
		setPending(key, false);
	}
}

async function handleDismissKeyPoint(
	text: string,
	hash: string,
	existingPins: readonly ThemeCurationItem[],
) {
	if (!theme) return;
	const key = `kp:${hash}`;
	if (isPending(key)) return;
	const target = themeId;
	setPending(key, true);
	curationError = null;
	try {
		const transport = getReadingTransport();
		if (existingPins.length > 0) {
			const ids = new Set(existingPins.map((p) => p.curationId));
			await Promise.all(
				existingPins.map((p) => removeThemeCuration(transport, p.curationId)),
			);
			curations = curations.filter((c) => !ids.has(c.curationId));
		}
		const saved = await curateThemeItem(transport, {
			themeId: theme.themeId,
			kind: ThemeCurationKind.DISMISS_KEY_POINT,
			targetHash: hash,
			targetText: clampMicroText(text),
		});
		if (target === themeId) curations = [saved, ...curations];
		await focusOn("dismissed");
	} catch {
		failCuration(
			target,
			"key-points",
			"Could not dismiss the key point. It is still listed.",
		);
	} finally {
		setPending(key, false);
	}
}

async function handleRemoveCurations(
	curationIds: readonly string[],
	pendingKey: string,
	where: Place,
	focus: string,
) {
	if (curationIds.length === 0 || isPending(pendingKey)) return;
	const target = themeId;
	setPending(pendingKey, true);
	curationError = null;
	try {
		const transport = getReadingTransport();
		const idSet = new Set(curationIds);
		await Promise.all(
			curationIds.map((id) => removeThemeCuration(transport, id)),
		);
		curations = curations.filter((c) => !idSet.has(c.curationId));
		await focusOn(focus);
	} catch {
		failCuration(
			target,
			where,
			where === "key-points"
				? "Could not restore the key point. It is still dismissed."
				: "Could not reopen the question. It is still resolved.",
		);
	} finally {
		setPending(pendingKey, false);
	}
}

function handleRemoveOwn(item: ThemeCurationItem | undefined) {
	const removed = item && REMOVED[item.kind];
	if (!item || !removed) return;
	const [where, message] = removed;
	// Only rows of the same list moved up under the finger.
	if (moved.held() && where === movedWhere) return;
	movedWhere = where;
	void commitRemoval();
	moved.start();
	curationError = null;
	hiddenIds = [...hiddenIds, item.curationId];
	const toastId = toast.push(message, "info", {
		action: { label: "Undo", run: undoRemoval },
	});
	pendingRemoval = { item, where, toastId };
	void focusOn(`[data-testid="theme-section-${HEADINGS[where]}"] h2`);
}

function undoRemoval() {
	const id = pendingRemoval?.item.curationId;
	pendingRemoval = null;
	hiddenIds = hiddenIds.filter((hidden) => hidden !== id);
}

async function commitRemoval(keepalive = false) {
	const pending = pendingRemoval;
	if (!pending) return;
	pendingRemoval = null;
	toast.remove(pending.toastId);
	const { curationId, themeId: owner } = pending.item;
	rememberRemoval(curationId);
	try {
		await removeThemeCuration(getReadingTransport(keepalive), curationId);
		curations = curations.filter((c) => c.curationId !== curationId);
	} catch {
		forgetRemoval(curationId);
		hiddenIds = hiddenIds.filter((hidden) => hidden !== curationId);
		// A version opened meanwhile read its list without this row.
		if (
			owner === themeId &&
			!curations.some((c) => c.curationId === curationId)
		)
			curations = [pending.item, ...curations];
		failCuration(
			owner,
			pending.where,
			"Could not remove that. It is still saved.",
		);
	}
}

function dismissToast(id: string) {
	toast.remove(id);
	if (id === pendingRemoval?.toastId) void commitRemoval();
}

function sendWhenHidden() {
	if (document.visibilityState === "hidden") void commitRemoval(true);
}

async function retryReaderItems() {
	if (!theme || isRetrying) return;
	isRetrying = true;
	await loadReaderItems(theme);
	isRetrying = false;
	if (!readerItemsFailed) await focusOn("title");
}

async function retryTheme() {
	await loadThemePage(themeId, requestedVersion);
	if (loadState === "ready") await focusOn("title");
}

function promotedThreadHref(conversationId: string): string {
	const base = `/augur/${encodeURIComponent(conversationId)}`;
	if (!theme) return base;
	const params = new URLSearchParams();
	params.set("themeId", theme.themeId);
	if (theme.title.trim()) {
		params.set("themeTitle", theme.title.trim());
	}
	return `${base}?${params.toString()}`;
}

async function handleAddCuration() {
	if (!theme || isSubmittingAdd) return;
	const cleaned = clampMicroText(addText, MAX_CURATION_TEXT_LENGTH);
	if (!cleaned) return;
	const target = themeId;
	isSubmittingAdd = true;
	curationError = null;
	try {
		const saved = await curateThemeItem(getReadingTransport(), {
			themeId: theme.themeId,
			kind:
				addMode === "question"
					? ThemeCurationKind.ADD_QUESTION
					: ThemeCurationKind.ADD_SEED_NOTE,
			targetText: cleaned,
		});
		dropDraft(`theme-note:${target}`);
		if (target !== themeId) return;
		curations = [saved, ...curations];
		addText = "";
		showAddComposer = false;
		await focusOn("add");
	} catch {
		failCuration(
			target,
			"questions",
			"Could not save to this theme. Your text is still here.",
		);
	} finally {
		isSubmittingAdd = false;
	}
}

async function handleResolveQuestion(text: string, hash: string) {
	if (!theme || isSubmittingResolve) return;
	const target = themeId;
	isSubmittingResolve = true;
	curationError = null;
	try {
		const saved = await curateThemeItem(getReadingTransport(), {
			themeId: theme.themeId,
			kind: ThemeCurationKind.RESOLVE_QUESTION,
			targetHash: hash,
			targetText: clampMicroText(text),
			userNote: clampMicroText(resolveNote, MAX_CURATION_TEXT_LENGTH),
		});
		closeResolve(hash);
		if (target === themeId) curations = [saved, ...curations];
		await focusOn(`reopen:${hash}`);
	} catch {
		failCuration(
			target,
			"questions",
			"Could not resolve the question. Your note is still here.",
		);
	} finally {
		isSubmittingResolve = false;
	}
}

async function toggleComposer() {
	showAddComposer = !showAddComposer;
	curationError = null;
	if (!showAddComposer) return;
	await tick();
	rootEl?.querySelector<HTMLElement>("[data-composer] input")?.focus();
}

function closeComposer() {
	showAddComposer = false;
	addText = "";
	void focusOn("add");
}

async function toggleResolve(hash: string) {
	if (resolvingQuestionHash === hash) {
		closeResolve();
		return;
	}
	resolvingQuestionHash = hash;
	resolveNote = "";
	await tick();
	rootEl?.querySelector<HTMLElement>("[data-resolve] input")?.focus();
}

function cancelResolve(hash: string) {
	closeResolve();
	void focusOn(`resolve:${hash}`);
}
</script>

<svelte:window onpagehide={() => void commitRemoval(true)} />
<svelte:document onvisibilitychange={sendWhenHidden} />

<svelte:head>
	<title>{theme ? `${theme.title} - Alt` : "Theme - Alt"}</title>
</svelte:head>

{#snippet failure(where: Place)}
	{#if curationError?.where === where}
		<div class="notice">
			<Notice tone="bad" data-testid="theme-curation-error">
				{curationError.message}
			</Notice>
		</div>
	{/if}
{/snippet}

<div class="a-page" bind:this={rootEl}>
	{#if loadState !== "not-found"}
		<BackHeader label="Themes" href="/knowledge" data-testid="theme-back">
			{#snippet aside()}
				{#if theme}
					<span class="t-meta slate" data-testid="theme-meta">
						{[`Version ${theme.version}`, formatDate(theme.createdAt)]
							.filter(Boolean)
							.join(" · ")}
					</span>
				{/if}
			{/snippet}
		</BackHeader>
	{/if}

	{#if loadState === "loading"}
		<StateBlock state="loading" label="Loading this theme" testId="theme-loading" />
	{:else if loadState === "not-found"}
		<StateBlock
			state="empty"
			title="This theme does not exist."
			testId="theme-not-found"
		>
			{#snippet actions()}
				<Button variant="quiet" href="/knowledge">Themes</Button>
			{/snippet}
		</StateBlock>
	{:else if loadState === "error"}
		<StateBlock
			state="error"
			title="Could not load this theme."
			text="What you saved here is kept."
			testId="theme-error"
			onretry={() => void retryTheme()}
		/>
	{:else if theme && curationView}
		<div class="columns">
			<div class="main">
				<header>
					<h1
						class="t-title theme-title"
						class:is-short={isShortTitle(theme.title)}
						lang={langOf(theme.title)}
						tabindex="-1"
					>
						{theme.title}
					</h1>
					<p class="t-meta slate built">
						Built from {formatArticles(theme.sources.length)} you have read
					</p>
					{#if theme.version < theme.latestVersion}
						<div class="notice">
							<Notice tone="warn" data-testid="theme-older-notice">
								You are reading an older version.
								{#snippet action()}
									<Button variant="quiet" href={latestHref}>Latest</Button>
								{/snippet}
							</Notice>
						</div>
					{/if}
				</header>

				{#if readerItemsFailed}
					<div class="notice">
						<Notice tone="warn" data-testid="theme-reader-items-error">
							Could not load your pins, questions and notes for this theme.
							{#snippet action()}
								<Button
									variant="quiet"
									busy={isRetrying}
									onclick={() => void retryReaderItems()}
								>
									Retry
								</Button>
							{/snippet}
						</Notice>
					</div>
				{/if}

				{#if theme.whatChanged.length > 0}
					<Section title="What changed" data-testid="theme-section-what-changed">
						<ul class="changes">
							{#each theme.whatChanged as item, idx (idx)}
								<li>
									<ThemeText
										text={item.text}
										sourceArticleIds={item.sourceArticleIds}
										sources={theme.sources}
										onopen={openSourceAt}
									/>
								</li>
							{/each}
						</ul>
					</Section>
				{/if}

				{#if theme.keyPoints.length > 0}
					{@const dismissed = curationView.dismissedKeyPoints}
					<Section title="Key points" data-testid="theme-section-key-points">
						{#snippet action()}
							{#if dismissed.length > 0}
								<Button
									variant="quiet"
									data-testid="theme-toggle-dismissed"
									data-focus="dismissed"
									aria-expanded={showDismissed}
									onclick={() => (showDismissed = !showDismissed)}
								>
									{showDismissed ? "Hide dismissed" : `${dismissed.length} dismissed`}
								</Button>
							{/if}
						{/snippet}
						{@render failure("key-points")}
						{#if showDismissed && dismissed.length > 0}
							<ul data-testid="theme-dismissed-list">
								{#each dismissed as row (row.dismissCuration.curationId)}
									<li class="row">
										<p class="t-body slate" lang={langOf(row.item.text)}>{row.item.text}</p>
										<Button
											variant="quiet"
											busy={isPending(`kp:${row.hash}`)}
											onclick={() =>
												void handleRemoveCurations(
													row.dismissCurations.map((c) => c.curationId),
													`kp:${row.hash}`,
													"key-points",
													`pin:${row.hash}`,
												)}
										>
											Restore
										</Button>
									</li>
								{/each}
							</ul>
						{/if}
						<ul>
							{#each curationView.visibleKeyPoints as row (row.hash + row.item.text)}
								<li class="row" data-testid="theme-keypoint-row">
									{#if row.pinCuration}
										<p class="t-meta yours">Pinned</p>
									{/if}
									<ThemeText
										text={row.item.text}
										sourceArticleIds={row.item.sourceArticleIds}
										sources={theme.sources}
										onopen={openSourceAt}
									/>
									<div class="a-acts" data-testid="theme-keypoint-actions">
										<Button
											variant="quiet"
											data-focus="pin:{row.hash}"
											busy={isPending(`kp:${row.hash}`)}
											onclick={() =>
												void handleTogglePin(row.item.text, row.hash, row.pinCurations)}
										>
											{row.pinCuration ? "Unpin" : "Pin"}
										</Button>
										<Button
											variant="quiet"
											busy={isPending(`kp:${row.hash}`)}
											onclick={() =>
												void handleDismissKeyPoint(
													row.item.text,
													row.hash,
													row.pinCurations,
												)}
										>
											Dismiss
										</Button>
									</div>
								</li>
							{/each}
						</ul>
					</Section>
				{/if}

				{#if theme.timeline.length > 0}
					<ThemeTimeline
						entries={theme.timeline}
						sources={theme.sources}
						onopen={openSourceAt}
					/>
				{/if}
			</div>

			<div class="side">
				<Section title="Open questions" data-testid="theme-section-open-questions">
					{#snippet action()}
						<Button
							variant="quiet"
							data-testid="theme-add-curation-toggle"
							data-focus="add"
							aria-expanded={showAddComposer}
							onclick={() => void toggleComposer()}
						>
							Add yours
						</Button>
					{/snippet}
					{@render failure("questions")}

					{#if showAddComposer}
						<form
							class="form"
							data-composer
							data-testid="theme-add-curation-form"
							onsubmit={(e) => {
								e.preventDefault();
								void handleAddCuration();
							}}
						>
							<Segmented
								label="Item type"
								options={ADD_MODES}
								value={addMode}
								onchange={(mode) => (addMode = mode)}
							/>
							<TextField
								label={addMode === "question" ? "Your question" : "Your note"}
								type="text"
								maxlength={MAX_CURATION_TEXT_LENGTH}
								placeholder={addMode === "question"
									? "Add an open question to explore…"
									: "Add a seed note or hypothesis…"}
								lang={langOf(addText)}
								bind:value={addText}
							/>
							<div class="a-acts">
								<Button
									variant="secondary"
									type="submit"
									busy={isSubmittingAdd}
									busyLabel="Saving…"
									disabled={!addText.trim()}
								>
									Save
								</Button>
								<Button variant="quiet" onclick={closeComposer}>Cancel</Button>
							</div>
						</form>
					{/if}

					{#if curationsState === "loading" && curationView.openQuestionRows.length === 0}
						<StateBlock state="loading" label="Loading your questions" />
					{:else if curationsState === "failed"}
						<p class="t-meta slate empty">Could not load your questions.</p>
					{:else if curationView.openQuestionRows.length === 0}
						<p class="t-meta slate empty">No open questions yet.</p>
					{/if}
					<ul>
						{#each curationView.openQuestionRows as row (row.userCurationId ?? row.hash + row.text)}
							{@const own = curations.find((c) => c.curationId === row.userCurationId)}
							<li class="row" data-testid="theme-open-question-row">
								{#snippet actions()}
									{#if row.resolvedCuration}
										<button
											type="button"
											data-focus="reopen:{row.hash}"
											aria-disabled={isPending(`oq:${row.hash}`)}
											onclick={() =>
												void handleRemoveCurations(
													row.resolvedCurations.map((c) => c.curationId),
													`oq:${row.hash}`,
													"questions",
													`resolve:${row.hash}`,
												)}
										>
											Reopen
										</button>
									{:else}
										<button
											type="button"
											data-focus="resolve:{row.hash}"
											aria-expanded={resolvingQuestionHash === row.hash}
											onclick={() => void toggleResolve(row.hash)}
										>
											Resolve
										</button>
										<a
											href={buildThemeAugurHref({
												question: row.text,
												themeId,
												themeTitle: theme?.title,
											})}
										>
											Ask Augur
										</a>
									{/if}
									{#if row.userCurationId}
										<button
											type="button"
											aria-disabled={isPending(`cur:${row.userCurationId}`)}
											onclick={() => handleRemoveOwn(own)}
										>
											Remove
										</button>
									{/if}
								{/snippet}

								{#if row.isUserAdded}
									<TakeawayEntry
										stance={AnnotationStance.QUESTION}
										label="Yours"
										note={row.text}
										excerpt=""
										savedAt={own?.createdAt}
									/>
								{:else}
									<div class:slate={Boolean(row.resolvedCuration)}>
										<ThemeText
											text={row.text}
											sourceArticleIds={row.sourceArticleIds}
											sources={theme.sources}
											onopen={openSourceAt}
										/>
									</div>
								{/if}
								{#if row.resolvedCuration}
									<div class="resolution">
										<p class="t-meta slate">
											Resolved {formatDate(row.resolvedCuration.createdAt)}
										</p>
										{#if row.resolvedCuration.userNote}
											<p class="t-ui answer" lang={langOf(row.resolvedCuration.userNote)}>
												{row.resolvedCuration.userNote}
											</p>
										{/if}
									</div>
								{/if}
								<div class="a-acts links">{@render actions()}</div>

								{#if !row.resolvedCuration && resolvingQuestionHash === row.hash}
									<form
										class="form"
										data-resolve
										onsubmit={(e) => {
											e.preventDefault();
											void handleResolveQuestion(row.text, row.hash);
										}}
									>
										<TextField
											label="Resolution note"
											type="text"
											maxlength={MAX_CURATION_TEXT_LENGTH}
											placeholder="Optional resolution note…"
											lang={langOf(resolveNote)}
											bind:value={resolveNote}
										/>
										<div class="a-acts">
											<Button variant="secondary" type="submit" busy={isSubmittingResolve}>
												Mark resolved
											</Button>
											<Button variant="quiet" onclick={() => cancelResolve(row.hash)}>
												Cancel
											</Button>
										</div>
									</form>
								{/if}
							</li>
						{/each}
					</ul>
				</Section>

				{#if sourceAnnotations.length > 0}
					<Section title="Your takeaways" data-testid="theme-section-takeaways">
						<ul>
							{#each sourceAnnotations as ann (ann.annotationId)}
								{@const sourceIdx = sourceIndexById.get(ann.articleId)}
								{@const src =
									sourceIdx !== undefined ? theme.sources[sourceIdx] : undefined}
								<li>
									<TakeawayEntry
										stance={ann.stance}
										note={ann.note}
										excerpt={ann.excerpt}
										title={src ? sourceTitleOf(src.title, src.url) : null}
										sourceLabel={src ? sourceHostOf(src.url) : null}
										savedAt={ann.createdAt}
									>
										{#snippet actions()}
											{#if sourceIdx !== undefined}
												<button type="button" onclick={() => openSourceAt(sourceIdx)}>
													Open source {sourceIdx + 1}
												</button>
											{/if}
										{/snippet}
									</TakeawayEntry>
								</li>
							{/each}
						</ul>
					</Section>
				{/if}

				{#if curationView.promotedInsights.length > 0 || curationError?.where === "augur"}
					<Section title="Saved from Augur" data-testid="theme-section-promoted-insights">
						{@render failure("augur")}
						<ul>
							{#each curationView.promotedInsights as insight (insight.curationId)}
								<li class="row">
									{#if insight.targetText}
										<p class="t-meta slate wrap" lang={langOf(insight.targetText)}>{insight.targetText}</p>
									{/if}
									{#if insight.userNote}
										<p class="t-body wrap" lang={langOf(insight.userNote)}>{insight.userNote}</p>
									{/if}
									<div class="a-acts">
										{#if insight.augurConversationId}
											<Button variant="quiet" href={promotedThreadHref(insight.augurConversationId)}>
												Open answer
											</Button>
										{/if}
										<Button
											variant="quiet"
											busy={isPending(`cur:${insight.curationId}`)}
											onclick={() => handleRemoveOwn(insight)}
										>
											Remove
										</Button>
									</div>
								</li>
							{/each}
						</ul>
					</Section>
				{/if}

				{#if curationView.seedNotes.length > 0 || curationError?.where === "notes"}
					<Section title="Your notes" data-testid="theme-section-seed-notes">
						{@render failure("notes")}
						<ul>
							{#each curationView.seedNotes as seed (seed.curationId)}
								<li>
									<TakeawayEntry
										stance={AnnotationStance.INSIGHT}
										label="Your note"
										note={seed.targetText}
										excerpt=""
										savedAt={seed.createdAt}
									>
										{#snippet actions()}
											<button
												type="button"
												aria-disabled={isPending(`cur:${seed.curationId}`)}
												onclick={() => handleRemoveOwn(seed)}
											>
												Remove
											</button>
										{/snippet}
									</TakeawayEntry>
								</li>
							{/each}
						</ul>
					</Section>
				{/if}

				{#if theme.sources.length > 0}
					<ThemeSources sources={theme.sources} onopen={openSourceAt} />
				{/if}

				{#if theme.versions.length > 1}
					<ThemeVersions
						versions={theme.versions}
						current={theme.version}
						href={latestHref}
					/>
				{/if}
			</div>
		</div>
	{/if}
</div>

<Toast items={toast.items} onDismiss={dismissToast} />

<style>
	.columns {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
	}

	.main,
	.side {
		min-width: 0;
	}

	.theme-title {
		margin-top: var(--space-5);
	}

	.built,
	.empty {
		margin-top: var(--space-2);
	}

	.notice {
		margin-top: var(--space-3);
	}

	.changes {
		display: grid;
		gap: var(--space-3);
		margin-top: var(--space-2);
	}

	.row {
		padding: var(--space-3) 0 var(--space-1);
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}

	.row > :global(.a-take) {
		padding: 0;
		border-bottom: 0;
	}

	.wrap {
		overflow-wrap: anywhere;
	}

	.resolution {
		margin-top: var(--space-2);
	}

	.answer {
		font-weight: 400;
		overflow-wrap: anywhere;
	}

	/* A citation reaches below its line, which must not be over a button. */
	.row:has(:global(.a-cite)) > .a-acts {
		margin-top: var(--space-3);
	}

	.form {
		display: grid;
		gap: var(--space-3);
		padding: var(--space-3) 0;
	}

	.links > :global(:is(a, button)) {
		display: inline-flex;
		min-height: var(--target-min);
		align-items: center;
		color: var(--alt-primary);
		font-size: var(--text-ui);
		font-weight: 600;
		text-decoration: underline;
		text-underline-offset: 4px;
	}

	@media (width >= 64rem) {
		.columns {
			grid-template-columns: minmax(0, var(--measure)) minmax(16rem, 18.75rem);
			justify-content: space-between;
			column-gap: var(--space-7);
			align-items: start;
		}

		.theme-title {
			margin-top: var(--space-7);
		}

		.theme-title.is-short {
			font-size: var(--text-lead);
			line-height: var(--text-lead--line-height);
		}

		.side > :global(.a-section:first-child) {
			border-top: 0;
		}
	}
</style>
