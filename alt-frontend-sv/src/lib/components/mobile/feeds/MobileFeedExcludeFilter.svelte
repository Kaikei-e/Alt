<script lang="ts">
import { onDestroy } from "svelte";
import * as Sheet from "#lib/components/ui/sheet/index.js";
import type { ConnectFeedSource } from "#lib/connect/feeds.js";
import { useKeyboardOffset } from "#lib/hooks/useKeyboardOffset.svelte.js";
import Button from "#lib/ui/Button.svelte";
import { pluralize } from "#lib/ui/format.js";
import Segmented from "#lib/ui/Segmented.svelte";
import TextField from "#lib/ui/TextField.svelte";
import {
	collectFeedLinkIdsByDomain,
	getEffectiveDomain,
	groupSourcesByDomain,
} from "#lib/utils/feed-source-filter.js";

interface Props {
	sources: ConnectFeedSource[];
	excludedFeedLinkIds: string[];
	unreadOnly: boolean;
	onUnreadChange: (unreadOnly: boolean) => void;
	onExclude: (feedLinkIds: string[]) => void;
	onClearExclusion: () => void;
}

const {
	sources,
	excludedFeedLinkIds,
	unreadOnly,
	onUnreadChange,
	onExclude,
	onClearExclusion,
}: Props = $props();

const SHOWN = [
	{ value: true, label: "Unread" },
	{ value: false, label: "All" },
];

let open = $state(false);
let query = $state("");

const kb = useKeyboardOffset(() => open);

const hiddenDomain = $derived.by(() => {
	const source = sources.find((s) => excludedFeedLinkIds.includes(s.id));
	return source ? getEffectiveDomain(source.url) : null;
});

const domains = $derived(
	[...groupSourcesByDomain(sources)]
		.map(([domain, items]) => ({ domain, count: items.length }))
		.filter((e) => e.domain.toLowerCase().includes(query.trim().toLowerCase()))
		.sort((a, b) => a.domain.localeCompare(b.domain)),
);

function toggle(domain: string) {
	// The keyboard goes with the choice, so the list is not left half covered.
	if (document.activeElement instanceof HTMLInputElement) {
		document.activeElement.blur();
	}
	if (domain === hiddenDomain) onClearExclusion();
	else onExclude(collectFeedLinkIdsByDomain(sources, domain));
}

let closing: ReturnType<typeof setTimeout> | undefined;
onDestroy(() => clearTimeout(closing));

// Safari iOS freezes the viewport if the sheet closes (offset → 0) while the keyboard is still animating away.
function setOpen(next: boolean) {
	if (closing && !next) return;
	clearTimeout(closing);
	closing = undefined;
	const field = document.activeElement;
	if (next || !(field instanceof HTMLInputElement)) {
		open = next;
		return;
	}
	field.readOnly = true;
	field.blur();
	// Close the sheet after the keyboard's dismiss animation (~350ms).
	closing = setTimeout(() => {
		closing = undefined;
		open = false;
	}, 350);
}

function show() {
	query = "";
	setOpen(true);
}
</script>

<Button variant="quiet" data-testid="feed-filter-open" onclick={show}>Filter</Button>

<Sheet.Root bind:open={() => open, setOpen}>
	<Sheet.Content side="bottom" class="flex h-dvh max-h-dvh flex-col gap-0 p-0" style={kb.style}>
		<div class="head">
			<Sheet.Title><span class="t-screen">Filter</span></Sheet.Title>
		</div>

		<div class="body" data-testid="mobile-feed-exclude-filter">
			<p class="t-section label">Show</p>
			<Segmented label="Show" options={SHOWN} value={unreadOnly} onchange={onUnreadChange} />

			<TextField
				label="Hide a source"
				class="find"
				bind:value={query}
				placeholder="Find a source"
				inputmode="search"
				enterkeyhint="search"
				data-testid="exclude-search-input"
			/>

			<ul class="sources">
				{#each domains as entry (entry.domain)}
					<li>
						<button
							type="button"
							aria-pressed={entry.domain === hiddenDomain}
							data-testid="exclude-source-item"
							onclick={() => toggle(entry.domain)}
						>
							<span class="t-ui domain">{entry.domain}</span>
							<span class="t-meta slate">
								{entry.domain === hiddenDomain ? "Hidden" : pluralize(entry.count, "feed")}
							</span>
						</button>
					</li>
				{:else}
					<li class="t-meta slate none">No matching sources.</li>
				{/each}
			</ul>
			<p class="t-meta slate">Hides the source here only. You stay subscribed.</p>
		</div>

		<div class="done">
			<Button class="w-full" onclick={() => setOpen(false)}>Show articles</Button>
		</div>
	</Sheet.Content>
</Sheet.Root>

<style>
	.head {
		padding: var(--space-5) var(--space-5) 0;
	}

	.body {
		flex: 1 1 0;
		min-height: 0;
		overflow-y: auto;
		padding: var(--space-5);
	}

	.label {
		margin-bottom: var(--space-2);
	}

	.body :global(.find) {
		margin-top: var(--space-7);
	}

	.sources {
		margin: var(--space-3) 0;
		border-top: var(--rule-head) solid var(--alt-charcoal);
	}

	.sources button {
		display: flex;
		width: 100%;
		min-height: var(--target);
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
		border-bottom: var(--rule-row) solid var(--surface-border);
		text-align: left;
	}

	.sources button[aria-pressed="true"],
	.sources button:active {
		background: var(--surface-2);
	}

	.domain {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.none {
		padding: var(--space-4) 0;
	}

	.done {
		padding: var(--space-3) var(--space-5);
	}
</style>
