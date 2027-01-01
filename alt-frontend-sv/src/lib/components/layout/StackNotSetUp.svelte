<script lang="ts">
import type { OptionalStack } from "#lib/config/optional-stacks.js";
import Button from "#lib/ui/Button.svelte";
import { refreshAll } from "$app/navigation";

interface Props {
	stack: OptionalStack;
}

const { stack }: Props = $props();

let checking = $state(false);

async function checkAgain() {
	checking = true;
	try {
		await refreshAll();
	} finally {
		checking = false;
	}
}
</script>

<div class="a-state" data-testid="stack-not-set-up">
	<p>
		<b>This feature is not set up on this server.</b> It runs in the {stack}
		stack. Whoever runs the server can add it from the Alt directory:
	</p>
	<pre class="t-code command">./bin/altctl up {stack}</pre>
	<div class="a-state__acts">
		<Button variant="secondary" busy={checking} busyLabel="Checking…" onclick={checkAgain}>
			Check again
		</Button>
	</div>
</div>

<style>
	.command {
		margin-top: var(--space-4);
		padding: var(--space-3);
		background: var(--surface-2);
		overflow-x: auto;
	}
</style>
