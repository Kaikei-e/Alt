<script lang="ts">
import StateBlock from "#lib/ui/StateBlock.svelte";
</script>

<div role="region" aria-label="Empty viewed state" data-testid="viewed-empty-state">
	<StateBlock
		state="empty"
		title="Nothing viewed yet."
		text="Articles you read show up here."
	/>
</div>
