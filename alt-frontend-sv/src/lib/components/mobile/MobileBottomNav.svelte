<script lang="ts">
import { getActiveTabIndex, NAV_TABS } from "./bottom-nav";

let { pathname }: { pathname: string } = $props();

const activeIndex = $derived(getActiveTabIndex(pathname));
</script>

<nav aria-label="Main navigation" class="a-tabs bar">
	{#each NAV_TABS as tab, i}
		<a href={tab.href} aria-current={activeIndex === i ? "page" : undefined}>
			<tab.icon size={20} strokeWidth={1.8} aria-hidden="true" />
			{tab.label}
		</a>
	{/each}
</nav>

<style>
	.bar {
		position: fixed;
		right: 0;
		bottom: 0;
		left: 0;
		z-index: 50;
		padding-bottom: env(safe-area-inset-bottom, 0px);
	}

	/* Paper below the bar, for the strip iOS uncovers while it bounces. */
	.bar::after {
		content: "";
		position: absolute;
		inset: 100% 0 -50px;
		background: var(--surface-bg);
	}
</style>
