<script lang="ts">
import { onMount } from "svelte";
import { getUnreadCountClient } from "#lib/api/client/feeds.js";
import LogoutForm from "#lib/components/layout/LogoutForm.svelte";
import type { OptionalStack } from "#lib/config/optional-stacks.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount } from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import { getVisibleSections } from "./menu-page";

let {
	isAdmin = false,
	absentStacks = [],
}: {
	isAdmin?: boolean;
	absentStacks?: OptionalStack[];
} = $props();

const sections = $derived(getVisibleSections(isAdmin, absentStacks));

let unreadToday = $state<number | null>(null);
const counts = $derived<Record<string, string>>(
	unreadToday === null
		? {}
		: { "/feeds": `${formatCount(unreadToday)} unread today` },
);

onMount(() => {
	// A row stands without its count, so a failure leaves the menu whole.
	getUnreadCountClient()
		.then(({ count }) => {
			unreadToday = count;
		})
		.catch((error) => console.warn("No unread count for the menu", error));
});
</script>

<div class="a-page">
	<ScreenHeader title="Menu" />

	{#each sections as section (section.title)}
		<section>
			{#if section.title}
				<h2 class="t-meta slate heading">{section.title}</h2>
			{/if}
			<ul>
				{#each section.items as item (item.href)}
					<li>
						<a class="item" href={item.href}>
							<span class="t-ui">{item.label}</span>
							{#if counts[item.href]}
								<span class="t-meta slate">{counts[item.href]}</span>
							{/if}
						</a>
					</li>
				{/each}
			</ul>
		</section>
	{/each}

	<div class="leave">
		<LogoutForm>
			<Button variant="quiet" type="submit">Log out</Button>
		</LogoutForm>
	</div>
</div>

<style>
	.heading {
		margin-top: var(--space-5);
		font-weight: 700;
	}

	.item {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
		min-height: var(--target-min);
		border-bottom: var(--rule-row) solid var(--surface-border);
		color: var(--alt-charcoal);
		text-decoration: none;
		touch-action: manipulation;
	}

	.item:active {
		background: var(--surface-2);
	}

	.leave {
		margin-top: var(--space-4);
	}
</style>
