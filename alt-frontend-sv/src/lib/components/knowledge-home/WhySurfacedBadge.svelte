<script lang="ts">
import type { WhyReasonData } from "#lib/connect/knowledge_home.js";
import { resolveWhyReason } from "./why-reason-map";

interface Props {
	reason: WhyReasonData;
}

const { reason }: Props = $props();

const display = $derived(resolveWhyReason(reason.code, reason.tag));
</script>

<span class="t-meta slate">{display.label}</span>
