<script lang="ts" generics="T extends string | number | boolean">
interface Props {
	label: string;
	options: readonly { value: T; label: string }[];
	value: T | undefined;
	/** The choice is the reader's own judgement, not a way of looking at the screen. */
	yours?: boolean;
	disabled?: boolean;
	onchange?: (value: T) => void;
}

const {
	label,
	options,
	value,
	yours = false,
	disabled = false,
	onchange,
}: Props = $props();
</script>

<div role="group" aria-label={label} class={["a-seg", yours && "a-seg--yours"]}>
	{#each options as option (option.value)}
		<button
			type="button"
			{disabled}
			aria-pressed={option.value === value}
			onclick={() => onchange?.(option.value)}
		>{option.label}</button>
	{/each}
</div>
