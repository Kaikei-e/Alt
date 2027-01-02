<script lang="ts">
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";

interface Props {
	message?: string;
	onRetry: () => void;
}

const { message = "Could not load more.", onRetry }: Props = $props();
</script>

<Notice tone="bad" class="my-4">
	{message}
	{#snippet action()}<Button variant="quiet" onclick={onRetry}>Retry</Button>{/snippet}
</Notice>
