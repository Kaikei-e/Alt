<script lang="ts">
import type { Snippet } from "svelte";
import Sidebar from "#lib/components/desktop/layout/Sidebar.svelte";
import { isImmersiveRoute } from "#lib/components/mobile/bottom-nav.js";
import MobileBottomNav from "#lib/components/mobile/MobileBottomNav.svelte";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import { isDesktop, isMobile } from "#lib/stores/viewport.svelte.js";
import { cn } from "#lib/utils.js";
import { afterNavigate } from "$app/navigation";
import { page } from "$app/state";

let { children, class: className = "" }: { children: Snippet; class?: string } =
	$props();

const FULL_BLEED_PATHS = ["/feeds/tag-verse"];

const isFullBleed = $derived(FULL_BLEED_PATHS.includes(page.url.pathname));
const isImmersive = $derived(
	isImmersiveRoute(page.url.pathname) ||
		page.state.reader?.surface === ReadingSurface.SWIPE,
);

let mainEl = $state<HTMLElement | undefined>(undefined);

afterNavigate(({ shallow }) => {
	if (shallow) return;

	mainEl?.focus({ preventScroll: false });
});
</script>

<a
	href="#main"
	class="skip-link"
>
	Skip to main content
</a>

<!--
	One `<main>`, one `{@render children()}`.

	This used to be two `{#if isDesktop()}` branches, each with its own `<main>`
	wrapping its own `{@render children()}`. Once the viewport check became
	genuinely reactive, rotating a phone flipped that branch — and a flipped
	`{#if}` destroys everything inside it. Every page in the app was rebuilt from
	scratch on rotation, including the ones that never read the viewport: the
	visual-preview grid fell from 40 cards back to 20 and re-fetched, scrollY
	reset to 0, articles marked read reappeared, an in-flight Augur answer was
	re-asked, and half-typed forms were wiped.

	The layout difference between the two viewports is presentation only, so it
	belongs in Tailwind's responsive modifiers rather than in a structural
	branch. `{#if}` is kept for `Sidebar` and `MobileBottomNav` because they hold
	no page state — and because putting both in the DOM behind CSS would leave a
	screen reader announcing two navigations.
-->
<div class="block min-h-screen lg:flex">
	{#if isDesktop()}
		<Sidebar />
	{/if}
	<main
		id="main"
		tabindex="-1"
		bind:this={mainEl}
		class={cn(
			"min-w-0 lg:flex-1",
			// The margins of the wide layout; on a phone each screen brings its own
			// (`.a-page`). An explicit `class` prop replaces them outright.
			!className && !isFullBleed && !isImmersive && "lg:px-10 lg:pt-2 lg:pb-10",
			// Mobile clearance for the fixed bottom nav; immersive routes drop
			// the bar, so they drop the reservation with it.
			!isImmersive && "max-lg:pb-(--bottom-nav)",
			className,
		)}
	>
		{@render children()}
	</main>
</div>

{#if isMobile() && !isImmersive}
	<MobileBottomNav pathname={page.url.pathname} />
{/if}

<style>
	/* Focus lands here after every navigation to move the reader, not to mark a control. */
	main:focus-visible {
		outline: none;
	}

	.skip-link {
		position: absolute;
		left: var(--space-2);
		top: var(--space-2);
		z-index: 9999;
		padding: var(--space-3) var(--space-4);
		background: var(--alt-charcoal);
		color: var(--surface-bg);
		font-size: var(--text-ui);
		transform: translateY(-200%);
	}

	.skip-link:focus {
		transform: none;
		outline: var(--rule-focus) solid var(--alt-pencil);
		outline-offset: 2px;
	}
</style>
