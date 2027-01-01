<script module lang="ts">
// One question at a time: opening another withdraws the one before it.
let withdraw: (() => void) | undefined;
</script>

<script lang="ts">
import { type ComponentProps, onMount } from "svelte";
import Confirm from "#lib/ui/Confirm.svelte";

let {
	disabled = false,
	...props
}: Omit<ComponentProps<typeof Confirm>, "busy"> & {
	/** Something else is running. Only the confirming button is held back. */
	disabled?: boolean;
} = $props();

// Browsers count two clicks within 500 ms as a double click, whose second half can land here when this opens under the pointer.
let armed = $state(false);
onMount(() => {
	withdraw?.();
	const mine = () => props.oncancel();
	withdraw = mine;
	const timer = setTimeout(() => {
		armed = true;
	}, 500);
	return () => {
		clearTimeout(timer);
		if (withdraw === mine) withdraw = undefined;
	};
});
const ready = $derived(armed && !disabled);
</script>

<div
	{@attach (node) => {
		// Confirm has no way to hold back one button, so it is marked from here.
		const confirm = node.querySelector<HTMLElement>(".a-btn--danger");
		if (confirm) confirm.ariaDisabled = ready ? null : "true";
	}}
>
	<Confirm
		{...props}
		onconfirm={() => {
			if (ready) props.onconfirm();
		}}
	/>
</div>
