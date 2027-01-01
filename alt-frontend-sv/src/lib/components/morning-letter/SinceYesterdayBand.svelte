<script lang="ts">
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import { formatScreenDate } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import { civilDate } from "./morning-letter-document";

type Props = {
	targetDate: string;
	throughLine: string;
	onNavigate?: (targetDate: string) => void;
};

let { targetDate, throughLine, onNavigate }: Props = $props();

const day = $derived(
	formatScreenDate(civilDate(targetDate) ?? null) || targetDate,
);
</script>

<Section title="Since yesterday" data-role="since-yesterday">
	<ArticleRow
		title={throughLine || day}
		source={throughLine ? day : undefined}
		onclick={() => onNavigate?.(targetDate)}
	/>
</Section>
