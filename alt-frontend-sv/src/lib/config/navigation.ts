import type { LucideIcon } from "@lucide/svelte";
import {
	BarChart3,
	Bird,
	BookMarked,
	BookOpen,
	CalendarRange,
	Layers,
	LayoutGrid,
	Menu,
	Rss,
	ScrollText,
	Search,
	Settings,
} from "@lucide/svelte";
import { absentFeatureAt, type OptionalStack } from "./optional-stacks";

export interface NavTab {
	label: string;
	href: string;
	icon: LucideIcon;
}

export interface Destination {
	label: string;
	href: string;
	requiresAdmin?: boolean;
}

export interface SidebarEntry extends Destination {
	icon: LucideIcon;
	/** Listed only while the reader is on this destination or one of these. */
	children?: Destination[];
}

export type MobileMenuItem = Destination;

export interface MobileMenuSection {
	/** Empty for the group that needs no heading. */
	title: string;
	items: MobileMenuItem[];
}

/** Each screen is named once; the sidebar, the menu and the tabs take the name from here. */
const TO = {
	today: { label: "Today", href: "/today" },
	swipe: { label: "Swipe", href: "/feeds/swipe/visual-preview" },
	gallery: { label: "Gallery", href: "/feeds/visual-preview" },
	library: { label: "Library", href: "/feeds" },
	favorites: { label: "Favorites", href: "/feeds/favorites" },
	viewed: { label: "Viewed", href: "/feeds/viewed" },
	tagTrail: { label: "Tag Trail", href: "/feeds/tag-trail" },
	tagVerse: { label: "Tag Verse", href: "/feeds/tag-verse" },
	themes: { label: "Themes", href: "/knowledge" },
	takeaways: { label: "Takeaways", href: "/knowledge/takeaways" },
	search: { label: "Search", href: "/search" },
	recap: { label: "3-Day Recap", href: "/recap" },
	topicCards: { label: "Topic Cards", href: "/recap/cards" },
	morningLetter: { label: "Morning Letter", href: "/recap/morning-letter" },
	dailyPulse: { label: "Daily Pulse", href: "/dashboard" },
	augur: { label: "Ask Augur", href: "/augur" },
	history: { label: "History", href: "/augur/history" },
	acolyte: { label: "Acolyte Reports", href: "/acolyte" },
	statistics: { label: "Statistics", href: "/stats" },
	jobStatus: { label: "Job Status", href: "/recap/job-status" },
	monitor: {
		label: "System Monitor",
		href: "/admin/monitor",
		requiresAdmin: true,
	},
	knowledgeHome: {
		label: "Knowledge Home",
		href: "/admin/knowledge-home",
		requiresAdmin: true,
	},
	feeds: { label: "Feeds", href: "/settings/feeds" },
	notifications: { label: "Notifications", href: "/settings/notifications" },
	menu: { label: "Menu", href: "/menu" },
} satisfies Record<string, Destination>;

/** The five phone tabs. */
export const NAV_TABS: NavTab[] = [
	{ ...TO.today, icon: BookOpen },
	{ ...TO.swipe, icon: Layers },
	{ ...TO.gallery, icon: LayoutGrid },
	{ ...TO.themes, icon: BookMarked },
	{ ...TO.menu, icon: Menu },
];

const SIDEBAR: SidebarEntry[] = [
	{ ...TO.today, icon: BookOpen },
	{ ...TO.gallery, icon: LayoutGrid },
	{
		...TO.library,
		icon: Rss,
		children: [TO.favorites, TO.viewed, TO.tagTrail, TO.tagVerse],
	},
	{ ...TO.themes, icon: BookMarked, children: [TO.takeaways] },
	{ ...TO.search, icon: Search },
	{
		...TO.recap,
		icon: CalendarRange,
		children: [TO.topicCards, TO.morningLetter, TO.dailyPulse],
	},
	{ ...TO.augur, icon: Bird, children: [TO.history] },
	{ ...TO.acolyte, icon: ScrollText },
	{
		...TO.statistics,
		icon: BarChart3,
		children: [TO.jobStatus, TO.monitor, TO.knowledgeHome],
	},
	{
		label: "Settings",
		href: TO.feeds.href,
		icon: Settings,
		children: [TO.feeds, TO.notifications],
	},
];

/** Every screen the bottom tabs do not hold. */
export const MOBILE_MENU_SECTIONS: MobileMenuSection[] = [
	{ title: "", items: [TO.search] },
	{
		title: "Browse",
		items: [TO.library, TO.favorites, TO.viewed, TO.tagTrail, TO.tagVerse],
	},
	{
		title: "Digest and ask",
		items: [
			TO.recap,
			TO.morningLetter,
			TO.dailyPulse,
			TO.augur,
			TO.history,
			TO.acolyte,
		],
	},
	{
		title: "Alt",
		items: [
			TO.feeds,
			TO.notifications,
			TO.statistics,
			TO.jobStatus,
			TO.monitor,
			TO.knowledgeHome,
		],
	},
];

function isOffered(
	item: Destination,
	isAdmin: boolean,
	absentStacks: OptionalStack[],
): boolean {
	return (
		(!item.requiresAdmin || isAdmin) &&
		!absentFeatureAt(item.href, absentStacks)
	);
}

export function getSidebarEntries(
	isAdmin: boolean,
	absentStacks: OptionalStack[] = [],
): SidebarEntry[] {
	return SIDEBAR.flatMap((entry) => {
		const children = entry.children?.filter((child) =>
			isOffered(child, isAdmin, absentStacks),
		);
		if (isOffered(entry, isAdmin, absentStacks)) {
			return [{ ...entry, children }];
		}
		// A screen outlives the parent whose stack is absent, so it is listed on its own.
		return (children ?? []).map((child) => ({ ...child, icon: entry.icon }));
	});
}

/** The sidebar destination a path belongs to. */
export function currentHref(pathname: string): string | undefined {
	if (pathname === "/feeds/search") return TO.search.href;
	return SIDEBAR.flatMap((entry) => [entry, ...(entry.children ?? [])])
		.map((item) => item.href)
		.filter(
			(href) =>
				pathname === href ||
				// Library owns no path below its own: the other feed screens are their own places.
				(href !== TO.library.href && pathname.startsWith(`${href}/`)),
		)
		.sort((a, b) => b.length - a.length)[0];
}

export function getVisibleMobileMenuSections(
	isAdmin: boolean,
	absentStacks: OptionalStack[] = [],
): MobileMenuSection[] {
	return MOBILE_MENU_SECTIONS.map((section) => ({
		...section,
		items: section.items.filter((item) =>
			isOffered(item, isAdmin, absentStacks),
		),
	})).filter((section) => section.items.length > 0);
}
