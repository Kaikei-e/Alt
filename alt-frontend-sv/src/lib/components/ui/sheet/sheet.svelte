<script lang="ts">
import { Dialog as SheetPrimitive } from "bits-ui";
import { closeOnBack } from "#lib/panels/close-on-back.svelte.js";

let {
	open = $bindable(false),
	onOpenChange,
	...restProps
}: SheetPrimitive.RootProps = $props();

closeOnBack(
	() => open,
	() => {
		open = false;
		onOpenChange?.(false);
	},
);
</script>

<SheetPrimitive.Root bind:open {onOpenChange} {...restProps} />
