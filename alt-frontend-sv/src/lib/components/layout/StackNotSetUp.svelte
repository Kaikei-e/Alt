<script lang="ts">
import { onMount } from "svelte";
import type { OptionalStack } from "#lib/config/optional-stacks.js";
import { listRevisitTakeaways } from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { formatRevisitCount } from "#lib/reading/curation-helpers.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import Button from "#lib/ui/Button.svelte";
import Section from "#lib/ui/Section.svelte";
import { refreshAll } from "$app/navigation";

interface Props {
	stack: OptionalStack;
	/** The screen's own name, such as `Themes`. */
	name?: string;
}

const { stack, name = "This feature" }: Props = $props();

const isPlural = $derived(name.endsWith("s"));

let checking = $state(false);
// The rows stand without their counts, so a failure here says nothing.
let takeaways = $state("Saved while reading");
const queued = $derived.by(() => {
	const count = readTodayQueue.items.length;
	if (count === 0) return "Articles to read";
	return `${count} ${count === 1 ? "article" : "articles"} to read`;
});

onMount(() => {
	void listRevisitTakeaways(getReadingTransport(), new Date())
		.then(({ totalCount, totalCountCapped }) => {
			if (totalCount === 0) return;
			takeaways = `${formatRevisitCount(totalCount, totalCountCapped)} saved while reading`;
		})
		.catch(() => {});
	void readTodayQueue.refresh().catch(() => {});
});

async function checkAgain() {
	checking = true;
	try {
		await refreshAll();
	} finally {
		checking = false;
	}
}
</script>

<div class="a-state" data-testid="stack-not-set-up">
	<p>
		<b>{name} {isPlural ? "are" : "is"} not set up on this server.</b>
		{isPlural ? "They run" : "It runs"} in the {stack} stack. Whoever runs the server can add it from the Alt directory:
	</p>
	<pre class="t-code command">./bin/altctl up {stack}</pre>
	<div class="a-state__acts">
		<Button variant="secondary" busy={checking} busyLabel="Checking…" onclick={checkAgain}>
			Check again
		</Button>
	</div>
</div>

<Section title="Meanwhile">
	<ArticleRow href="/knowledge/takeaways" title="Takeaways" source={takeaways} />
	<ArticleRow href="/today" title="Today" source={queued} />
</Section>

<style>
	.command {
		margin-top: var(--space-4);
		padding: var(--space-3);
		background: var(--surface-2);
		overflow-x: auto;
	}
</style>
