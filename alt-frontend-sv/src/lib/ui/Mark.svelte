<script lang="ts" module>
export type Tone = "ok" | "warn" | "bad" | "none";
</script>

<script lang="ts">
const { tone }: { tone: Tone } = $props();
</script>

<svg class="a-mark" aria-hidden="true" viewBox="0 0 10 10">
	{#if tone === "ok"}
		<circle cx="5" cy="5" r="5" />
	{:else if tone === "warn"}
		<path d="M5 0 10 10H0z" />
	{:else if tone === "bad"}
		<rect width="10" height="10" />
	{:else}
		<circle cx="5" cy="5" r="4" fill="none" stroke="currentColor" stroke-width="1.6" />
	{/if}
</svg>
