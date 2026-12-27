import {
	assertOkResponse,
	parseJsonBody,
} from "#lib/api/handle-api-response.js";

const FETCH_TIMEOUT_MS = 10_000;

function hasCsrfToken(data: unknown): data is { csrf_token: string } {
	return (
		typeof data === "object" &&
		data !== null &&
		"csrf_token" in data &&
		typeof data.csrf_token === "string" &&
		data.csrf_token !== ""
	);
}

/** alt-backend accepts a REST write only with a CSRF token it issued itself, not auth-hub's, and keeps them in memory: ask again for every write. */
export async function issueBackendCsrfToken(
	backendUrl: string,
	backendToken: string | null | undefined,
	fetchFn: typeof fetch = fetch,
): Promise<string> {
	const url = `${backendUrl}/v1/csrf-token`;
	const response = await fetchFn(url, {
		headers: backendToken ? { "X-Alt-Backend-Token": backendToken } : {},
		cache: "no-store",
		signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
	});
	await assertOkResponse(response, { url });
	const { csrf_token } = await parseJsonBody(response, { url }, hasCsrfToken);
	return csrf_token;
}
