<script lang="ts">
import { tick } from "svelte";
import { resolveTakeawayQuestion } from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { MAX_CURATION_TEXT_LENGTH } from "#lib/reading/curation-helpers.js";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import TextField from "#lib/ui/TextField.svelte";

type Props = { annotationId: string; onresolved: () => void };

const { annotationId, onresolved }: Props = $props();

// Save opens where "Resolve question" was pressed, and nothing takes a resolution back.
const moved = createPressHold();

let writing = $state(false);
let note = $state("");
let saving = $state(false);
let failed = $state(false);
let fieldEl = $state<HTMLInputElement | HTMLTextAreaElement | null>(null);
let openEl = $state<HTMLElement | null>(null);

// The key Today uses, so a note begun there is found here.
keepDraft(
	() => (writing ? `resolve:${annotationId}` : null),
	() => note,
	(text) => {
		note = text;
	},
);

async function start() {
	moved.start();
	writing = true;
	await tick();
	fieldEl?.focus();
	// The form opens at the foot of the thread, where its buttons would be cut off.
	fieldEl?.form?.scrollIntoView({ block: "nearest" });
}

async function cancel() {
	dropDraft(`resolve:${annotationId}`);
	writing = false;
	note = "";
	failed = false;
	await tick();
	openEl?.focus();
}

async function submit(event: SubmitEvent) {
	event.preventDefault();
	if (saving || moved.held()) return;
	saving = true;
	failed = false;
	try {
		await resolveTakeawayQuestion(
			getReadingTransport(),
			annotationId,
			note.trim(),
		);
		dropDraft(`resolve:${annotationId}`);
		onresolved();
	} catch {
		failed = true;
	} finally {
		saving = false;
	}
}
</script>

{#if writing}
	<form onsubmit={submit}>
		{#if failed}
			<Notice tone="bad">Could not resolve the question. Your note is still here.</Notice>
		{/if}
		<TextField
			label="Resolution note"
			placeholder="How was it answered?"
			maxlength={MAX_CURATION_TEXT_LENGTH}
			bind:value={note}
			bind:element={fieldEl}
		/>
		<div class="a-acts">
			<Button variant="secondary" type="submit" busy={saving}>Save</Button>
			<Button variant="quiet" onclick={() => void cancel()}>Cancel</Button>
		</div>
	</form>
{:else}
	<Button variant="quiet" bind:element={openEl} onclick={() => void start()}>
		Resolve question
	</Button>
{/if}

<style>
	form {
		display: grid;
		flex-basis: 100%;
		gap: var(--space-2);
	}
</style>
