<script lang="ts">
import { onMount } from "svelte";
import { MediaQuery } from "svelte/reactivity";
import { TagCloud } from "#lib/tag-verse/tag-cloud.svelte.js";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { isWebGL2Available } from "#lib/utils/gpuCapability.js";
import {
	buildTopicClusters,
	type SelectionSource,
} from "./scene/sceneModel.js";
import TagIndexPanel from "./TagIndexPanel.svelte";
import TagVerseHUD from "./TagVerseHUD.svelte";
import TagVerseToolbar from "./TagVerseToolbar.svelte";
import TopicsKey from "./TopicsKey.svelte";
import { DETAIL_PANEL_WIDTH_PX } from "./tagIndex.js";

type TagVerseSceneComponent = typeof import("./TagVerseScene.svelte").default;

const { cloud = new TagCloud() }: { cloud?: TagCloud } = $props();

const tags = $derived(cloud.tags);
const edges = $derived(cloud.edges);
const selectedTag = $derived(cloud.selectedTag);

let SceneComponent = $state<TagVerseSceneComponent | null>(null);
let sceneFailed = $state(false);
const gpuUnsupported = !isWebGL2Available();
// A tag picked before this screen was drawn is flown to like one picked from the list.
let selectionSource = $state<SelectionSource>("index");
let focusedClusterId = $state<number | null>(null);
let autoRotate = $state(true);
let resetViewNonce = $state(0);
let bodyWidth = $state(0);

// The detail panel takes no more than this share, so the view is left some room.
const detailWidth = $derived(
	bodyWidth
		? Math.min(DETAIL_PANEL_WIDTH_PX, Math.round(bodyWidth * 0.4))
		: DETAIL_PANEL_WIDTH_PX,
);

const reducedMotionQuery = new MediaQuery(
	"prefers-reduced-motion: reduce",
	false,
);
const reducedMotion = $derived(reducedMotionQuery.current);
const effectiveAutoRotate = $derived(reducedMotion ? false : autoRotate);

const selectedTagData = $derived(
	selectedTag ? tags.find((t) => t.tagName === selectedTag) : null,
);
const topicClusters = $derived(buildTopicClusters(tags));

async function loadScene() {
	try {
		SceneComponent = (await import("./TagVerseScene.svelte")).default;
	} catch {
		sceneFailed = true;
	}
}

onMount(() => {
	cloud.start();
	// Without the 3D view the list is the only way to the tags.
	if (gpuUnsupported) cloud.isListOpen = true;
	else void loadScene();
});
</script>

<div class="a-page screen">
	<TagVerseToolbar
		tagCount={tags.length}
		autoRotate={effectiveAutoRotate}
		{reducedMotion}
		onToggleRotate={() => {
			if (!reducedMotion) {
				autoRotate = !autoRotate;
			}
		}}
		onResetView={() => {
			resetViewNonce += 1;
		}}
	/>

	<div class="body" bind:clientWidth={bodyWidth}>
		<TagIndexPanel
			bind:isOpen={cloud.isListOpen}
			bind:searchQuery={cloud.query}
			{tags}
			{selectedTag}
			onSelectTag={(name) => {
				selectionSource = "index";
				focusedClusterId = null;
				cloud.selectedTag = name;
			}}
		/>

		<div class="canvas" data-testid="tag-verse-canvas-region">
			{#if cloud.isLoading}
				<StateBlock state="loading" label="Loading tags" />
			{:else if cloud.error}
				<StateBlock state="error" title="Could not load tags." onretry={() => void cloud.load()}>
					{#snippet actions()}
						<details>
							<summary>Details</summary>
							<p class="t-meta slate">{cloud.error}</p>
						</details>
					{/snippet}
				</StateBlock>
			{:else if gpuUnsupported}
				<StateBlock
					state="empty"
					title="Tag Verse needs WebGL 2, which this browser does not provide."
				/>
			{:else if sceneFailed}
				<StateBlock
					state="error"
					title="Could not load the 3D view."
					text="Alt may have been updated. Retry reloads the page."
					onretry={() => location.reload()}
				/>
			{:else if tags.length === 0}
				<StateBlock
					state="empty"
					title="No tags yet."
					text="Tags appear here once articles are tagged."
				/>
			{:else if !SceneComponent}
				<StateBlock state="loading" label="Loading the 3D view" />
			{:else}
				<SceneComponent
					{tags}
					{edges}
					onTagSelect={(name) => {
						selectionSource = "canvas";
						focusedClusterId = null;
						cloud.selectedTag = name;
					}}
					{selectedTag}
					{selectionSource}
					{focusedClusterId}
					occludedRightPx={selectedTag !== null ? detailWidth : 0}
					autoRotate={effectiveAutoRotate}
					{reducedMotion}
					{resetViewNonce}
				/>

				{#if selectedTag === null}
					<TopicsKey
						clusters={topicClusters}
						{focusedClusterId}
						onFocusCluster={(clusterId) => {
							focusedClusterId = clusterId;
						}}
					/>
				{/if}

				<p class="t-meta slate hint">Drag to orbit · Scroll to zoom · Click a tag to open it</p>
			{/if}
		</div>

		{#if selectedTag && selectedTagData}
			<TagVerseHUD
				tagName={selectedTag}
				articleCount={selectedTagData.articleCount}
				width={detailWidth}
				onClose={() => {
					cloud.selectedTag = null;
				}}
			/>
		{/if}
	</div>
</div>

<style>
	/* Fills what the layout's main leaves between its own padding. */
	.screen {
		display: flex;
		flex-direction: column;
		height: calc(100dvh - var(--space-10) - var(--space-2));
		overflow: hidden;
	}

	.body {
		position: relative;
		display: flex;
		flex: 1;
		min-height: 0;
		overflow: hidden;
	}

	.canvas {
		position: relative;
		flex: 1;
		min-width: 0;
		height: 100%;
	}

	.hint {
		position: absolute;
		left: 0;
		bottom: var(--target-min);
		pointer-events: none;
		user-select: none;
	}

	summary {
		min-height: var(--target-min);
		cursor: pointer;
	}
</style>
