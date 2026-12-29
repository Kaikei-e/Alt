<script lang="ts">
import type { OptionalStack } from "#lib/config/optional-stacks.js";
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

<div class="not-set-up" data-testid="stack-not-set-up">
	<p>
		This feature is not set up on this server. It runs in the
		<code>{stack}</code> stack. Whoever runs the server can add it from the Alt
		directory:
	</p>
	<pre><code>./bin/altctl up {stack}</code></pre>
	<button type="button" disabled={checking} onclick={checkAgain}>
		{checking ? "Checking…" : "Check again"}
	</button>
</div>

<style>
	.not-set-up {
		max-width: 65ch;
		font-family: var(--font-body);
		font-size: 0.95rem;
		line-height: 1.6;
		color: var(--alt-charcoal);
	}

	code {
		font-family: var(--font-mono);
		font-size: 0.85rem;
	}

	pre {
		margin: 0.75rem 0 1rem;
		padding: 0.6rem 0.75rem;
		border: 1px solid var(--surface-border);
		overflow-x: auto;
	}

	button {
		min-height: 44px;
		padding: 0.45rem 1.1rem;
		border: 1.5px solid var(--alt-charcoal);
		font-size: 0.8rem;
		font-weight: 600;
	}

	button:disabled {
		opacity: 0.6;
	}
</style>
