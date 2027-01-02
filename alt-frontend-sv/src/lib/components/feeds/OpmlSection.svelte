<script lang="ts">
import {
	exportOPMLClient,
	importOPMLClient,
	opmlFileName,
} from "#lib/api/client/index.js";
import * as Dialog from "#lib/components/ui/dialog/index.js";
import type { OPMLImportResult } from "#lib/schema/opml.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";

interface Props {
	feedCount: number;
	onImportComplete: () => void;
}

const { feedCount, onImportComplete }: Props = $props();

let isExporting = $state(false);
let isImporting = $state(false);
let importResult = $state<OPMLImportResult | null>(null);
let isResultDialogOpen = $state(false);
let errorMessage = $state<string | null>(null);
let dragOver = $state(false);

let fileInput: HTMLInputElement;

async function handleExport() {
	isExporting = true;
	errorMessage = null;
	try {
		const blob = await exportOPMLClient();
		const url = URL.createObjectURL(blob);
		const a = document.createElement("a");
		a.href = url;
		a.download = opmlFileName(new Date());
		document.body.appendChild(a);
		a.click();
		document.body.removeChild(a);
		URL.revokeObjectURL(url);
	} catch {
		errorMessage = "Could not export your feeds.";
	} finally {
		isExporting = false;
	}
}

async function handleImportFile(file: File) {
	// Client-side validation
	const validExtensions = [".opml", ".xml"];
	const hasValidExtension = validExtensions.some((ext) =>
		file.name.toLowerCase().endsWith(ext),
	);
	const validMimeTypes = ["text/xml", "application/xml", "text/x-opml"];
	const hasValidMime = validMimeTypes.includes(file.type) || file.type === "";

	if (!hasValidExtension && !hasValidMime) {
		errorMessage = "Choose an OPML or XML file.";
		return;
	}

	if (file.size > 1024 * 1024) {
		errorMessage = "Choose a file of 1 MB or less.";
		return;
	}

	isImporting = true;
	errorMessage = null;
	try {
		const result = await importOPMLClient(file);
		importResult = result;
		isResultDialogOpen = true;
		onImportComplete();
	} catch {
		// The server may have added some before it failed, so the list is read again.
		errorMessage =
			"Could not confirm the import. Your feed list shows what was added.";
		onImportComplete();
	} finally {
		isImporting = false;
	}
}

function handleFileInputChange(event: Event) {
	const input = event.target as HTMLInputElement;
	const file = input.files?.[0];
	if (file) {
		void handleImportFile(file);
		input.value = "";
	}
}

function handleDrop(event: DragEvent) {
	event.preventDefault();
	dragOver = false;
	const file = event.dataTransfer?.files[0];
	if (file) {
		void handleImportFile(file);
	}
}

function handleDragOver(event: DragEvent) {
	event.preventDefault();
	dragOver = true;
}

function handleDragLeave() {
	dragOver = false;
}

function handleResultDialogClose(open: boolean) {
	if (!open) {
		isResultDialogOpen = false;
		importResult = null;
	}
}
</script>

<input
	bind:this={fileInput}
	type="file"
	accept=".opml,.xml"
	class="sr-only"
	tabindex="-1"
	onchange={handleFileInputChange}
	aria-label="Select OPML file"
/>

<section
	class={["opml", dragOver && "is-over"]}
	aria-labelledby="opml-heading"
	ondrop={handleDrop}
	ondragover={handleDragOver}
	ondragleave={handleDragLeave}
>
	<h2 id="opml-heading" class="t-section">All feeds as one file</h2>
	<div class="a-acts">
		<Button
			variant="quiet"
			busy={isImporting}
			busyLabel="Importing…"
			onclick={() => fileInput?.click()}
		>
			Import OPML
		</Button>
		<Button
			variant="quiet"
			busy={isExporting}
			busyLabel="Exporting…"
			disabled={feedCount === 0}
			onclick={() => void handleExport()}
		>
			Export OPML
		</Button>
	</div>
	<p class="hint t-meta slate">You can also drop an .opml or .xml file here, up to 1 MB.</p>
	{#if errorMessage}
		<Notice tone="bad">{errorMessage}</Notice>
	{/if}
</section>

<Dialog.Root open={isResultDialogOpen} onOpenChange={handleResultDialogClose}>
	<Dialog.Portal>
		<Dialog.Overlay />
		<Dialog.Content class="max-w-md">
			<Dialog.Header>
				<Dialog.Title>OPML import results</Dialog.Title>
				<Dialog.Description>
					{#if importResult}
						<dl class="counts">
							<div><dt>Feeds found</dt><dd>{formatCount(importResult.total)}</dd></div>
							<div><dt>Imported</dt><dd>{formatCount(importResult.imported)}</dd></div>
							<div><dt>Already there</dt><dd>{formatCount(importResult.skipped)}</dd></div>
							{#if importResult.failed > 0}
								<div class="bad"><dt>Could not import</dt><dd>{formatCount(importResult.failed)}</dd></div>
							{/if}
						</dl>
						{#if importResult.failed > 0 && importResult.failed_urls?.length}
							<ul class="failed t-meta">
								{#each importResult.failed_urls as url}
									<li>{url}</li>
								{/each}
							</ul>
						{/if}
					{/if}
				</Dialog.Description>
			</Dialog.Header>
			<Dialog.Footer>
				<Button variant="secondary" onclick={() => handleResultDialogClose(false)}>Close</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Portal>
</Dialog.Root>

<style>
	.opml {
		display: grid;
		justify-items: start;
		gap: var(--space-2);
		padding: var(--space-4) 0;
		border-top: var(--rule-head) solid var(--alt-charcoal);
	}
	.opml.is-over {
		background: var(--surface-2);
	}
	.hint {
		display: none;
	}
	.counts > div {
		display: flex;
		justify-content: space-between;
		gap: var(--space-4);
		padding: var(--space-2) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.counts dd {
		font-variant-numeric: tabular-nums;
	}
	.counts .bad {
		color: var(--alt-error);
	}
	.failed {
		max-height: calc(2 * var(--space-16));
		overflow-y: auto;
		overflow-wrap: anywhere;
		color: var(--alt-error);
	}
	@media (width >= 64rem) {
		.hint {
			display: block;
		}
	}
</style>
