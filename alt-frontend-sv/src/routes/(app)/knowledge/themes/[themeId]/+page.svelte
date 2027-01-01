<script lang="ts">
import { Code, ConnectError } from "@connectrpc/connect";
import ThemeSources from "#lib/components/theme/ThemeSources.svelte";
import ThemeText from "#lib/components/theme/ThemeText.svelte";
import ThemeTimeline from "#lib/components/theme/ThemeTimeline.svelte";
import ThemeVersions from "#lib/components/theme/ThemeVersions.svelte";
import {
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
	parseVersionParam,
	sourceHostOf,
	sourceTitleOf,
	toThemeReaderItems,
} from "#lib/reading/themes-format.js";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatArticles, formatDate, langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { page } from "$app/state";

type LoadState = "loading" | "ready" | "not-found" | "error";
type AddMode = "question" | "note";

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
let curationError = $state<string | null>(null);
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

const curationView = $derived(
	theme
		? deriveThemeCurationView(theme.keyPoints, theme.openQuestions, curations)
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
	readerItemsFailed = false;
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
		curations = loadedCurations.value;
	}
	if (loadedAnnotations.status === "fulfilled") {
		sourceAnnotations = loadedAnnotations.value;
	}
	readerItemsFailed =
		loadedCurations.status === "rejected" ||
		loadedAnnotations.status === "rejected";
}

function failCuration(target: string, message: string) {
	if (target === themeId) curationError = message;
}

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
	} catch {
		failCuration(target, "Could not update pinned key point.");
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
	} catch {
		failCuration(target, "Could not dismiss key point.");
	} finally {
		setPending(key, false);
	}
}

async function handleRemoveCurations(
	curationIds: readonly string[],
	pendingKey: string,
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
	} catch {
		failCuration(target, "Could not update theme curation.");
	} finally {
		setPending(pendingKey, false);
	}
}

async function handleRemoveCuration(curationId: string) {
	await handleRemoveCurations([curationId], `cur:${curationId}`);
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
	} catch {
		failCuration(target, "Could not save item to this theme.");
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
	} catch {
		failCuration(target, "Could not resolve open question.");
	} finally {
		isSubmittingResolve = false;
	}
}
</script>

<svelte:head>
	<title>{theme ? `${theme.title} - Alt` : "Theme - Alt"}</title>
</svelte:head>

<div class="a-page">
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
			onretry={() => void loadThemePage(themeId, requestedVersion)}
		/>
	{:else if theme && curationView}
		<div class="columns">
			<div class="main">
				<header>
					<h1
						class="t-title theme-title"
						class:is-short={isShortTitle(theme.title)}
						lang={langOf(theme.title)}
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

					<div class="header-toolbar">
						<button
							type="button"
							class="quiet-btn"
							data-testid="theme-add-curation-toggle"
							onclick={() => {
								showAddComposer = !showAddComposer;
								curationError = null;
							}}
						>
							{showAddComposer ? "Close note composer" : "+ Add question or note"}
						</button>
					</div>

					{#if showAddComposer}
						<form
							class="curation-composer"
							data-testid="theme-add-curation-form"
							onsubmit={(e) => {
								e.preventDefault();
								void handleAddCuration();
							}}
						>
							<div class="composer-modes" role="group" aria-label="Item type">
								<button
									type="button"
									class="mode-pill"
									class:mode-pill--active={addMode === "question"}
									onclick={() => (addMode = "question")}
								>
									Question
								</button>
								<button
									type="button"
									class="mode-pill"
									class:mode-pill--active={addMode === "note"}
									onclick={() => (addMode = "note")}
								>
									Note
								</button>
							</div>
							<input
								type="text"
								class="composer-input"
								maxlength={MAX_CURATION_TEXT_LENGTH}
								placeholder={addMode === "question"
									? "Add an open question to explore…"
									: "Add a seed note or hypothesis…"}
								bind:value={addText}
							/>
							<div class="composer-actions">
								<button
									type="submit"
									class="primary-mini-btn"
									disabled={isSubmittingAdd || !addText.trim()}
								>
									{isSubmittingAdd ? "Saving…" : "Save"}
								</button>
								<button
									type="button"
									class="quiet-btn"
									onclick={() => {
										showAddComposer = false;
										addText = "";
									}}
								>
									Cancel
								</button>
							</div>
						</form>
					{/if}
				</header>

				{#if curationError}
					<p class="curation-error" role="alert" data-testid="theme-curation-error">
						{curationError}
					</p>
				{/if}

				{#if readerItemsFailed}
					<div class="notice">
						<Notice tone="warn" data-testid="theme-reader-items-error">
							Could not load your pins, questions and notes for this theme.
							{#snippet action()}
								<Button
									variant="quiet"
									onclick={() => theme && void loadReaderItems(theme)}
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
					<Section title="Key points" data-testid="theme-section-key-points">
						<ul class="sentence-list">
							{#each curationView.visibleKeyPoints as row (row.hash + row.item.text)}
								<li
									class="entry-row"
									class:entry-row--pinned={Boolean(row.pinCuration)}
									data-testid="theme-keypoint-row"
								>
									{#if row.pinCuration}
										<span class="status-tag">Pinned</span>
									{/if}
									<ThemeText
										text={row.item.text}
										sourceArticleIds={row.item.sourceArticleIds}
										sources={theme.sources}
										onopen={openSourceAt}
									/>
									<div class="entry-actions" data-testid="theme-keypoint-actions">
										<button
											type="button"
											class="quiet-btn"
											aria-pressed={Boolean(row.pinCuration)}
											disabled={isPending(`kp:${row.hash}`)}
											onclick={() =>
												void handleTogglePin(
													row.item.text,
													row.hash,
													row.pinCurations,
												)}
										>
											{row.pinCuration ? "Pinned" : "Pin"}
										</button>
										<button
											type="button"
											class="quiet-btn"
											disabled={isPending(`kp:${row.hash}`)}
											onclick={() =>
												void handleDismissKeyPoint(
													row.item.text,
													row.hash,
													row.pinCurations,
												)}
										>
											Dismiss
										</button>
									</div>
								</li>
							{/each}
						</ul>

						{#if curationView.dismissedKeyPoints.length > 0}
							<div class="dismissed-drawer">
								<button
									type="button"
									class="quiet-btn"
									data-testid="theme-toggle-dismissed"
									onclick={() => (showDismissed = !showDismissed)}
								>
									{showDismissed
										? "Hide dismissed"
										: `Show ${curationView.dismissedKeyPoints.length} dismissed`}
								</button>
								{#if showDismissed}
									<ul class="dismissed-list" data-testid="theme-dismissed-list">
										{#each curationView.dismissedKeyPoints as row (row.dismissCuration.curationId)}
											<li class="dismissed-row">
												<span class="dismissed-text">{row.item.text}</span>
												<button
													type="button"
													class="quiet-btn"
													disabled={isPending(`kp:${row.hash}`)}
													onclick={() =>
														void handleRemoveCurations(
															row.dismissCurations.map((c) => c.curationId),
															`kp:${row.hash}`,
														)}
												>
													Restore
												</button>
											</li>
										{/each}
									</ul>
								{/if}
							</div>
						{/if}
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
				{#if curationView.openQuestionRows.length > 0}
					<Section title="Open questions" data-testid="theme-section-open-questions">
						<ul class="sentence-list">
							{#each curationView.openQuestionRows as row (row.userCurationId ?? row.hash + row.text)}
								<li
									class="entry-row"
									class:entry-row--resolved={Boolean(row.resolvedCuration)}
									data-testid="theme-open-question-row"
								>
									<div class="question-badges">
										{#if row.isUserAdded}
											<span class="status-tag">Your question</span>
										{/if}
										{#if row.resolvedCuration}
											<span class="status-tag status-tag--resolved">Resolved</span>
										{/if}
									</div>
									<ThemeText
										text={row.text}
										sourceArticleIds={row.sourceArticleIds}
										sources={theme.sources}
										onopen={openSourceAt}
									/>

									{#if row.resolvedCuration}
										{#if row.resolvedCuration.userNote}
											<p class="resolution-note">
												{row.resolvedCuration.userNote}
											</p>
										{/if}
										<div class="entry-actions">
											<button
												type="button"
												class="quiet-btn"
												disabled={isPending(`oq:${row.hash}`)}
												onclick={() =>
													void handleRemoveCurations(
														row.resolvedCurations.map((c) => c.curationId),
														`oq:${row.hash}`,
													)}
											>
												Reopen
											</button>
											{#if row.userCurationId}
												<button
													type="button"
													class="quiet-btn"
													disabled={isPending(`cur:${row.userCurationId}`)}
													onclick={() =>
														void handleRemoveCuration(row.userCurationId ?? "")}
												>
													Remove
												</button>
											{/if}
										</div>
									{:else}
										<div class="entry-actions">
											<a
												href={buildThemeAugurHref({
													question: row.text,
													themeId: theme.themeId,
													themeTitle: theme.title,
												})}
												class="quiet-link"
											>
												Ask Augur
											</a>
											<button
												type="button"
												class="quiet-btn"
												onclick={() => {
													if (resolvingQuestionHash === row.hash) {
														closeResolve();
														return;
													}
													resolvingQuestionHash = row.hash;
													resolveNote = "";
												}}
											>
												Resolve
											</button>
											{#if row.userCurationId}
												<button
													type="button"
													class="quiet-btn"
													disabled={isPending(`cur:${row.userCurationId}`)}
													onclick={() =>
														void handleRemoveCuration(row.userCurationId ?? "")}
												>
													Remove
												</button>
											{/if}
										</div>

										{#if resolvingQuestionHash === row.hash}
											<form
												class="resolve-form"
												onsubmit={(e) => {
													e.preventDefault();
													void handleResolveQuestion(row.text, row.hash);
												}}
											>
												<input
													type="text"
													class="composer-input"
													maxlength={MAX_CURATION_TEXT_LENGTH}
													placeholder="Optional resolution note…"
													bind:value={resolveNote}
												/>
												<div class="composer-actions">
													<button
														type="submit"
														class="primary-mini-btn"
														disabled={isSubmittingResolve}
													>
														Mark resolved
													</button>
													<button
														type="button"
														class="quiet-btn"
														onclick={() => closeResolve()}
													>
														Cancel
													</button>
												</div>
											</form>
										{/if}
									{/if}
								</li>
							{/each}
						</ul>
					</Section>
				{/if}

				{#if curationView.promotedInsights.length > 0}
					<Section title="Promoted from Augur" data-testid="theme-section-promoted-insights">
						<ul class="sentence-list">
							{#each curationView.promotedInsights as insight (insight.curationId)}
								<li class="entry-row">
									{#if insight.targetText}
										<p class="insight-question">{insight.targetText}</p>
									{/if}
									{#if insight.userNote}
										<p class="entry-sentence">{insight.userNote}</p>
									{/if}
									<div class="entry-actions">
										{#if insight.augurConversationId}
											<a
												href={promotedThreadHref(insight.augurConversationId)}
												class="quiet-link"
											>
												Open thread
											</a>
										{/if}
										<button
											type="button"
											class="quiet-btn"
											disabled={isPending(`cur:${insight.curationId}`)}
											onclick={() => void handleRemoveCuration(insight.curationId)}
										>
											Remove
										</button>
									</div>
								</li>
							{/each}
						</ul>
					</Section>
				{/if}

				{#if curationView.seedNotes.length > 0}
					<Section title="Your notes" data-testid="theme-section-seed-notes">
						<ul class="sentence-list">
							{#each curationView.seedNotes as seed (seed.curationId)}
								<li class="entry-row">
									<p class="entry-sentence">{seed.targetText}</p>
									<div class="entry-actions">
										<button
											type="button"
											class="quiet-btn"
											onclick={() => void handleRemoveCuration(seed.curationId)}
										>
											Remove
										</button>
									</div>
								</li>
							{/each}
						</ul>
					</Section>
				{/if}

				{#if sourceAnnotations.length > 0}
					<Section title="Your takeaways" data-testid="theme-section-takeaways">
						<ul class="sentence-list">
							{#each sourceAnnotations as ann (ann.annotationId)}
								{@const sourceIdx = sourceIndexById.get(ann.articleId)}
								{@const src =
									sourceIdx !== undefined ? theme.sources[sourceIdx] : undefined}
								<li class="entry-row">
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
													Open source [{sourceIdx + 1}]
												</button>
											{/if}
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

	.built {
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

	.quiet-link,
	.quiet-btn {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		min-width: 44px;
		padding: 0;
		border: none;
		background: transparent;
		font-family: var(--font-mono);
		font-size: 0.75rem;
		color: var(--alt-slate);
		text-decoration: underline;
		text-underline-offset: 0.2em;
		cursor: pointer;
		touch-action: manipulation;
	}

	.quiet-btn {
		color: var(--alt-charcoal);
	}

	.quiet-link:active,
	.quiet-btn:active {
		color: var(--alt-charcoal);
	}

	.header-toolbar {
		display: flex;
		align-items: center;
		gap: 0.75rem;
	}

	.curation-composer,
	.resolve-form {
		margin-top: 0.5rem;
		padding: 0.75rem;
		border: 1px solid var(--surface-border);
		background: var(--surface-2);
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
	}

	.composer-modes {
		display: flex;
		gap: 0.35rem;
	}

	.mode-pill {
		min-height: 44px;
		padding: 0 0.75rem;
		border: 1px solid var(--surface-border);
		background: var(--surface-bg);
		font-family: var(--font-mono);
		font-size: 0.72rem;
		color: var(--alt-charcoal);
		cursor: pointer;
	}

	.mode-pill--active {
		border-color: var(--alt-charcoal);
		background: var(--alt-charcoal);
		color: var(--surface-bg);
	}

	.composer-input {
		width: 100%;
		box-sizing: border-box;
		padding: 0.5rem 0.6rem;
		border: 1px solid var(--surface-border);
		background: var(--surface-bg);
		font-family: var(--font-body);
		font-size: 0.95rem;
		color: var(--alt-charcoal);
	}

	.composer-actions {
		display: flex;
		align-items: center;
		gap: 0.75rem;
	}

	.primary-mini-btn {
		min-height: 44px;
		padding: 0 0.9rem;
		border: 1.5px solid var(--alt-charcoal);
		background: var(--alt-charcoal);
		color: var(--surface-bg);
		font-family: var(--font-body);
		font-size: 0.82rem;
		font-weight: 600;
		cursor: pointer;
	}

	.primary-mini-btn:disabled {
		opacity: 0.4;
		cursor: not-allowed;
	}

	.curation-error {
		margin: 0.75rem 0 0;
		padding: 0.5rem 0.75rem;
		border-left: 3px solid var(--alt-error);
		background: var(--surface-2);
		font-size: 0.85rem;
		color: var(--alt-error);
	}

	.sentence-list,
	.dismissed-list {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.entry-row {
		padding-top: 0.9rem;
		padding-bottom: 0.6rem;
		border-bottom: 1px solid var(--surface-border);
	}

	.entry-row--pinned {
		padding-left: 0.65rem;
		border-left: 2px solid var(--alt-charcoal);
	}

	.entry-row--resolved > :global(p) {
		color: var(--alt-slate);
	}

	.entry-row:last-child {
		border-bottom: none;
	}

	.status-tag {
		display: inline-block;
		margin-bottom: 0.25rem;
		font-family: var(--font-mono);
		font-size: 0.65rem;
		font-weight: 600;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--alt-primary);
	}

	.status-tag--resolved {
		color: var(--alt-slate);
	}

	.question-badges {
		display: flex;
		gap: 0.5rem;
		flex-wrap: wrap;
	}

	.entry-sentence {
		margin: 0;
		font-family: var(--font-body);
		font-size: 1rem;
		line-height: 1.55;
		color: var(--alt-charcoal);
		overflow-wrap: anywhere;
	}

	.insight-question {
		margin: 0 0 0.3rem;
		font-family: var(--font-mono);
		font-size: 0.78rem;
		color: var(--alt-slate);
		overflow-wrap: anywhere;
	}

	.resolution-note {
		margin: 0.35rem 0 0;
		padding-left: 0.65rem;
		border-left: 2px solid var(--surface-border);
		font-size: 0.9rem;
		line-height: 1.45;
		color: var(--alt-slate);
		overflow-wrap: anywhere;
	}

	.entry-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.85rem;
	}

	.dismissed-drawer {
		margin-top: 0.25rem;
	}

	.dismissed-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.75rem;
		padding: 0.4rem 0;
		border-top: 1px solid var(--surface-border);
	}

	.dismissed-text {
		font-size: 0.88rem;
		color: var(--alt-ash);
		overflow-wrap: anywhere;
	}
</style>
