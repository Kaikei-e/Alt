<script lang="ts">
import { tick } from "svelte";
import type { ArticleUrlBackfillResultData } from "#lib/connect/knowledge_home_admin.js";
import type { ActionFailure as Failure } from "#lib/hooks/actionFailure.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount } from "#lib/ui/format.js";
import ActionFailure from "./ActionFailure.svelte";
import ArmedConfirm from "./ArmedConfirm.svelte";

let {
	version,
	acting = false,
	running = null,
	failure = null,
	ondismiss,
	result = null,
	onBackfill,
	onFixLinks,
}: {
	/** The live projection version; without it there is nothing to backfill. */
	version: number | undefined;
	acting?: boolean;
	running?: string | null;
	failure?: Failure | null;
	ondismiss?: () => void;
	result?: ArticleUrlBackfillResultData | null;
	onBackfill: (version: number) => void;
	onFixLinks: () => void;
} = $props();

let asked = $state<{ version: number } | "links">();
let lastAsked: "links" | "start" = "start";
let startButton = $state<HTMLElement | null>(null);
let linksButton = $state<HTMLElement | null>(null);
let keepButton = $state<HTMLElement>();

async function answer() {
	const question = asked;
	asked = undefined;
	if (question === "links") onFixLinks();
	else if (question) onBackfill(question.version);
	await tick();
	(lastAsked === "links" ? linksButton : startButton)?.focus();
}
</script>

<ActionFailure
	{failure}
	{ondismiss}
	returnTo={() => {
		const used = failure?.kind === "links" ? linksButton : startButton;
		// While a question is open its buttons are gone; Keep it is the safe one there.
		return used?.isConnected ? used : keepButton?.querySelector<HTMLElement>(".a-btnrow button:last-child");
	}}
/>
{#if asked}
	<div bind:this={keepButton}>
	<ArmedConfirm
		disabled={acting}
		title={asked === "links" ? "Fix empty links?" : `Start a backfill of version ${asked.version}?`}
		text={asked === "links"
			? "It adds one correcting event to every article that has a web address. Articles already corrected are skipped. Events cannot be removed."
			: "It adds events for existing articles to the log. Events cannot be removed."}
		confirmLabel={asked === "links" ? "Add correcting events" : "Start the backfill"}
		returnTo={() => (lastAsked === "links" ? linksButton : startButton)}
		onconfirm={() => void answer()}
		oncancel={() => (asked = undefined)}
	/>
	</div>
{:else}
	<div class="acts">
		<Button
			variant="secondary"
			bind:element={startButton}
			busy={running === "backfill"}
			busyLabel="Starting…"
			aria-disabled={acting || !version || undefined}
			onclick={() => {
				if (acting || !version) return;
				lastAsked = "start";
				asked = { version };
			}}
		>
			Start backfill
		</Button>
		<Button
			variant="secondary"
			bind:element={linksButton}
			busy={running === "links"}
			busyLabel="Fixing…"
			aria-disabled={acting || undefined}
			data-testid="emit-article-url-backfill-button"
			onclick={() => {
				if (acting) return;
				lastAsked = "links";
				asked = "links";
			}}
		>
			Fix empty links
		</Button>
	</div>
{/if}
{#if result}
	<p class="t-ui num" role="status" data-testid="url-backfill-result-summary">
		URL backfill: {formatCount(result.eventsAppended)} appended /
		{formatCount(result.articlesScanned)} scanned
		{result.skippedBlockedScheme > 0 ? ` · ${formatCount(result.skippedBlockedScheme)} blocked-scheme` : ""}
		{result.moreRemaining ? " · more remaining" : ""}
	</p>
{/if}
<p class="t-meta slate">
	Fix empty links adds one correcting event to every article that has a web address.
</p>

<style>
	.acts {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
	}
	.acts > :global(*) {
		flex: 1 1 auto;
		white-space: nowrap;
	}
	@media (width >= 64rem) {
		.acts > :global(*) {
			flex: 0 0 auto;
		}
	}
</style>
