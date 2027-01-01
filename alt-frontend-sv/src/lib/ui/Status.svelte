<script lang="ts">
import Mark, { type Tone } from "./Mark.svelte";

interface Props {
	tone: Tone;
	label: string;
}

const { tone, label }: Props = $props();
</script>

<span class="a-status is-{tone}"><Mark {tone} />{label}</span>
