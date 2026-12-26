import { adoptFeedContent } from "#lib/api/client/articles.js";
import { articlePrefetcher } from "#lib/utils/articlePrefetcher.js";
import { browser } from "$app/env";
import type { PageLoad } from "./$types.js";

// SSR enabled - overrides parent layout's ssr=false
// LCP image must be in initial HTML to eliminate Resource Load Delay
export const ssr = true;

export const load: PageLoad = ({ data }) => {
	const { firstText, ...deck } = data;
	const first = deck.initialFeeds[0];
	if (browser && firstText && first) {
		adoptFeedContent(first.normalizedUrl, firstText);
		// Kept from here on, because the text can arrive before the deck is there to ask for it.
		void articlePrefetcher.ensureContent(first.normalizedUrl);
	}
	return deck;
};
