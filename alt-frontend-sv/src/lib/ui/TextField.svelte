<script lang="ts">
import type {
	HTMLInputAttributes,
	HTMLTextareaAttributes,
} from "svelte/elements";
import Mark from "./Mark.svelte";

type Props = Omit<HTMLInputAttributes & HTMLTextareaAttributes, "value"> & {
	label: string;
	value?: string;
	hint?: string;
	/** What to do about it, not what went wrong. */
	error?: string;
	multiline?: boolean;
	/** For a lone field whose name the screen's heading already shows. */
	hideLabel?: boolean;
	element?: HTMLInputElement | HTMLTextAreaElement | null;
};

let {
	label,
	value = $bindable(""),
	hint,
	error,
	multiline = false,
	hideLabel = false,
	element = $bindable(null),
	id,
	class: className,
	...rest
}: Props = $props();

const uid = $props.id();
const fieldId = $derived(id ?? uid);
const described = $derived(
	[hint && `${uid}-hint`, error && `${uid}-error`].filter(Boolean).join(" ") ||
		undefined,
);
</script>

<div class={["a-field", className]}>
	<label for={fieldId} class={{ "sr-only": hideLabel }}>{label}</label>
	{#if hint}<p class="t-meta slate" id="{uid}-hint">{hint}</p>{/if}
	{#if multiline}
		<textarea
			bind:this={element}
			bind:value
			id={fieldId}
			class="a-input"
			aria-invalid={error ? true : undefined}
			aria-describedby={described}
			{...rest}
		></textarea>
	{:else}
		<input
			bind:this={element}
			bind:value
			id={fieldId}
			class="a-input"
			aria-invalid={error ? true : undefined}
			aria-describedby={described}
			{...rest}
		/>
	{/if}
	{#if error}<p class="a-field__err" id="{uid}-error"><Mark tone="bad" />{error}</p>{/if}
</div>
