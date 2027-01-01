<script lang="ts">
import type { RetentionRunResponse } from "#lib/types/sovereign-admin.js";
import { formatCount } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import { runStatus } from "./storage.js";
import "./rows.css";

let { result }: { result: RetentionRunResponse | null } = $props();
</script>

{#snippet mode()}
	<span class="t-meta slate">{result?.dry_run ? "Dry run" : "Live run"}</span>
{/snippet}

{#if result}
	<Section title="Retention result" action={mode} data-role="retention-result">
		{#if result.error}
			<Notice tone="bad">{result.error}</Notice>
		{/if}
		{#if result.actions.length === 0}
			<p class="t-body slate">No actions taken.</p>
		{:else}
			<ul class="ops-rows">
				{#each result.actions as action, i (i)}
					<li>
						<Status {...runStatus(action.status)} />
						<div>
							<p class="t-ui">
								{action.action} · {action.table} · <span class="t-code">{action.partition}</span>
							</p>
							<p class="t-meta slate num">{formatCount(action.rows)} rows · {action.path ?? "no file written"}</p>
						</div>
					</li>
				{/each}
			</ul>
		{/if}
	</Section>
{/if}
