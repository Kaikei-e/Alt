<script lang="ts">
import { langOf } from "./format";

interface Source {
	title: string;
	/** The feed, and when you read it or `not read yet`. */
	detail?: string;
	href?: string;
}

interface Props {
	sources: readonly Source[];
	/** Tells two lists on one screen apart. `Cite` takes the same one. */
	idPrefix?: string;
	/** Opens a source that has no address, by its place in `sources`. */
	onopen?: (index: number) => void;
}

const { sources, idPrefix = "source", onopen }: Props = $props();

const isOutside = (href: string) => /^https?:/.test(href);
</script>

<ol class="a-src">
	{#each sources as source, i}
		<li id="{idPrefix}-{i + 1}">
			<span class="a-src__n">{i + 1}</span>
			<div>
				{#if source.href}
					<a
						class="a-src__open t-row"
						lang={langOf(source.title)}
						href={source.href}
						target={isOutside(source.href) ? "_blank" : undefined}
						rel={isOutside(source.href) ? "noopener noreferrer" : undefined}
					>{source.title}</a>
				{:else if onopen}
					<button
						type="button"
						class="a-src__open t-row"
						lang={langOf(source.title)}
						onclick={() => onopen(i)}
					>{source.title}</button>
				{:else}
					<p class="t-row" lang={langOf(source.title)}>{source.title}</p>
				{/if}
				{#if source.detail}<p class="t-meta slate" lang={langOf(source.detail)}>{source.detail}</p>{/if}
			</div>
		</li>
	{/each}
</ol>
