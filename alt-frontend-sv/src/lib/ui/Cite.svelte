<script lang="ts">
interface Props {
	/** Counts from 1 on each screen, in the order of its `SourceList`. */
	n: number;
	idPrefix?: string;
	onclick?: (event: MouseEvent) => void;
}

const { n, idPrefix = "source", onclick }: Props = $props();
</script>

<a class="a-cite" href="#{idPrefix}-{n}" aria-label="Source {n}" {onclick}>{n}</a>
