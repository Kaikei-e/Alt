// See https://svelte.dev/docs/kit/types#app.d.ts
// for information about these interfaces
declare global {
	namespace App {
		// interface Error {}
		interface Locals {
			user: import("@ory/client").Identity | null;
			session: import("@ory/client").Session | null;
			/** Cached backend token from auth-hub (request-scoped) */
			backendToken: string | null;
		}
		interface PageData {
			user: import("@ory/client").Identity | null;
			userRole?: "admin" | "user";
			absentStacks?: import("#lib/config/optional-stacks.js").OptionalStack[];
		}
		interface PageState {
			reader?: import("#lib/reader/types.js").ReaderOverlayRouteState;
		}
		// interface Platform {}
	}
}

export {};
