<script lang="ts">
import { type ComponentProps, onMount } from "svelte";
import Confirm from "#lib/ui/Confirm.svelte";

let props: Omit<ComponentProps<typeof Confirm>, "busy"> = $props();

// Browsers count two clicks within 500 ms as a double click, whose second half can land here when this opens under the pointer.
let armed = $state(false);
onMount(() => {
	const timer = setTimeout(() => {
		armed = true;
	}, 500);
	return () => clearTimeout(timer);
});
</script>

<Confirm {...props} busy={!armed} />
