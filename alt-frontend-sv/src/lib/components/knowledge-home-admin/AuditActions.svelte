<script lang="ts">
import Button from "#lib/ui/Button.svelte";
import Section from "#lib/ui/Section.svelte";

interface Props {
	onRunAudit: (
		projectionName: string,
		projectionVersion: string,
		sampleSize: number,
	) => void;
	inFlight?: boolean;
}

let { onRunAudit, inFlight = false }: Props = $props();

let projectionName = $state("knowledge_home");
let projectionVersion = $state("1");
let sampleSize = $state(100);

const handleSubmit = () => {
	if (inFlight || !projectionName || !projectionVersion || sampleSize <= 0)
		return;
	onRunAudit(projectionName, projectionVersion, sampleSize);
};
</script>

<Section title="Projection audit" data-testid="audit-actions-panel" data-role="audit-actions">
	<p class="t-body slate">
		Samples items from the projection and checks them against the event log: item count, scores
		and empty summaries.
	</p>
	<div class="form">
		<div class="a-field">
			<label for="audit-projection-name">Projection name</label>
			<input id="audit-projection-name" class="a-input" bind:value={projectionName} />
		</div>
		<div class="a-field">
			<label for="audit-projection-version">Projection version</label>
			<input id="audit-projection-version" class="a-input" bind:value={projectionVersion} />
		</div>
		<div class="a-field">
			<label for="audit-sample-size">Sample size</label>
			<input id="audit-sample-size" class="a-input" type="number" min="1" max="1000" bind:value={sampleSize} />
		</div>
	</div>
	<Button variant="secondary" busy={inFlight} busyLabel="Running…" onclick={handleSubmit}>
		Run audit
	</Button>
</Section>

<style>
	.form {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-4);
		margin: var(--space-3) 0 var(--space-4);
	}
	@media (width >= 64rem) {
		.form {
			grid-template-columns: repeat(3, minmax(0, 1fr));
		}
	}
</style>
