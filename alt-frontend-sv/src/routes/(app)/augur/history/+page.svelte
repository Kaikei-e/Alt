<script lang="ts">
import { onMount } from "svelte";
import ConversationList from "#lib/components/desktop/augur/ConversationList.svelte";
import { useAugurHistory } from "#lib/hooks/useAugurHistory.svelte.js";
import { goto } from "$app/navigation";

const history = useAugurHistory({ pageSize: 20 });

// Nothing is known to be empty until it has been asked for.
let asked = $state(false);

onMount(() => {
	asked = true;
	void history.refresh();
});

async function handleDelete(id: string) {
	await history.remove(id);
}

function handleOpen(id: string) {
	void goto(`/augur/${id}`);
}

function handleStartNew() {
	void goto("/augur");
}

async function handleLoadMore() {
	await history.loadMore();
}
</script>

<svelte:head>
	<title>History - Alt</title>
</svelte:head>

<ConversationList
	conversations={history.conversations}
	isLoading={!asked || history.isLoading}
	errorMessage={history.errorMessage}
	hasMore={history.hasMore}
	onOpen={handleOpen}
	onDelete={handleDelete}
	onLoadMore={handleLoadMore}
	onRetry={history.refresh}
	onStartNew={handleStartNew}
/>
