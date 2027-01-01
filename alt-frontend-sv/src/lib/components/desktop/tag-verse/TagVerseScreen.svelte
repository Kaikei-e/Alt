<script lang="ts">
import { onMount } from "svelte";
import { MediaQuery } from "svelte/reactivity";
import type { TagCloudEdge } from "#lib/connect/articles.js";
import {
	createClientTransport,
	fetchTagCloud,
	type TagCloudItem,
} from "#lib/connect/index.js";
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
import { DETAIL_PANEL_WIDTH_PX, sumTagArticleCounts } from "./tagIndex.js";

type TagVerseSceneComponent = typeof import("./TagVerseScene.svelte").default;

let tags = $state<TagCloudItem[]>([]);
let edges = $state<TagCloudEdge[]>([]);
let SceneComponent = $state<TagVerseSceneComponent | null>(null);
let isLoading = $state(true);
let error = $state<string | null>(null);
let gpuUnsupported = $state(false);
let selectedTag = $state<string | null>(null);
let selectionSource = $state<SelectionSource>("canvas");
let focusedClusterId = $state<number | null>(null);
let autoRotate = $state(true);
let resetViewNonce = $state(0);

const reducedMotionQuery = new MediaQuery(
	"prefers-reduced-motion: reduce",
	false,
);
const reducedMotion = $derived(reducedMotionQuery.current);
const effectiveAutoRotate = $derived(reducedMotion ? false : autoRotate);

const selectedTagData = $derived(
	selectedTag ? tags.find((t) => t.tagName === selectedTag) : null,
);
const totalArticles = $derived(sumTagArticleCounts(tags));
const topicClusters = $derived(buildTopicClusters(tags));

let cancelCurrentLoad: (() => void) | null = null;

function loadTagVerse() {
	cancelCurrentLoad?.();
	if (!isWebGL2Available()) {
		gpuUnsupported = true;
		isLoading = false;
		return;
	}

	gpuUnsupported = false;
	isLoading = true;
	error = null;

	let cancelled = false;
	cancelCurrentLoad = () => {
		cancelled = true;
	};

	void (async () => {
		try {
			const transport = createClientTransport();
			const [fetchedCloud, sceneModule] = await Promise.all([
				fetchTagCloud(transport, 300),
				import("./TagVerseScene.svelte"),
			]);
			if (!cancelled) {
				tags = fetchedCloud.tags;
				edges = fetchedCloud.edges;
				SceneComponent = sceneModule.default;
			}
		} catch (e) {
			if (!cancelled) {
				error = e instanceof Error ? e.message : "The server did not answer.";
			}
		} finally {
			if (!cancelled) {
				isLoading = false;
			}
		}
	})();
}

onMount(() => {
	loadTagVerse();
	return () => {
		cancelCurrentLoad?.();
	};
});
</script>

<div class="a-page screen">
	<TagVerseToolbar
		tagCount={tags.length}
		{totalArticles}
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

	<div class="body">
		<TagIndexPanel
			{tags}
			{selectedTag}
			onSelectTag={(name) => {
				selectionSource = "index";
				focusedClusterId = null;
				selectedTag = name;
			}}
		/>

		<div class="canvas" data-testid="tag-verse-canvas-region">
			{#if isLoading}
				<StateBlock state="loading" label="Loading tags" />
			{:else if gpuUnsupported}
				<StateBlock
					state="empty"
					title="Tag Verse needs WebGL 2, which this browser does not provide."
				/>
			{:else if error}
				<StateBlock state="error" title="Could not load tags." onretry={loadTagVerse}>
					{#snippet actions()}
						<details>
							<summary>Details</summary>
							<p class="t-meta slate">{error}</p>
						</details>
					{/snippet}
				</StateBlock>
			{:else if tags.length === 0}
				<StateBlock
					state="empty"
					title="No tags yet."
					text="Tags appear here once articles are tagged."
				/>
			{:else}
				{#if SceneComponent}
					<SceneComponent
						{tags}
						{edges}
						onTagSelect={(name) => {
							selectionSource = "canvas";
							focusedClusterId = null;
							selectedTag = name;
						}}
						{selectedTag}
						{selectionSource}
						{focusedClusterId}
						occludedRightPx={selectedTag !== null ? DETAIL_PANEL_WIDTH_PX : 0}
						autoRotate={effectiveAutoRotate}
						{reducedMotion}
						{resetViewNonce}
					/>
				{/if}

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
				{reducedMotion}
				onClose={() => {
					selectedTag = null;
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
