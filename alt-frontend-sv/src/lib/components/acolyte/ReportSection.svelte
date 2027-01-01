<script lang="ts">
import type { AcolyteSection } from "#lib/connect/acolyte.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import Passage from "#lib/ui/Passage.svelte";
import Section from "#lib/ui/Section.svelte";
import { parseMarkdown } from "#lib/utils/simpleMarkdown.js";
import { parseCitations } from "./acolyteCitations.js";
import {
	humanize,
	linkMarkers,
	type ReportSource,
	reportSources,
	splitFooter,
} from "./report-format.js";

interface Props {
	section: AcolyteSection;
	rerunning: boolean;
	/** Another run holds the report, so this one cannot be rewritten now. */
	locked: boolean;
	onrerun: (sectionKey: string) => void;
}

const { section, rerunning, locked, onrerun }: Props = $props();

const citations = $derived(parseCitations(section.citationsJson));
const text = $derived(splitFooter(section.body, citations));
const sources = $derived(reportSources(citations, text.publishers));
const html = $derived(
	linkMarkers(
		parseMarkdown(text.prose),
		new Map(sources.flatMap((s) => (s.shortId ? [[s.shortId, s.n]] : []))),
	),
);

// A hash in the address would give Back a step of its own.
function followCite(node: HTMLElement) {
	const follow = (event: MouseEvent) => {
		const cite = (event.target as Element).closest("a.a-cite");
		if (!cite) return;
		event.preventDefault();
		const id = cite.getAttribute("href")?.slice(1) ?? "";
		const source = document.getElementById(id);
		source?.scrollIntoView({ block: "center" });
		source?.focus({ preventScroll: true });
	};
	node.addEventListener("click", follow);
	return () => node.removeEventListener("click", follow);
}

// Over the report, so that Back returns to this section and this place.
function openArticle(event: MouseEvent, source: ReportSource) {
	if (event.metaKey || event.ctrlKey || event.shiftKey) return;
	if (!source.articleId) return;
	event.preventDefault();
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: [
			{
				articleId: source.articleId,
				url: source.original ?? "",
				title: source.title,
			},
		],
		currentIndex: 0,
	});
}
</script>

<Section title={humanize(section.sectionKey)}>
	{#if section.body}
		<div class="prose t-reading" lang={langOf(text.prose)} {@attach followCite}>
			{@html html}
		</div>
	{:else}
		<p class="t-body slate">This section has not been written yet.</p>
	{/if}
	<div class="a-acts">
		<Button
			variant="quiet"
			busy={rerunning}
			busyLabel="Rerunning…"
			disabled={locked && !rerunning}
			onclick={() => onrerun(section.sectionKey)}
		>
			Rerun this section
		</Button>
	</div>
</Section>

{#if sources.length > 0}
	<Section title="Sources">
		<ol class="a-src">
			{#each sources as source (source.n + source.title)}
				<li id="source-{source.n}" tabindex="-1">
					<span class="a-src__n">{source.n}</span>
					<div>
						{#if source.href}
							<a
								class="title t-row"
								lang={langOf(source.title)}
								href={source.href}
								onclick={(event) => openArticle(event, source)}
							>{source.title}</a>
						{:else}
							<p class="t-row" lang={langOf(source.title)}>{source.title}</p>
						{/if}
						{#if source.publisher || source.date}
							<p class="t-meta slate">{[source.publisher, source.date].filter(Boolean).join(" · ")}</p>
						{/if}
						{#each source.quotes as quote, i (i)}
							<Passage text={quote} />
						{/each}
						{#if source.original}
							<a class="original" href={source.original} target="_blank" rel="noopener noreferrer">Original</a>
						{/if}
					</div>
				</li>
			{/each}
		</ol>
	</Section>
{/if}

<style>
	.prose {
		margin-top: var(--space-2);
		overflow-wrap: anywhere;
	}

	.prose > :global(* + *) {
		margin-top: var(--space-3);
	}

	.prose :global(:is(ul, ol)) {
		padding-left: var(--space-5);
	}

	.prose :global(ul) {
		list-style: disc;
	}

	.prose :global(ol) {
		list-style: decimal;
	}

	.prose :global(:is(h1, h2, h3)) {
		font-size: var(--text-section);
		font-weight: 700;
	}

	/* Tall enough for a finger without opening the lines up. */
	.prose :global(a.a-cite) {
		display: inline-block;
		min-width: calc(var(--space-5) + var(--space-1));
		margin-block: calc(-1 * var(--space-4));
		padding-block: var(--space-4);
		text-align: center;
	}

	li > div {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.title,
	.original {
		display: flex;
		min-height: var(--target-min);
		align-items: center;
		text-underline-offset: 4px;
		text-decoration: underline;
		text-decoration-color: var(--surface-border);
	}

	.original {
		color: var(--alt-primary);
		font-size: var(--text-ui);
		font-weight: 600;
		text-decoration-color: currentColor;
	}
</style>
