<script lang="ts">
import LogOut from "@lucide/svelte/icons/log-out";
import LogoutForm from "#lib/components/layout/LogoutForm.svelte";
import { currentHref, getSidebarEntries } from "#lib/config/navigation.js";
import { page } from "$app/state";

let {
	isAdmin,
}: {
	isAdmin?: boolean;
} = $props();

const entries = $derived(
	getSidebarEntries(
		isAdmin ?? page.data?.userRole === "admin",
		page.data?.absentStacks,
	),
);
const current = $derived(currentHref(page.url.pathname));
</script>

<aside class="a-side side">
	<p class="a-side__brand t-screen">Alt</p>
	<nav aria-label="Primary">
		<ul>
			{#each entries as entry (entry.label)}
				{@const inside = entry.children?.some((c) => c.href === current) ?? false}
				<li>
					<a
						href={entry.href}
						aria-current={entry.href === current && !inside ? "page" : undefined}
					>
						<entry.icon size={20} strokeWidth={1.8} aria-hidden="true" />
						{entry.label}
					</a>
					{#if entry.children?.length && (inside || entry.href === current)}
						<ul>
							{#each entry.children as child (child.href)}
								<li>
									<a
										class="is-sub"
										href={child.href}
										aria-current={child.href === current ? "page" : undefined}
									>
										{child.label}
									</a>
								</li>
							{/each}
						</ul>
					{/if}
				</li>
			{/each}
		</ul>
		<LogoutForm>
			<button type="submit">
				<LogOut size={20} strokeWidth={1.8} aria-hidden="true" />
				Log out
			</button>
		</LogoutForm>
	</nav>
</aside>

<style>
	.side {
		position: sticky;
		top: 0;
		align-self: flex-start;
		flex-shrink: 0;
		height: 100dvh;
		overflow-y: auto;
		background: var(--surface-bg);
	}
</style>
