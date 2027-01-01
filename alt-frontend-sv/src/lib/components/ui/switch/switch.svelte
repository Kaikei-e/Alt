<script lang="ts">
import type { HTMLButtonAttributes } from "svelte/elements";

type Props = Omit<HTMLButtonAttributes, "onchange"> & {
	checked: boolean;
	label: string;
	busy?: boolean;
	onchange?: (next: boolean) => void;
};

let {
	checked,
	label,
	busy = false,
	disabled = false,
	onchange,
	...restProps
}: Props = $props();

function toggle() {
	if (disabled || busy) return;
	onchange?.(!checked);
}
</script>

<button
	type="button"
	role="switch"
	aria-checked={checked}
	aria-label={label}
	aria-busy={busy}
	{disabled}
	onclick={toggle}
	class="a-switch"
	{...restProps}
>
	<i></i>
</button>
