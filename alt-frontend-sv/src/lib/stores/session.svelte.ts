export const session = $state({ ended: false });

/** Reads the end of the session off every answer of our own API, so that no call site can forget to report it. */
export function watchSession(
	browser: Pick<typeof globalThis, "fetch" | "location">,
): void {
	const original = browser.fetch;
	const api = `${browser.location.origin}/api/`;
	let refusals = 0;
	browser.fetch = async (...args) => {
		const refusalsBefore = refusals;
		const response = await original.apply(browser, args);
		if (response.url.startsWith(api)) {
			if (response.status === 401) {
				refusals++;
				session.ended = true;
			} else if (response.ok && refusals === refusalsBefore) {
				session.ended = false;
			}
		}
		return response;
	};
}
