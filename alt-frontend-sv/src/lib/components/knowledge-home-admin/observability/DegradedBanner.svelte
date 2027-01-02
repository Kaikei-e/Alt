<script lang="ts">
import Notice from "#lib/ui/Notice.svelte";

let {
	message = "Could not reach the observability source.",
	hint = "Showing the last snapshot we received. It is reconnecting in the background.",
	detail,
}: {
	message?: string;
	hint?: string;
	/** What the transport said, kept out of the sentence. */
	detail?: string;
} = $props();
</script>

<Notice tone="warn" aria-live="polite">
	{message}
	<span class="t-meta">{hint}</span>
	{#if detail}
		<details class="t-meta">
			<summary>Details</summary>
			{detail}
		</details>
	{/if}
</Notice>

<style>
	span,
	details {
		display: block;
		font-weight: 400;
	}
</style>
