<script lang="ts">
import { tick, untrack } from "svelte";
// Desktop
import DesktopChat from "#lib/components/desktop/morning-letter/MorningLetterChat.svelte";
// Mobile
import MobileChat from "#lib/components/mobile/morning-letter/MorningLetterChat.svelte";
// Shared components
import MorningLetterDocumentCore from "#lib/components/morning-letter/MorningLetterDocumentCore.svelte";
import MorningLetterEmpty from "#lib/components/morning-letter/MorningLetterEmpty.svelte";
import {
	civilDate,
	deriveWithinHours,
} from "#lib/components/morning-letter/morning-letter-document.js";
import { useMorningLetter } from "#lib/hooks/useMorningLetter.svelte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import { formatScreenDate } from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const ml = useMorningLetter();

// Moving to another edition keeps this component mounted, so follow what the route loads
$effect.pre(() => {
	const { letter, requestedDate, error } = page.data;
	untrack(() => {
		// A letter generated here is on screen before the route loads its date
		if (requestedDate && requestedDate === ml.letter?.targetDate) return;
		ml.showEdition(letter ?? null, Boolean(error));
	});
});

const targetDate = $derived(
	ml.letter?.targetDate ?? page.data.requestedDate ?? undefined,
);
const withinHours = $derived(deriveWithinHours(targetDate));
const day = $derived(
	formatScreenDate(civilDate(targetDate) ?? null) || undefined,
);

const canAsk = $derived(!page.data.absentStacks?.includes("rag"));

let root: HTMLElement;

// The button that was pressed is gone once the letter shows.
async function focusHeading() {
	await tick();
	const heading = root.querySelector<HTMLElement>("h1");
	if (heading) heading.tabIndex = -1;
	heading?.focus();
}

async function loadRequestedLetter() {
	const { requestedDate } = page.data;
	await (requestedDate ? ml.fetchByDate(requestedDate) : ml.fetchLetter());
	if (!ml.error) await focusHeading();
}

async function handleRegenerate() {
	const result = await ml.regenerate();
	if (result.regenerated && ml.letter?.targetDate) {
		await goto(
			`/recap/morning-letter?date=${encodeURIComponent(ml.letter.targetDate)}`,
			{ replace: true, reset: false, refreshAll: false },
		);
		await focusHeading();
	}
}

function handlePreviousLetterSelected(targetDate: string) {
	void goto(`/recap/morning-letter?date=${encodeURIComponent(targetDate)}`, {
		reset: true,
	});
}
</script>

<svelte:head>
	<title>Morning Letter - Alt</title>
</svelte:head>

<div bind:this={root} class="a-page" data-role="morning-letter-page">
	<ScreenHeader title="Morning Letter" summary={day} />

	<div class="column">
		{#if ml.letterLoading}
			<StateBlock state="loading" label="Loading the letter" />
		{:else if ml.error}
			<StateBlock
				state="error"
				title="Could not load the Morning Letter."
				onretry={() => void loadRequestedLetter()}
			/>
		{:else if !ml.letter}
			<MorningLetterEmpty
				requestedDate={page.data.requestedDate}
				onRegenerate={handleRegenerate}
				regenerating={ml.regenerating}
				regenerateDisabledReason={ml.regenerateError ?? ml.regenerateCooldownMsg}
			/>
		{:else}
			<MorningLetterDocumentCore
				letter={ml.letter}
				sources={ml.sources}
				sourcesLoading={ml.sourcesLoading}
				sourcesError={ml.sourcesError}
				onRetrySources={ml.retrySources}
				enrichments={ml.enrichments}
				enrichmentsLoading={ml.enrichmentsLoading}
				enrichmentsError={ml.enrichmentsError}
				onRetryEnrichments={ml.retryEnrichments}
				onPreviousLetterSelected={handlePreviousLetterSelected}
			/>
		{/if}

		{#if canAsk}
			{#if isDesktop()}
				<DesktopChat {withinHours} {targetDate} />
			{:else}
				<MobileChat {withinHours} {targetDate} />
			{/if}
		{/if}
	</div>
</div>

<style>
	.column {
		max-width: var(--measure);
	}
</style>
