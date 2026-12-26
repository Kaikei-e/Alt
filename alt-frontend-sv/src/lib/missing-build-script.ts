/** A tab opened before a deploy still asks for the files that the deploy replaced. */
export function isBuildScript(pathname: string): boolean {
	return /^\/_app\/immutable\/.+\.m?js$/.test(pathname);
}

// A started app needs only a failed import: the router then opens the tapped screen. A page that never started has no router.
const SCRIPT = `const page = document.body.classList;
if (!page.contains("hydrated")) {
	const key = "alt:chunk-reload-attempts";
	const attempts = Number(sessionStorage.getItem(key) ?? "0");
	if (!page.contains("starting-over") && attempts < 3) {
		sessionStorage.setItem(key, String(attempts + 1));
		page.add("starting-over"); // A page can miss several files at once, and all of them are one attempt.
		location.reload();
	}
	if (page.contains("starting-over")) await new Promise(() => {}); // Keeps the old page from starting, and clearing the counter, before it is gone.
}
throw new Error("Failed to load module script: this page belongs to an earlier build");
`;

/** Status 200, because browsers do not run the script of an error response. */
export function missingBuildScriptResponse(): Response {
	return new Response(SCRIPT, {
		headers: {
			"content-type": "text/javascript; charset=utf-8",
			"cache-control": "no-store",
			"x-stale-chunk-reload": "1",
		},
	});
}
