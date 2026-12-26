import type { BeforeNavigate } from "$app/navigation";

/** Moves to a newer build when the reader changes screens; at any other time a reload would take away what is on the screen. */
export function openInNewBuild(
	navigation: BeforeNavigate,
	outdated: boolean,
	open: (href: string) => void,
): void {
	const { from, to, type, shallow, willUnload, cancel } = navigation;
	if (!outdated || !to || shallow || willUnload || type === "popstate") return;
	if (to.route.id === from?.route.id) return;
	cancel();
	open(to.url.href);
}
