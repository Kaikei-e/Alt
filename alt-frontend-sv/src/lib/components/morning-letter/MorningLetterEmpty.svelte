<script lang="ts">
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatScreenDate } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { civilDate } from "./morning-letter-document";

type Props = {
	requestedDate?: string | null;
	onRegenerate?: () => void;
	regenerating?: boolean;
	regenerateDisabledReason?: string | null;
};

let {
	requestedDate,
	onRegenerate,
	regenerating = false,
	regenerateDisabledReason = null,
}: Props = $props();

const title = $derived(
	requestedDate
		? `No edition for ${formatScreenDate(civilDate(requestedDate) ?? null) || requestedDate}.`
		: "Today's letter is not written yet.",
);
</script>

<div data-role="empty-state">
	<StateBlock state="empty" {title}>
		{#snippet actions()}
			{#if onRegenerate}
				<Button busy={regenerating} busyLabel="Writing" data-role="regenerate-cta" onclick={onRegenerate}>
					{requestedDate ? "Write today's letter" : "Write it now"}
				</Button>
			{/if}
		{/snippet}
	</StateBlock>
	{#if regenerateDisabledReason}
		<p class="t-meta slate" role="alert">{regenerateDisabledReason}</p>
	{/if}

	{#if !requestedDate}
		<Section title="While you wait">
			<ArticleRow title="Today" href="/today" />
			<ArticleRow title="3-Day Recap" href="/recap" />
		</Section>
	{/if}
</div>
