<script lang="ts">
import type { Snippet } from "svelte";
import type { HTMLAttributes } from "svelte/elements";
import Mark, { type Tone } from "./Mark.svelte";

type Props = HTMLAttributes<HTMLDivElement> & {
	/** `bad` stays until it is put right, `warn` names what is missing and what is complete. */
	tone: Tone;
	action?: Snippet;
	children: Snippet;
};

const { tone, action, children, class: className, ...rest }: Props = $props();
</script>

<div
	class={["a-notice", `is-${tone}`, className]}
	role={tone === "bad" ? "alert" : "status"}
	{...rest}
>
	<p class="a-notice__text"><Mark {tone} /><span>{@render children()}</span></p>
	{@render action?.()}
</div>
