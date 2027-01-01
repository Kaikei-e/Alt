<script lang="ts">
import { onMount, tick } from "svelte";
import ArticleSearchSection from "#lib/components/search/ArticleSearchSection.svelte";
import RecapSearchSection from "#lib/components/search/RecapSearchSection.svelte";
import TagSearchSection from "#lib/components/search/TagSearchSection.svelte";
import { useGlobalSearch } from "#lib/hooks/useGlobalSearch.svelte.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import TextField from "#lib/ui/TextField.svelte";
import { serverMessage } from "#lib/utils/errorClassification.js";
import { isImeKey } from "#lib/utils/ime.js";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const gs = useGlobalSearch();
const SECTIONS = ["articles", "recaps", "tags"];

let inputValue = $state("");
let retrying = $state(false);
let input = $state<HTMLInputElement | HTMLTextAreaElement | null>(null);

const sentence = (names: string[]) =>
	names.length > 1
		? `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`
		: (names[0] ?? "");
const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

const missing = $derived(gs.degradedSections);
const unavailable = $derived.by(() => {
	const complete = SECTIONS.filter((name) => !missing.includes(name));
	const rest = complete.length
		? ` ${capital(sentence(complete))} are complete.`
		: "";
	return `${capital(sentence(missing))} are unavailable.${rest}`;
});
const nothing = $derived(
	gs.result !== null && !gs.hasResults && missing.length === 0,
);
const shown = $derived(!gs.loading || (retrying && gs.result !== null));
/** A section that could not be asked has nothing to say about what matches. */
const answers = (name: string, hits: unknown[]) =>
	hits.length > 0 || !missing.includes(name);

async function run() {
	const words = inputValue.trim();
	if (!words) return;
	retrying = false;
	void goto(`/search?q=${encodeURIComponent(words)}`, {
		replace: true,
		reset: false,
	});
	await gs.search(words);
}

/** The control that asked is gone while it waits or once the answer is in, so the box takes the focus. */
async function retry() {
	const keep = async () => {
		await tick();
		if (document.activeElement === document.body) input?.focus();
	};
	retrying = true;
	const asked = gs.search(gs.query);
	await keep();
	await asked;
	retrying = false;
	await keep();
}

function submit(event: SubmitEvent) {
	event.preventDefault();
	void run();
}

// An Enter that ends a Japanese conversion must not send the form.
function keydown(event: KeyboardEvent) {
	if (event.key === "Enter" && isImeKey(event)) event.preventDefault();
}

function clear() {
	inputValue = "";
	gs.clear();
	void goto("/search", { replace: true, reset: false });
	input?.focus();
}

onMount(() => {
	if (!readTodayQueue.hasLoaded) void readTodayQueue.refresh().catch(() => {});
	const words = page.url.searchParams.get("q")?.trim();
	if (words) {
		inputValue = words;
		void gs.search(words);
	}
});
</script>

<svelte:head>
	<title>{gs.query ? `Search: ${gs.query} - Alt` : "Search - Alt"}</title>
</svelte:head>

<div class="a-page" data-role="reference-desk-page">
	<ScreenHeader title="Search">
		{#snippet action()}
			{#if inputValue || gs.loading || gs.result || gs.error}
				<Button variant="quiet" onclick={clear}>Clear</Button>
			{/if}
		{/snippet}
	</ScreenHeader>

	<form class="search-form" onsubmit={submit}>
		<TextField
			class="search-form__field"
			label="Words to search for"
			hideLabel
			type="search"
			placeholder="Search everything"
			autocomplete="off"
			bind:value={inputValue}
			bind:element={input}
			onkeydown={keydown}
			data-role="ref-search-input"
		/>
		<Button type="submit">Search</Button>
	</form>

	{#if missing.length > 0 && shown}
		<Notice tone="warn">
			{unavailable}
			{#snippet action()}
				<Button variant="quiet" busy={retrying} onclick={retry}>Retry</Button>
			{/snippet}
		</Notice>
	{/if}

	{#if gs.error && shown}
		<StateBlock
			state="error"
			title="Could not search."
			text={`${serverMessage(gs.error)} Your words are kept.`}
			onretry={retry}
		/>
	{/if}

	{#if retrying && gs.loading && gs.result && missing.length === 0}
		<StateBlock state="loading" label="Searching" />
	{/if}

	{#if !shown}
		<StateBlock state="loading" label="Searching" />
	{:else if nothing}
		<StateBlock state="empty" title={`Nothing matches “${gs.query}”.`}>
			{#snippet actions()}
				<Button variant="quiet" href={`/augur?q=${encodeURIComponent(gs.query)}`}>
					Ask Augur instead
				</Button>
			{/snippet}
		</StateBlock>
	{:else if gs.result}
		{@const result = gs.result}
		{#if result.articleSection && answers("articles", result.articleSection.hits)}
			<ArticleSearchSection section={result.articleSection} query={gs.query} />
		{/if}
		{#if result.recapSection && answers("recaps", result.recapSection.hits)}
			<RecapSearchSection section={result.recapSection} query={gs.query} />
		{/if}
		{#if result.tagSection && answers("tags", result.tagSection.hits)}
			<TagSearchSection section={result.tagSection} query={gs.query} />
		{/if}
	{:else if !gs.error}
		<StateBlock state="empty" title="Search your articles, recaps and tags." />
	{/if}
</div>

<style>
	.search-form {
		display: flex;
		align-items: flex-start;
		gap: var(--space-3);
		margin-block: var(--space-4);
	}

	.search-form :global(.search-form__field) {
		flex: 1;
		min-width: 0;
	}
</style>
