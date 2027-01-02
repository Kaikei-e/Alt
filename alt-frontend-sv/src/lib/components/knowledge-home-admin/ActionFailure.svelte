<script lang="ts">
import type { ActionFailure } from "#lib/hooks/actionFailure.js";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";

let {
	failure,
	ondismiss,
	returnTo,
}: {
	failure: ActionFailure | null;
	ondismiss?: () => void;
	/** Where the focus goes when no section heading encloses the notice. */
	returnTo?: () => HTMLElement | null | undefined;
} = $props();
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
					// The button goes with the notice, so the focus has to be put somewhere first.
					const heading = (event.currentTarget as HTMLElement).closest("section")?.querySelector("h2");
					(returnTo?.() ?? heading)?.focus();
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
