<script lang="ts">
import Button from "#lib/ui/Button.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
</script>

<div role="region" aria-label="Empty feed state">
	<StateBlock
		state="empty"
		title="No articles here."
		text="Articles from your feeds show up here. Add a feed to get more."
	>
		{#snippet actions()}
			<Button variant="secondary" href="/settings/feeds">Add a feed</Button>
		{/snippet}
	</StateBlock>
</div>
