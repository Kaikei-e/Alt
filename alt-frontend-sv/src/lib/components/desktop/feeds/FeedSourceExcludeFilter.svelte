<script lang="ts">
import X from "@lucide/svelte/icons/x";
import type { ConnectFeedSource } from "#lib/connect/feeds.js";
import Button from "#lib/ui/Button.svelte";
import { pluralize } from "#lib/ui/format.js";
import {
	collectFeedLinkIdsByDomain,
	extractDomain,
	getEffectiveDomain,
	groupSourcesByDomain,
} from "#lib/utils/feed-source-filter.js";

interface Props {
	sources: ConnectFeedSource[];
	excludedFeedLinkIds: string[];
	onExclude: (feedLinkIds: string[]) => void;
	onClearExclusion: () => void;
}

let { sources, excludedFeedLinkIds, onExclude, onClearExclusion }: Props =
	$props();

let query = $state("");
let isOpen = $state(false);
let highlightedIndex = $state(-1);
let inputEl = $state<HTMLInputElement | null>(null);

// Find the domain being excluded (use first excluded source to determine domain)
const excludedDomain = $derived.by(() => {
	if (excludedFeedLinkIds.length === 0) return null;
	const source = sources.find((s) => excludedFeedLinkIds.includes(s.id));
	return source ? getEffectiveDomain(source.url) : null;
});

// Group sources by domain for the dropdown
const domainEntries = $derived.by(() => {
	const grouped = groupSourcesByDomain(sources);
	return [...grouped.entries()]
		.flatMap(([domain, items]) => {
			const first = items[0];
			return first
				? [{ domain, displayUrl: first.url, count: items.length }]
				: [];
		})
		.sort((a, b) => a.domain.localeCompare(b.domain));
});

const filteredDomains = $derived(
	query.trim() === ""
		? []
		: domainEntries
				.filter((e) => e.domain.toLowerCase().includes(query.toLowerCase()))
				.slice(0, 10),
);

function handleSelect(domain: string) {
	const ids = collectFeedLinkIdsByDomain(sources, domain);
	onExclude(ids);
	query = "";
	isOpen = false;
	highlightedIndex = -1;
}

function handleClear() {
	onClearExclusion();
}

function handleKeydown(e: KeyboardEvent) {
	if (e.key === "ArrowDown") {
		e.preventDefault();
		if (!isOpen && query.trim().length > 0) {
			isOpen = true;
		}
		highlightedIndex = Math.min(
			highlightedIndex + 1,
			filteredDomains.length - 1,
		);
	} else if (e.key === "ArrowUp") {
		e.preventDefault();
		highlightedIndex = Math.max(highlightedIndex - 1, 0);
	} else if (e.key === "Enter" && highlightedIndex >= 0) {
		e.preventDefault();
		const selected = filteredDomains[highlightedIndex];
		if (selected) {
			handleSelect(selected.domain);
		}
	} else if (e.key === "Escape") {
		isOpen = false;
		highlightedIndex = -1;
	}
}

function handleInput() {
	isOpen = query.trim().length > 0;
	highlightedIndex = -1;
}

function handleBlur() {
	// Delay to allow click on dropdown item to register
	setTimeout(() => {
		isOpen = false;
		highlightedIndex = -1;
	}, 150);
}

const listboxId = "exclude-source-listbox";
</script>

{#if excludedDomain}
	<Button variant="secondary" onclick={handleClear} aria-label="Stop hiding {excludedDomain}">
		<span class="chip">{excludedDomain}</span>
		<X size={20} strokeWidth={1.8} />
	</Button>
{:else}
	<!-- Autocomplete input -->
	<div class="combo">
		<input
			bind:this={inputEl}
			type="text"
			bind:value={query}
			oninput={handleInput}
			onkeydown={handleKeydown}
			onblur={handleBlur}
			onfocus={handleInput}
			placeholder="Hide a source"
			aria-label="Hide a source"
			class="a-input"
			role="combobox"
			aria-expanded={isOpen && filteredDomains.length > 0}
			aria-controls={listboxId}
			aria-activedescendant={highlightedIndex >= 0 ? `exclude-option-${highlightedIndex}` : undefined}
			autocomplete="off"
		/>

		{#if isOpen && filteredDomains.length > 0}
			<ul id={listboxId} role="listbox" class="menu">
				{#each filteredDomains as entry, index (entry.domain)}
					<li
						id="exclude-option-{index}"
						role="option"
						aria-selected={highlightedIndex === index}
						class="t-ui option"
						onmousedown={() => handleSelect(entry.domain)}
						onmouseenter={() => (highlightedIndex = index)}
					>
						{entry.domain}{entry.count > 1 ? ` (${pluralize(entry.count, "feed")})` : ""}
					</li>
				{/each}
			</ul>
		{:else if isOpen && query.trim().length > 0 && filteredDomains.length === 0}
			<p class="menu t-meta slate none">No matching sources.</p>
		{/if}
	</div>
{/if}

<style>
	.combo {
		position: relative;
		width: 100%;
	}

	.chip {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.menu {
		position: absolute;
		top: 100%;
		right: 0;
		z-index: 50;
		width: max(100%, 18rem);
		max-height: 15rem;
		overflow-y: auto;
		border: var(--rule-control) solid var(--alt-charcoal);
		background: var(--surface-bg);
	}

	.option {
		min-height: var(--target-wide);
		padding: var(--space-2) var(--space-3);
		cursor: pointer;
		overflow-wrap: anywhere;
	}

	.option[aria-selected="true"] {
		background: var(--surface-2);
	}

	.none {
		padding: var(--space-3);
	}
</style>
