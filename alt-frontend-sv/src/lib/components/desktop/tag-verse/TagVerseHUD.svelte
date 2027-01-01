<script lang="ts">
import { onMount } from "svelte";
import Button from "#lib/ui/Button.svelte";
import { langOf, pluralize } from "#lib/ui/format.js";
import HUDArticlesTab from "./HUDArticlesTab.svelte";
import HUDRecapsTab from "./HUDRecapsTab.svelte";
import { DETAIL_PANEL_WIDTH_PX } from "./tagIndex.js";

interface Props {
	tagName: string;
	articleCount?: number;
	width?: number;
	onClose: () => void;
}

let {
	tagName,
	articleCount = 0,
	width = DETAIL_PANEL_WIDTH_PX,
	onClose,
}: Props = $props();

const uid = $props.id();
const headingId = `${uid}-detail-heading`;
const articlesTabId = `${uid}-tab-articles`;
const recapsTabId = `${uid}-tab-recaps`;
const articlesPanelId = `${uid}-panel-articles`;
const recapsPanelId = `${uid}-panel-recaps`;

let activeTab = $state<"articles" | "recaps">("articles");
let recapsActivated = $state(false);
let panelEl = $state<HTMLElement | null>(null);
let headingEl = $state<HTMLHeadingElement | null>(null);
let articlesTabEl = $state<HTMLButtonElement | null>(null);
let recapsTabEl = $state<HTMLButtonElement | null>(null);

let previouslyFocused: HTMLElement | null = null;
let focusRestored = false;
let lastFocusedTag: string | null = null;

function isElementFocusableAndVisible(
	el: HTMLElement | null,
): el is HTMLElement {
	if (!el || !document.contains(el)) return false;
	if (el.closest("[hidden]")) return false;
	const style = window.getComputedStyle(el);
	return style.display !== "none" && style.visibility !== "hidden";
}

function restoreFocus() {
	if (focusRestored) return;
	focusRestored = true;

	if (isElementFocusableAndVisible(previouslyFocused)) {
		previouslyFocused.focus();
		return;
	}

	const searchInput = document.querySelector<HTMLElement>(
		'input[type="search"]',
	);
	if (isElementFocusableAndVisible(searchInput)) {
		searchInput.focus();
		return;
	}

	const mainHeading = document.querySelector<HTMLElement>("h1");
	if (isElementFocusableAndVisible(mainHeading)) {
		mainHeading.focus();
	}
}

function closePanel() {
	restoreFocus();
	onClose();
}

$effect(() => {
	const currentTag = tagName;
	if (!headingEl || currentTag === lastFocusedTag) return;
	lastFocusedTag = currentTag;
	focusRestored = false;

	if (
		document.activeElement instanceof HTMLElement &&
		document.activeElement !== document.body &&
		!panelEl?.contains(document.activeElement)
	) {
		previouslyFocused = document.activeElement;
	}
	headingEl.focus();
});

onMount(() => {
	return () => {
		restoreFocus();
	};
});

function selectTab(tab: "articles" | "recaps") {
	activeTab = tab;
	if (tab === "recaps") {
		recapsActivated = true;
	}
}

function handleTabKeydown(e: KeyboardEvent, current: "articles" | "recaps") {
	if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
		e.preventDefault();
		const next = current === "articles" ? "recaps" : "articles";
		selectTab(next);
		if (next === "articles") {
			articlesTabEl?.focus();
		} else {
			recapsTabEl?.focus();
		}
	} else if (e.key === "Home") {
		e.preventDefault();
		selectTab("articles");
		articlesTabEl?.focus();
	} else if (e.key === "End") {
		e.preventDefault();
		selectTab("recaps");
		recapsTabEl?.focus();
	}
}

function isEditableTarget(target: EventTarget | null): boolean {
	if (!(target instanceof HTMLElement)) return false;
	const tag = target.tagName;
	if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") {
		return true;
	}
	return (
		target.isContentEditable ||
		target.getAttribute("contenteditable") === "true"
	);
}

function handleWindowKeydown(e: KeyboardEvent) {
	if (e.key !== "Escape") return;
	if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
	if (
		isEditableTarget(e.target) &&
		(!panelEl || !(e.target instanceof Node) || !panelEl.contains(e.target))
	) {
		return;
	}
	closePanel();
}
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<aside bind:this={panelEl} aria-labelledby={headingId} style:width="{width}px">
	<div class="head">
		<div class="name">
			<h2 class="t-row" id={headingId} bind:this={headingEl} tabindex="-1" lang={langOf(tagName)}>
				{tagName}
			</h2>
			<p class="t-meta slate">{pluralize(articleCount, "article")}</p>
		</div>
		<Button variant="quiet" aria-label="Close tag details" onclick={closePanel}>Close</Button>
	</div>

	<div class="a-seg" role="tablist" aria-label="Tag details">
		<button
			bind:this={articlesTabEl}
			id={articlesTabId}
			type="button"
			role="tab"
			aria-selected={activeTab === "articles"}
			aria-controls={articlesPanelId}
			tabindex={activeTab === "articles" ? 0 : -1}
			onclick={() => selectTab("articles")}
			onkeydown={(e) => handleTabKeydown(e, "articles")}
		>
			Articles
		</button>
		<button
			bind:this={recapsTabEl}
			id={recapsTabId}
			type="button"
			role="tab"
			aria-selected={activeTab === "recaps"}
			aria-controls={recapsPanelId}
			tabindex={activeTab === "recaps" ? 0 : -1}
			onclick={() => selectTab("recaps")}
			onkeydown={(e) => handleTabKeydown(e, "recaps")}
		>
			Recaps
		</button>
	</div>

	<div class="panel" id={articlesPanelId} role="tabpanel" aria-labelledby={articlesTabId} hidden={activeTab !== "articles"}>
		<HUDArticlesTab {tagName} total={articleCount} />
	</div>

	<div class="panel" id={recapsPanelId} role="tabpanel" aria-labelledby={recapsTabId} hidden={activeTab !== "recaps"}>
		{#if recapsActivated || activeTab === "recaps"}
			<HUDRecapsTab {tagName} />
		{/if}
	</div>
</aside>

<style>
	aside {
		position: absolute;
		top: 0;
		right: 0;
		bottom: 0;
		z-index: 20;
		display: flex;
		flex-direction: column;
		padding-left: var(--space-5);
		border-left: var(--rule-row) solid var(--surface-border);
		background: var(--surface-bg);
	}

	.head {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: var(--space-4);
		padding: var(--space-3) 0;
	}

	.name {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.a-seg > [aria-selected="true"] {
		background: var(--alt-charcoal);
		color: var(--surface-bg);
	}

	.panel:not([hidden]) {
		display: flex;
		flex: 1;
		flex-direction: column;
		min-height: 0;
		overflow-y: auto;
	}
</style>
