<script lang="ts">
import {
	type ArticleConnectionItem,
	ConnectionJudgment,
	judgeArticleConnection,
	listArticleConnections,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { formatReadDate } from "#lib/reading/curation-helpers.js";
import { isUuid, ReadingSurface } from "#lib/reading/reading-events.js";
import { openReaderOverlay } from "./reader-overlay.svelte.js";

interface Props {
	articleId: string | null;
}

const { articleId }: Props = $props();

const uid = $props.id();
const headingId = `${uid}-heading`;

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
	<section
		class="connections"
		aria-labelledby={headingId}
		data-testid="article-end-connections"
	>
		<h2 id={headingId} class="connections-heading">
			Related reading
		</h2>
		{#if judgeError}
			<p class="connections-error" role="alert">{judgeError}</p>
		{/if}
		<ul class="connection-list">
			{#each connections as item (item.targetArticleId)}
				{@const takeaway = item.takeaways[0]}
				{@const body = takeaway ? takeaway.note.trim() || takeaway.excerpt.trim() : ""}
				{@const readDate = formatReadDate(item.readAt)}
				<li class="connection-row" data-testid="article-connection-row">
					<button type="button" class="connection-title" onclick={() => openTarget(item)}>
						{item.title}
					</button>
					{#if readDate}
						<span class="connection-date">{readDate}</span>
					{/if}
					{#if body}
						<p class="connection-note" data-testid="article-connection-note">{body}</p>
					{/if}
					<div
						class="judge-row"
						role="group"
						aria-label={`Is "${item.title}" related to the article you just read?`}
					>
						<span class="judge-question">Related?</span>
						<button
							type="button"
							class="judge-action"
							aria-pressed={item.judgment === ConnectionJudgment.CONNECTED}
							aria-disabled={pendingTarget === item.targetArticleId}
							onclick={() => void judge(item, ConnectionJudgment.CONNECTED)}
						>
							Connected
						</button>
						<button
							type="button"
							class="judge-action"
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
	</section>
{/if}

<style>
	.connections {
		margin-top: 1.5rem;
		padding-top: 1rem;
		border-top: 1px solid var(--surface-border, #c8c8c8);
		font-family: var(--font-body);
		color: var(--alt-charcoal, #1a1a1a);
	}

	.connections-heading {
		margin: 0;
		font-family: var(--font-body);
		font-size: 0.78rem;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
	}

	.connections-error {
		margin: 0.5rem 0 0;
		font-size: 0.82rem;
		color: var(--alt-error, #8c1d1d);
	}

	.connection-list {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.connection-row {
		display: flex;
		flex-direction: column;
		gap: 0.3rem;
		padding: 0.75rem 0;
		border-bottom: 1px solid var(--surface-border, #c8c8c8);
	}

	.connection-title {
		align-self: flex-start;
		min-height: 44px;
		padding: 0;
		border: none;
		background: transparent;
		text-align: left;
		font-family: var(--font-display);
		font-size: 1rem;
		font-weight: 600;
		line-height: 1.3;
		color: var(--alt-primary, #2f4f4f);
		overflow-wrap: anywhere;
		cursor: pointer;
		touch-action: manipulation;
	}

	.connection-date {
		font-family: var(--font-mono);
		font-size: 0.68rem;
		color: var(--alt-slate, #666666);
	}

	.connection-note {
		margin: 0;
		font-size: 0.88rem;
		line-height: 1.5;
		color: var(--alt-slate, #666666);
		overflow-wrap: anywhere;
	}

	.judge-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.25rem 0.75rem;
	}

	.judge-question {
		font-size: 0.82rem;
		color: var(--alt-slate, #666666);
	}

	.judge-action {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		padding: 0 0.2rem;
		border: none;
		background: transparent;
		font-family: var(--font-mono);
		font-size: 0.72rem;
		color: var(--alt-slate, #666666);
		text-decoration: underline;
		text-underline-offset: 0.2em;
		cursor: pointer;
		touch-action: manipulation;
	}

	.judge-action[aria-pressed="true"] {
		color: var(--alt-charcoal, #1a1a1a);
		font-weight: 600;
		text-decoration: none;
	}

	.judge-action[aria-disabled="true"] {
		opacity: 0.6;
		cursor: default;
	}
</style>
