<script lang="ts">
import { onMount, tick } from "svelte";
import { on } from "svelte/events";
import Button from "./Button.svelte";

interface Props {
	title: string;
	/** What is lost, as a number. */
	text?: string;
	/** What happens: `Delete report`, never `OK`. */
	confirmLabel: string;
	cancelLabel?: string;
	busy?: boolean;
	busyLabel?: string;
	/** The answer that cannot be undone has to wait. The way out does not. */
	held?: boolean;
	/** The button it took the place of, looked up once that is back. */
	returnTo: () => HTMLElement | null | undefined;
	onconfirm: () => void;
	oncancel: () => void;
}

const {
	title,
	text,
	confirmLabel,
	cancelLabel = "Keep it",
	busy = false,
	busyLabel,
	held = false,
	returnTo,
	onconfirm,
	oncancel,
}: Props = $props();

const id = $props.id();
let keep = $state<HTMLElement | null>(null);

// It takes the place of the button that was pressed, so the focus has to come along.
onMount(() => keep?.focus());

async function cancel() {
	if (busy) return;
	oncancel();
	await tick();
	returnTo()?.focus();
}

function cancelOnEscape(node: HTMLElement) {
	return on(node, "keydown", (event) => {
		if (event.key !== "Escape") return;
		event.stopPropagation();
		void cancel();
	});
}
</script>

<div
	class="a-confirm"
	role="group"
	aria-labelledby="{id}-title"
	aria-describedby={text ? `${id}-text` : undefined}
	{@attach cancelOnEscape}
>
	<p>
		<b id="{id}-title">{title}</b>
		{#if text}<span id="{id}-text">{text}</span>{/if}
	</p>
	<div class="a-btnrow">
		<Button
			variant="danger"
			{busy}
			{busyLabel}
			aria-disabled={busy || held || undefined}
			onclick={() => {
				if (!held) onconfirm();
			}}>{confirmLabel}</Button
		>
		<Button variant="secondary" bind:element={keep} aria-disabled={busy || undefined} onclick={cancel}>{cancelLabel}</Button>
	</div>
</div>
