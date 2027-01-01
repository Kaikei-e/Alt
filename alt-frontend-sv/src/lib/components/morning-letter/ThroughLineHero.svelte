<script lang="ts">
import { langOf } from "#lib/ui/format.js";
import { stripMarkers } from "./morning-letter-document";

type Props = { throughLine: string };

let { throughLine }: Props = $props();
</script>

<h2 class="t-title" lang={langOf(throughLine)} tabindex="-1" data-role="through-line">{stripMarkers(throughLine)}</h2>
