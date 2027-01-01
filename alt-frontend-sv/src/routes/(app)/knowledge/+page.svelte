<script lang="ts">
import { onMount } from "svelte";
import StackNotSetUp from "#lib/components/layout/StackNotSetUp.svelte";
import { listThemes, type ThemeSummaryItem } from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import {
	formatThemeListMeta,
	formatThemeStatusLabel,
} from "#lib/reading/themes-format.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { page } from "$app/state";

let themes = $state<ThemeSummaryItem[]>([]);
let isLoading = $state(true);
let loadError = $state(false);
let requestSeq = 0;

// What changed comes first; within each half the server's order stands.
const rows = $derived(
	themes
		.map((theme) => ({
			theme,
			status: formatThemeStatusLabel(
				theme.lastOpenedVersion,
				theme.latestVersion,
			),
		}))
		.sort((a, b) => Number(!a.status) - Number(!b.status)),
);
const absent = $derived(Boolean(page.data.absentStacks?.includes("recap")));

async function loadThemes() {
	const seq = ++requestSeq;
	isLoading = true;
	loadError = false;
	try {
		const result = await listThemes(getReadingTransport());
		if (seq !== requestSeq) return;
		themes = result;
	} catch {
		if (seq !== requestSeq) return;
		loadError = true;
	} finally {
		if (seq === requestSeq) {
			isLoading = false;
		}
	}
}

onMount(() => {
	void loadThemes();
});
</script>

<svelte:head>
	<title>Themes - Alt</title>
</svelte:head>

<div class="a-page">
	<ScreenHeader title="Themes">
		{#snippet action()}
			<Button variant="quiet" href="/knowledge/takeaways">All takeaways</Button>
		{/snippet}
	</ScreenHeader>

	{#if isLoading}
		<StateBlock state="loading" label="Loading themes" testId="themes-loading" />
	{:else if loadError}
		<StateBlock
			state="error"
			title="Could not load themes."
			onretry={() => void loadThemes()}
			testId="themes-error"
		/>
	{:else if themes.length === 0 && absent}
		<StackNotSetUp stack="recap" name="Themes" />
	{:else if themes.length === 0}
		<StateBlock
			state="empty"
			title="No themes yet."
			text="A theme appears once you have read a few articles on the same subject."
			testId="themes-empty"
		/>
	{:else}
		<ul data-testid="themes-list">
			{#each rows as { theme, status } (theme.themeId)}
				<li data-testid="theme-row">
					<a class="a-row" href={`/knowledge/themes/${encodeURIComponent(theme.themeId)}`}>
						<span class="a-row__main">
							<span class="t-row" lang={langOf(theme.title)}>{theme.title}</span>
							<span class="t-meta slate a-row__why">
								{formatThemeListMeta(theme.articleCount, theme.updatedAt)}{#if status}{" · "}<b class="status">{status}</b>{/if}
							</span>
						</span>
					</a>
				</li>
			{/each}
		</ul>
	{/if}

	{#if !(absent && themes.length === 0)}
		<p class="t-meta slate built-from">Pages built only from articles you have read.</p>
	{/if}
</div>

<style>
	li {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	li > :global(.a-row) {
		border-bottom: 0;
	}

	.status {
		color: var(--alt-charcoal);
		font-weight: 700;
	}

	.built-from {
		margin-top: var(--space-5);
	}
</style>
