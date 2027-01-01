<script lang="ts">
import {
	type ArticleConnectionItem,
	ConnectionJudgment,
	judgeArticleConnection,
	listArticleConnections,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { isUuid, ReadingSurface } from "#lib/reading/reading-events.js";
import { formatDate, langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import Passage from "#lib/ui/Passage.svelte";
import Section from "#lib/ui/Section.svelte";
import { openReaderOverlay } from "./reader-overlay.svelte.js";

interface Props {
	articleId: string | null;
}

const { articleId }: Props = $props();

const validArticleId = $derived(isUuid(articleId) ? articleId : null);

let connections = $state<ArticleConnectionItem[]>([]);
let judgeError = $state<string | null>(null);
let pendingTarget = $state<string | null>(null);
let loadSeq = 0;

$effect(() => {
	const id = validArticleId;
	const seq = ++loadSeq;
	connections = [];
	judgeError = null;
	pendingTarget = null;
	if (!id) return;

	void Promise.resolve(listArticleConnections(getReadingTransport(), id))
		.then((list) => {
			if (seq !== loadSeq) return;
			connections = Array.isArray(list) ? list.slice(0, 3) : [];
		})
		.catch(() => {
			if (seq !== loadSeq) return;
			connections = [];
		});
});

function openTarget(item: ArticleConnectionItem) {
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: [
			{
				articleId: item.targetArticleId,
				url: item.url,
				title: item.title,
			},
		],
		currentIndex: 0,
	});
}

async function judge(
	item: ArticleConnectionItem,
	judgment: ConnectionJudgment,
) {
	const originArticleId = validArticleId;
	if (!originArticleId || pendingTarget || item.judgment === judgment) return;
	pendingTarget = item.targetArticleId;
	judgeError = null;
	try {
		await judgeArticleConnection(getReadingTransport(), {
			originArticleId,
			targetArticleId: item.targetArticleId,
			judgment,
		});
		if (originArticleId !== validArticleId) return;
		connections = connections.map((c) =>
			c.targetArticleId === item.targetArticleId ? { ...c, judgment } : c,
		);
	} catch {
		if (originArticleId !== validArticleId) return;
		judgeError = "Could not save your answer.";
	} finally {
		if (originArticleId === validArticleId) pendingTarget = null;
	}
}
</script>

{#if connections.length > 0}
	<Section title="Related reading" data-testid="article-end-connections">
		{#if judgeError}
			<Notice tone="bad">{judgeError}</Notice>
		{/if}
		<ul>
			{#each connections as item (item.targetArticleId)}
				{@const takeaway = item.takeaways[0]}
				{@const note = takeaway?.note.trim() ?? ""}
				{@const quote = takeaway?.excerpt.trim() ?? ""}
				{@const readDate = formatDate(item.readAt)}
				<li class="connection" data-testid="article-connection-row">
					<button type="button" class="t-row title" lang={langOf(item.title)} onclick={() => openTarget(item)}>
						{item.title}
					</button>
					{#if readDate}
						<p class="t-meta slate">read {readDate}</p>
					{/if}
					{#if note}
						<div class="past" data-testid="article-connection-note">
							<p class="t-meta yours">Your note</p>
							<p class="t-note" lang={langOf(note)}>{note}</p>
						</div>
					{:else if quote}
						<div class="past" data-testid="article-connection-note">
							<Passage text={quote} />
						</div>
					{/if}
					<p class="t-ui question">Is this connected?</p>
					<div
						class="a-seg a-seg--yours"
						role="group"
						aria-label={`Is "${item.title}" related to the article you just read?`}
					>
						<button
							type="button"
							aria-pressed={item.judgment === ConnectionJudgment.CONNECTED}
							aria-disabled={pendingTarget === item.targetArticleId}
							onclick={() => void judge(item, ConnectionJudgment.CONNECTED)}
						>
							Connected
						</button>
						<button
							type="button"
							aria-pressed={item.judgment === ConnectionJudgment.NOT_CONNECTED}
							aria-disabled={pendingTarget === item.targetArticleId}
							onclick={() => void judge(item, ConnectionJudgment.NOT_CONNECTED)}
						>
							Not connected
						</button>
					</div>
				</li>
			{/each}
		</ul>
	</Section>
{/if}

<style>
	.connection {
		padding: var(--space-3) 0 var(--space-4);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.connection:last-child {
		border-bottom: 0;
	}

	.title {
		display: block;
		min-height: var(--target-min);
		text-align: left;
	}

	.past,
	.question {
		margin-top: var(--space-2);
	}

	.question {
		margin-bottom: var(--space-2);
	}
</style>
