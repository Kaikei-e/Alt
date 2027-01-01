<script lang="ts">
import XIcon from "@lucide/svelte/icons/x";
import { Dialog as DialogPrimitive } from "bits-ui";
import type { ComponentProps, Snippet } from "svelte";
import { cn, type WithoutChildrenOrChild } from "#lib/utils.js";
import DialogPortal from "./dialog-portal.svelte";
import * as Dialog from "./index.js";

let {
	ref = $bindable(null),
	class: className,
	portalProps,
	children,
	showCloseButton = true,
	...restProps
}: WithoutChildrenOrChild<DialogPrimitive.ContentProps> & {
	portalProps?: WithoutChildrenOrChild<ComponentProps<typeof DialogPortal>>;
	children: Snippet;
	showCloseButton?: boolean;
} = $props();
</script>

<DialogPortal {...portalProps}>
	<Dialog.Overlay />
	<DialogPrimitive.Content
		bind:ref
		data-slot="dialog-content"
		class={cn(
			"data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 fixed start-[50%] top-[50%] z-50 grid w-full max-w-[calc(100%-2.5rem)] translate-x-[-50%] translate-y-[-50%] gap-4 border border-alt-charcoal bg-surface-bg p-5 duration-200 md:max-w-lg",
			className
		)}
		{...restProps}
	>
		{@render children?.()}
		{#if showCloseButton}
			<DialogPrimitive.Close
				class="absolute end-2 top-2 flex size-11 items-center justify-center hover:bg-surface-2"
			>
				<XIcon size={20} strokeWidth={1.8} />
				<span class="sr-only">Close</span>
			</DialogPrimitive.Close>
		{/if}
	</DialogPrimitive.Content>
</DialogPortal>
