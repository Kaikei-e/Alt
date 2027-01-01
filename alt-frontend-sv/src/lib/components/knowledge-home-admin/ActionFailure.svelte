<script lang="ts">
import type { ActionFailure } from "#lib/hooks/actionFailure.js";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";

let {
	failure,
	ondismiss,
}: { failure: ActionFailure | null; ondismiss?: () => void } = $props();
</script>

{#if failure}
	<Notice tone="bad" data-role="action-error">
		Could not {failure.what}.
		<details>
			<summary>Details</summary>
			{failure.reason}
		</details>
		{#snippet action()}
			<Button
				variant="quiet"
				onclick={(event) => {
					// The button goes with the notice; the section's heading takes the focus.
					(event.currentTarget as HTMLElement).closest("section")?.querySelector("h2")?.focus();
					ondismiss?.();
				}}
			>
				Dismiss
			</Button>
		{/snippet}
	</Notice>
{/if}

<style>
	details {
		font-weight: 400;
	}
</style>
