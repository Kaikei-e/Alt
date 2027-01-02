<script lang="ts">
import * as Dialog from "#lib/components/ui/dialog/index.js";
import { genreLabel } from "#lib/reading/recap-summary.js";
import { readRecapTopic } from "#lib/reading/recap-topic.js";
import { formatDate, langOf } from "#lib/ui/format.js";
import type { RecapModalData } from "./types";

interface Props {
	data: RecapModalData | null;
	open: boolean;
	onOpenChange: (value: boolean) => void;
}

let { data, open, onOpenChange }: Props = $props();

const topic = $derived(
	data
		? readRecapTopic({ summary: data.summary, bullets: data.bullets ?? [] })
		: null,
);
</script>

<Dialog.Root {open} {onOpenChange}>
	<Dialog.Content class="max-h-[80dvh] overflow-y-auto md:max-w-2xl" showCloseButton={true}>
		{#if data && topic}
			{@const genre = genreLabel(data.genre)}
			<Dialog.Header class="text-start">
				<Dialog.Title lang={langOf(topic.headline)}>
					{topic.headline ?? genre}
				</Dialog.Title>
				<Dialog.Description class="t-meta slate">
					{[topic.headline && genre, formatDate(data.executedAt), `${data.windowDays}-day`]
						.filter(Boolean)
						.join(" · ")}
				</Dialog.Description>
			</Dialog.Header>

			{#if topic.points.length > 0}
				<section>
					{#if data.bullets?.length}<h3 class="t-section">Key points</h3>{/if}
					<ul>
						{#each topic.points as point, i (i)}
							<li class="t-body" lang={langOf(point)}>{point}</li>
						{/each}
					</ul>
				</section>
			{/if}
			{#if data.topTerms.length > 0}
				<p class="t-meta slate">Keywords: {data.topTerms.join(", ")}</p>
			{/if}
			{#if data.tags && data.tags.length > 0}
				<p class="t-meta slate">Tags: {data.tags.join(", ")}</p>
			{/if}
		{/if}
	</Dialog.Content>
</Dialog.Root>

<style>
	li {
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}
</style>
