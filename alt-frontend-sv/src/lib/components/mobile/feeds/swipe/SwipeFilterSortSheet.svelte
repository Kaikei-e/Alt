<script lang="ts">
import { onDestroy } from "svelte";
import * as Sheet from "#lib/components/ui/sheet/index.js";
import type { ConnectFeedSource } from "#lib/connect/feeds.js";
import { useKeyboardOffset } from "#lib/hooks/useKeyboardOffset.svelte.js";
import Button from "#lib/ui/Button.svelte";
import { pluralize } from "#lib/ui/format.js";
import TextField from "#lib/ui/TextField.svelte";
import {
	collectFeedLinkIdsByDomain,
	getEffectiveDomain,
	groupSourcesByDomain,
} from "#lib/utils/feed-source-filter.js";

interface Props {
	open?: boolean;
	sources: ConnectFeedSource[];
	excludedFeedLinkIds: string[];
	onExclude: (ids: string[]) => void;
	onClearExclusion: () => void;
}

let {
	open: isOpen = $bindable(false),
	sources,
	excludedFeedLinkIds,
	onExclude,
	onClearExclusion,
}: Props = $props();

let query = $state("");
let closeTimer: ReturnType<typeof setTimeout> | null = null;
let field = $state<HTMLInputElement | HTMLTextAreaElement | null>(null);

onDestroy(() => {
	if (closeTimer) clearTimeout(closeTimer);
});

const kb = useKeyboardOffset(() => isOpen);

const excludedDomain = $derived.by(() => {
	if (excludedFeedLinkIds.length === 0) return null;
	const source = sources.find((s) => excludedFeedLinkIds.includes(s.id));
	return source ? getEffectiveDomain(source.url) : null;
});

const domainEntries = $derived.by(() => {
	const grouped = groupSourcesByDomain(sources);
	return [...grouped.entries()]
		.map(([domain, items]) => ({
			domain,
			count: items.length,
		}))
		.sort((a, b) => a.domain.localeCompare(b.domain));
});

const displayedDomains = $derived(
	query.trim() === ""
		? domainEntries
		: domainEntries.filter((e) =>
				e.domain.toLowerCase().includes(query.toLowerCase()),
			),
);

function handleSelect(domain: string) {
	// Closes the on-screen keyboard before the sheet leaves.
	if (field) field.readOnly = true;
	if (document.activeElement instanceof HTMLElement) {
		document.activeElement.blur();
	}

	const ids = collectFeedLinkIdsByDomain(sources, domain);
	onExclude(ids);
	query = "";

	if (closeTimer) clearTimeout(closeTimer);
	closeTimer = setTimeout(() => {
		closeTimer = null;
		isOpen = false;
	}, 350);
}
</script>

<!-- Bottom Sheet (opened from the Dispatch header trigger) -->
<Sheet.Root bind:open={isOpen}>
	<Sheet.Content
		side="bottom"
		class="max-h-[70dvh] w-full max-w-full p-0 gap-0 flex flex-col overflow-hidden"
		style={kb.style}
		onOpenAutoFocus={(e) => e.preventDefault()}
		onCloseAutoFocus={(e) => e.preventDefault()}
	>
		<div class="sheet-head">
			<Sheet.Title class="sheet-title">Filter</Sheet.Title>
		</div>

		<div class="sheet-body">
			<TextField
				label="Hide a source"
				placeholder="Find a source"
				bind:value={query}
				bind:element={field}
				inputmode="search"
				enterkeyhint="search"
				data-testid="exclude-search-input"
			/>

			<ul class="sources" aria-label="Feed sources">
				{#each displayedDomains as entry (entry.domain)}
					{@const hidden = entry.domain === excludedDomain}
					<li>
						<button
							type="button"
							class="source"
							aria-pressed={hidden}
							onclick={() => (hidden ? onClearExclusion() : handleSelect(entry.domain))}
							data-testid={hidden ? "exclude-chip-active" : "exclude-source-item"}
						>
							<span class="t-ui domain">{entry.domain}</span>
							<span class="t-meta slate">{hidden ? "Hidden" : pluralize(entry.count, "feed")}</span>
						</button>
					</li>
				{:else}
					<li class="t-meta slate empty">No matching sources.</li>
				{/each}
			</ul>
			<p class="t-meta slate">Hides the source here only. You stay subscribed.</p>
		</div>

		<div class="sheet-foot">
			<Button class="show" onclick={() => (isOpen = false)}>Show articles</Button>
		</div>
	</Sheet.Content>
</Sheet.Root>

<style>
	.sheet-head {
		padding: var(--space-4) var(--space-16) var(--space-3) var(--space-5);
		border-bottom: var(--rule-head) solid var(--alt-charcoal);
	}

	.sheet-head :global(.sheet-title) {
		font-family: var(--font-display);
		font-size: var(--text-screen);
		line-height: var(--text-screen--line-height);
	}

	.sheet-body {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: var(--space-4) var(--space-5);
	}

	.sources {
		margin-block: var(--space-3);
		border-top: var(--rule-head) solid var(--alt-charcoal);
	}

	.source {
		display: flex;
		width: 100%;
		min-height: var(--target);
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
		border-bottom: var(--rule-row) solid var(--surface-border);
		text-align: left;
		touch-action: manipulation;
	}

	.source[aria-pressed="true"],
	.source:active {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		.source:hover {
			background: var(--surface-2);
		}
	}

	.domain {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.empty {
		padding-block: var(--space-4);
	}

	.sheet-foot {
		padding: var(--space-3) var(--space-5);
		padding-bottom: calc(var(--space-3) + env(safe-area-inset-bottom, 0px));
	}

	.sheet-foot :global(.show) {
		width: 100%;
	}
</style>
