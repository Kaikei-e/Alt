/** A tab opened before a deploy still asks for the files that the deploy replaced. */
export function isBuildScript(pathname: string): boolean {
	return /^\/_app\/immutable\/.+\.m?js$/.test(pathname);
}

const ATTEMPTS_KEY = "alt:chunk-reload-attempts";

// A started app needs only a failed import: the router then opens the tapped screen. A page that never started has no router.
const SCRIPT = `const page = document.body.classList;
function mayStartOver() {
	try {
		const attempts = Number(sessionStorage.getItem("${ATTEMPTS_KEY}")) || 0;
		if (attempts >= 3) return false;
		sessionStorage.setItem("${ATTEMPTS_KEY}", String(attempts + 1));
		return true;
	} catch {
		return performance.getEntriesByType("navigation")[0]?.type !== "reload"; // Nothing counts here, so only one attempt is safe.
	}
}
if (!page.contains("hydrated")) {
	if (!page.contains("starting-over") && mayStartOver()) {
		page.add("starting-over"); // A page can miss several files at once, and all of them are one attempt.
		location.reload();
	}
	if (page.contains("starting-over")) await new Promise(() => {}); // Keeps the old page from starting, and clearing the counter, before it is gone.
}
throw new Error("Failed to load module script: this page belongs to an earlier build");
`;

/** Called once the app has started. */
export function forgetReloadAttempts(): void {
	try {
		sessionStorage.removeItem(ATTEMPTS_KEY);
	} catch {
		// A device that refuses to store anything has no count to forget.
	}
}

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
