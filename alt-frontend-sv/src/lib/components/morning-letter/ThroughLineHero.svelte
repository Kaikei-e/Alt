<script lang="ts">
import { langOf } from "#lib/ui/format.js";

type Props = { throughLine: string };

let { throughLine }: Props = $props();
</script>

<h2 class="t-title" lang={langOf(throughLine)} tabindex="-1" data-role="through-line">{throughLine}</h2>
