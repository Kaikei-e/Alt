<script lang="ts">
import type { Snippet } from "svelte";
import { endSubscription } from "#lib/push/client.js";
import { endReading } from "#lib/reading/instrumentation.js";

let { children }: { children: Snippet } = $props();

const CLEANUP_LIMIT_MS = 2000;
let leaving = $state(false);

// Has to finish before the form is sent, while the server still accepts this reader.
async function forgetReader(): Promise<void> {
	const steps = await Promise.allSettled([
		(async () => localStorage.clear())(),
		endSubscription(),
		endReading(),
	]);
	const failures = steps.flatMap((step) =>
		step.status === "rejected" ? [step.reason] : [],
	);
	if (failures.length > 0) throw new AggregateError(failures);
}

async function leave(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
	event.preventDefault();
	if (leaving) return;
	leaving = true;

	const form = event.currentTarget;
	try {
		await Promise.race([
			forgetReader(),
			new Promise((_, reject) =>
				setTimeout(() => reject(new Error("No answer")), CLEANUP_LIMIT_MS),
			),
		]);
	} catch (error) {
		console.warn("Logging out without having cleared this browser", error);
	}
	form.submit();
	leaving = false;
}
</script>

<form method="POST" action="/logout" aria-busy={leaving} onsubmit={leave}>
	{@render children()}
</form>
