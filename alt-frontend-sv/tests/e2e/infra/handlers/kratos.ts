/**
 * Kratos Mock Handlers
 * Handles authentication flows: login, registration, session validation
 */

import http from "node:http";
import {
	buildKratosSession,
	buildLoginFlow,
	buildRegistrationFlow,
	hasSessionCookie,
	KRATOS_SESSION_COOKIE_NAME,
	KRATOS_SESSION_COOKIE_VALUE,
} from "../data/session";

export const KRATOS_PORT = 4001;

/**
 * Log helper for Kratos server
 */
function log(msg: string) {
	console.log(`[Mock Kratos] ${msg}`);
}

/**
 * ALT_E2E_PORT で preview サーバのポートを差し替えたときも auth フローが通るよう、
 * 設定値をそのまま allow-list に載せる。値は開発者が設定する env であってリクエスト
 * 由来ではないが、origin 文字列に混入させる以上は数字のみに限定する — ここが緩むと
 * CWE-601 の allow-list そのものが入力で書き換え可能になる。
 */
const configuredPreviewPort = /^\d+$/.test(process.env.ALT_E2E_PORT ?? "")
	? (process.env.ALT_E2E_PORT as string)
	: null;

/** E2Eテストで許可されるリダイレクト先オリジン */
const ALLOWED_REDIRECT_ORIGINS = [
	"http://127.0.0.1:5173",
	"http://127.0.0.1:4174",
	"http://localhost:5173",
	"http://localhost:4174",
	...(configuredPreviewPort
		? [
				`http://127.0.0.1:${configuredPreviewPort}`,
				`http://localhost:${configuredPreviewPort}`,
			]
		: []),
];

/**
 * return_to パラメータを検証し、許可されたオリジンのみリダイレクトを許可する。
 * 不正な URL の場合はデフォルト値にフォールバック。(CWE-601 対策)
 *
 * 防御対象:
 * - 外部オリジンへの絶対URL (http://evil.com)
 * - プロトコル相対URL (//evil.com) → ブラウザが http://evil.com にリダイレクト
 * - javascript:/data: スキーム
 * - 認証情報付きURL (http://legit@evil.com)
 *
 * Location には常に allow-list 由来の origin 定数 + 正規化した path を組み立てた
 * 文字列を返す（ユーザー入力文字列をそのまま Location に載せない）。
 */
function validateRedirectUrl(
	returnTo: string | null,
	defaultUrl: string,
): string {
	if (!returnTo) return defaultUrl;
	try {
		const parsed = new URL(returnTo);
		const trustedOrigin = ALLOWED_REDIRECT_ORIGINS.find(
			(origin) => origin === parsed.origin,
		);
		if (trustedOrigin) {
			const safePath = parsed.pathname.replace(/\\/g, "");
			if (!safePath.startsWith("/")) {
				return defaultUrl;
			}
			return `${trustedOrigin}${safePath}${parsed.search}${parsed.hash}`;
		}
		log(`Blocked redirect to disallowed origin: ${parsed.origin}`);
		return defaultUrl;
	} catch {
		// 相対パスは "/" で始まり "//" で始まらないもののみ許可
		// "//" はプロトコル相対URL（//evil.com → http://evil.com）なので拒否
		if (
			returnTo.startsWith("/") &&
			!returnTo.startsWith("//") &&
			!returnTo.includes("\\")
		) {
			const fallback = new URL(defaultUrl);
			return `${fallback.origin}${returnTo}`;
		}
		log(`Blocked invalid redirect URL: ${returnTo}`);
		return defaultUrl;
	}
}

/**
 * Create the Kratos mock server
 */
export function createKratosServer(): http.Server {
	return http.createServer((req, res) => {
		const url = new URL(req.url ?? "/", `http://${req.headers.host}`);
		const path = url.pathname;

		log(`${req.method} ${path}`);

		// CORS headers
		res.setHeader("Access-Control-Allow-Origin", "*");
		res.setHeader("Access-Control-Allow-Methods", "GET, POST, OPTIONS");
		res.setHeader("Access-Control-Allow-Headers", "Content-Type, Cookie");

		if (req.method === "OPTIONS") {
			res.writeHead(204);
			res.end();
			return;
		}

		// Health check
		if (path === "/health") {
			res.writeHead(200, { "Content-Type": "text/plain" });
			res.end("OK");
			return;
		}

		// Session validation (whoami)
		if (path === "/sessions/whoami") {
			const cookieHeader = req.headers.cookie;
			if (hasSessionCookie(cookieHeader)) {
				res.writeHead(200, { "Content-Type": "application/json" });
				res.end(JSON.stringify(buildKratosSession()));
			} else {
				res.writeHead(401, { "Content-Type": "application/json" });
				res.end(
					JSON.stringify({
						error: {
							code: "session_not_found",
							message: "No active Kratos session cookie was provided.",
						},
					}),
				);
			}
			return;
		}

		// Logout flow - hands out the one-time URL that ends the session
		if (path === "/self-service/logout/browser") {
			if (!hasSessionCookie(req.headers.cookie)) {
				res.writeHead(401, { "Content-Type": "application/json" });
				res.end(JSON.stringify({ error: { code: 401 } }));
				return;
			}
			const token = "e2e-logout-token";
			res.writeHead(200, { "Content-Type": "application/json" });
			res.end(
				JSON.stringify({
					logout_token: token,
					logout_url: `http://${req.headers.host}/self-service/logout?token=${token}`,
				}),
			);
			return;
		}

		if (path === "/self-service/logout") {
			res.writeHead(303, {
				Location: `http://127.0.0.1:${configuredPreviewPort ?? "4174"}/`,
				"Set-Cookie": `${KRATOS_SESSION_COOKIE_NAME}=; Path=/; HttpOnly; Max-Age=0`,
			});
			res.end();
			return;
		}

		// Login POST - handle form submission
		if (req.method === "POST" && path.startsWith("/self-service/login")) {
			log("POST login - setting session cookie");
			const returnTo = validateRedirectUrl(
				url.searchParams.get("return_to"),
				"http://127.0.0.1:4174/today",
			);

			res.writeHead(303, {
				Location: returnTo,
				"Set-Cookie": `${KRATOS_SESSION_COOKIE_NAME}=${KRATOS_SESSION_COOKIE_VALUE}; Path=/; HttpOnly`,
			});
			res.end();
			return;
		}

		// Registration POST - handle form submission
		if (
			req.method === "POST" &&
			path.startsWith("/self-service/registration")
		) {
			log("POST registration - setting session cookie");
			const returnTo = validateRedirectUrl(
				url.searchParams.get("return_to"),
				"http://127.0.0.1:4174/today",
			);

			res.writeHead(303, {
				Location: returnTo,
				"Set-Cookie": `${KRATOS_SESSION_COOKIE_NAME}=${KRATOS_SESSION_COOKIE_VALUE}; Path=/; HttpOnly`,
			});
			res.end();
			return;
		}

		// Login flow endpoints
		if (path.startsWith("/self-service/login")) {
			const host = req.headers.host || `127.0.0.1:${KRATOS_PORT}`;
			const kratosBaseUrl = `http://${host}`;
			const requestedFlowId =
				url.searchParams.get("id") || url.searchParams.get("flow") || undefined;
			const loginFlow = buildLoginFlow(kratosBaseUrl, requestedFlowId);

			// /self-service/login/browser - redirects to the app with flow parameter
			if (path === "/self-service/login/browser") {
				const returnTo = validateRedirectUrl(
					url.searchParams.get("return_to"),
					"http://127.0.0.1:4174/today",
				);
				const returnToUrl = new URL(returnTo);
				const redirectUrl = `${returnToUrl.origin}/auth/login?flow=${loginFlow.id}`;
				log(`Redirecting to: ${redirectUrl}`);
				res.writeHead(303, { Location: redirectUrl });
				res.end();
				return;
			}

			// /self-service/login/flows?id=xxx - returns the flow data
			if (path === "/self-service/login/flows") {
				res.writeHead(200, { "Content-Type": "application/json" });
				res.end(JSON.stringify(loginFlow));
				return;
			}

			// /self-service/login?flow=xxx - returns the flow data (for SSR)
			res.writeHead(200, { "Content-Type": "application/json" });
			res.end(JSON.stringify(loginFlow));
			return;
		}

		// Registration flow endpoints
		if (path.startsWith("/self-service/registration")) {
			const host = req.headers.host || `127.0.0.1:${KRATOS_PORT}`;
			const kratosBaseUrl = `http://${host}`;
			const requestedFlowId =
				url.searchParams.get("id") || url.searchParams.get("flow") || undefined;
			const registrationFlow = buildRegistrationFlow(
				kratosBaseUrl,
				requestedFlowId,
			);

			// /self-service/registration/browser - redirects to the app with flow parameter
			if (path === "/self-service/registration/browser") {
				const returnTo = validateRedirectUrl(
					url.searchParams.get("return_to"),
					"http://127.0.0.1:4174/today",
				);
				const returnToUrl = new URL(returnTo);
				const redirectUrl = `${returnToUrl.origin}/register?flow=${registrationFlow.id}`;
				log(`Redirecting to: ${redirectUrl}`);
				res.writeHead(303, { Location: redirectUrl });
				res.end();
				return;
			}

			// /self-service/registration/flows?id=xxx - returns the flow data
			if (path === "/self-service/registration/flows") {
				res.writeHead(200, { "Content-Type": "application/json" });
				res.end(JSON.stringify(registrationFlow));
				return;
			}

			// /self-service/registration?flow=xxx - returns the flow data (for SSR)
			res.writeHead(200, { "Content-Type": "application/json" });
			res.end(JSON.stringify(registrationFlow));
			return;
		}

		// Not found
		res.writeHead(404);
		res.end("Not Found");
	});
}
