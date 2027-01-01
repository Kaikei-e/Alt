<script lang="ts">
import type { ThemeVersionItem } from "#lib/connect/reading.js";
import { formatArticles, formatDate } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

interface Props {
	versions: readonly ThemeVersionItem[];
	current: number;
	/** The address of the latest version; older ones add `?version=`. */
	href: string;
}

const { versions, current, href }: Props = $props();
</script>

<Section title="Versions" data-testid="theme-section-versions">
	<ul>
		{#each versions as version (version.version)}
			{@const detail = [
				formatDate(version.createdAt),
				formatArticles(version.articleCount),
			]
				.filter(Boolean)
				.join(" · ")}
			<li>
				{#if version.version === current}
					<div class="row" aria-current="true">
						<span class="t-ui">Version {version.version}, this one</span><span class="t-meta slate">{detail}</span>
					</div>
				{:else}
					<a class="row" href="{href}?version={version.version}">
						<span class="t-ui">Version {version.version}</span><span class="t-meta slate">{detail}</span>
					</a>
				{/if}
			</li>
		{/each}
	</ul>
</Section>

<style>
	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0 var(--space-3);
		min-height: var(--target-min);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	a.row .t-ui {
		color: var(--alt-primary);
		text-decoration: underline;
		text-underline-offset: 4px;
	}
</style>
