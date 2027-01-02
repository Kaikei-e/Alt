<script lang="ts">
import type { Snippet } from "svelte";
import Button from "./Button.svelte";

type Props = { testId?: string } & (
	| {
			state: "loading";
			/** What is being loaded: `Loading your library`. */
			label: string;
	  }
	| {
			state: "empty";
			/** A sentence, with its full stop. */
			title: string;
			/** What belongs here and how it gets here. */
			text?: string;
			/** Up to two ways onward. */
			actions?: Snippet;
	  }
	| {
			state: "error";
			/** `Could not …` */
			title: string;
			/** What is not lost. */
			text?: string;
			onretry?: () => void;
			/** While it tries again: the button and the focus stay. */
			busy?: boolean;
			actions?: Snippet;
	  }
);

const props: Props = $props();
</script>

{#if props.state === "loading"}
	<div class="a-state" data-testid={props.testId}>
		<p class="a-wait" role="status"><i></i><span>{props.label}…</span></p>
	</div>
{:else}
	<div
		class="a-state"
		role={props.state === "error" ? "alert" : undefined}
		data-testid={props.testId}
	>
		<p><b>{props.title}</b>{#if props.text}{" "}{props.text}{/if}</p>
		{#if props.state === "error" && props.onretry}
			<div class="a-state__acts">
				<Button
					variant="secondary"
					busy={props.busy}
					busyLabel="Trying again…"
					onclick={props.onretry}>Retry</Button
				>
			</div>
		{/if}
		{#if props.actions}<div class="a-state__acts">{@render props.actions()}</div>{/if}
	</div>
{/if}
