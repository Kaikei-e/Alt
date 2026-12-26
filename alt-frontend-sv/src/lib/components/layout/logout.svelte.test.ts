import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/state", () => ({
	page: {
		url: new URL("http://localhost/today"),
		data: { userRole: "user" },
	},
}));

import Sidebar from "#lib/components/desktop/layout/Sidebar.svelte";
import MobileMenuPage from "#lib/components/mobile/MobileMenuPage.svelte";
import { ReadingSurface } from "#lib/gen/alt/reading/v1/reading_pb.js";
import { attachWindowReadingSession } from "#lib/reading/instrumentation.js";

const RECENT_QUERIES = "knowledge-home-recent-queries";
const ENDPOINT = "https://push.test/this-browser";
const DELETE_RPC = "/api/v2/alt.push.v1.PushService/DeleteSubscription";
const READING_RPC = "/api/v2/alt.reading.v1.ReadingService/RecordReadingEvents";

const never = () => new Promise<never>(() => {});

let unsubscribe = vi.fn(async () => true);
let sentTo: string[] = [];
/** What had already happened when the logout form was sent. */
let submitted: { action: string; method: string; after: string[] }[] = [];

function browserSubscribed() {
	vi.spyOn(navigator.serviceWorker, "getRegistration").mockResolvedValue({
		pushManager: {
			getSubscription: async () => ({
				endpoint: ENDPOINT,
				unsubscribe,
				toJSON: () => ({ endpoint: ENDPOINT }),
			}),
		},
	} as unknown as ServiceWorkerRegistration);
}

function serverAnswers(answer: () => Promise<Response>) {
	vi.stubGlobal(
		"fetch",
		vi.fn(async (input: RequestInfo | URL) => {
			sentTo.push(new URL(String(input), window.location.href).pathname);
			return answer();
		}),
	);
}

const deleted = async () =>
	new Response("{}", { headers: { "content-type": "application/json" } });

async function openSidebarSettings() {
	await render(Sidebar);
	await page.getByRole("button", { name: "Settings" }).click();
}

describe("Log out", () => {
	beforeEach(() => {
		unsubscribe = vi.fn(async () => true);
		sentTo = [];
		submitted = [];
		vi.spyOn(HTMLFormElement.prototype, "submit").mockImplementation(function (
			this: HTMLFormElement,
		) {
			submitted.push({
				action: new URL(this.action).pathname,
				method: this.method,
				after: [
					...sentTo,
					...(unsubscribe.mock.calls.length > 0 ? ["unsubscribe"] : []),
				],
			});
		});
		serverAnswers(deleted);
		vi.spyOn(navigator.serviceWorker, "getRegistration").mockResolvedValue(
			undefined,
		);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		vi.restoreAllMocks();
		localStorage.clear();
	});

	it.each([
		["the desktop sidebar", openSidebarSettings],
		["the mobile menu", async () => void (await render(MobileMenuPage))],
	])("is offered in %s and posts to /logout", async (_where, open) => {
		await open();

		await page.getByRole("button", { name: "Log out" }).click();

		await vi.waitFor(() => expect(submitted).toHaveLength(1));
		expect(submitted[0]).toMatchObject({ action: "/logout", method: "post" });
	});

	it("ends this browser's notifications on both sides while the session is still valid", async () => {
		browserSubscribed();
		await openSidebarSettings();

		await page.getByRole("button", { name: "Log out" }).click();

		await vi.waitFor(() => expect(submitted).toHaveLength(1));
		expect(submitted[0]?.after).toEqual([DELETE_RPC, "unsubscribe"]);
	});

	it("records what was being read while the session is still valid", async () => {
		const detach = attachWindowReadingSession({
			articleId: "01938e82-7c00-7a7b-9b10-000000000001",
			surface: ReadingSurface.GALLERY,
			bodyElement: document.body,
			endSentinel: document.body,
		});
		await openSidebarSettings();

		await page.getByRole("button", { name: "Log out" }).click();

		await vi.waitFor(() => expect(submitted).toHaveLength(1));
		expect(submitted[0]?.after).toEqual([READING_RPC]);
		detach?.();
	});

	it("says so when this browser's notifications could not be ended", async () => {
		const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
		browserSubscribed();
		serverAnswers(async () => new Response("", { status: 500 }));
		unsubscribe.mockRejectedValue(new Error("no"));
		await openSidebarSettings();

		await page.getByRole("button", { name: "Log out" }).click();

		await vi.waitFor(() => expect(submitted).toHaveLength(1));
		expect(warn).toHaveBeenCalled();
	});

	it("leaves no search history for the next reader", async () => {
		localStorage.setItem(RECENT_QUERIES, JSON.stringify(["private query"]));
		await openSidebarSettings();

		await page.getByRole("button", { name: "Log out" }).click();

		await vi.waitFor(() => expect(submitted).toHaveLength(1));
		expect(localStorage.getItem(RECENT_QUERIES)).toBeNull();
	});

	it.each([
		[
			"the server refuses",
			async () => new Response("", { status: 500 }),
			async () => true,
		],
		["the browser refuses", deleted, () => Promise.reject(new Error("no"))],
		["nothing answers", never, never],
	])("still logs out when %s", async (_case, server, browser) => {
		browserSubscribed();
		serverAnswers(server);
		unsubscribe.mockImplementation(browser);
		await openSidebarSettings();

		await page.getByRole("button", { name: "Log out" }).click();

		await vi.waitFor(() => expect(submitted).toHaveLength(1), 5_000);
		expect(submitted[0]?.after).toEqual([DELETE_RPC, "unsubscribe"]);
	});

	it("ends notifications and reading even when the browser refuses its storage", async () => {
		const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
		vi.spyOn(Storage.prototype, "clear").mockImplementation(() => {
			throw new DOMException("denied", "SecurityError");
		});
		browserSubscribed();
		await openSidebarSettings();

		await page.getByRole("button", { name: "Log out" }).click();

		await vi.waitFor(() => expect(submitted).toHaveLength(1));
		expect(submitted[0]?.after).toEqual([DELETE_RPC, "unsubscribe"]);
		expect(warn).toHaveBeenCalled();
	});

	it("waits for the reading events when notifications fail at once", async () => {
		vi.spyOn(console, "warn").mockImplementation(() => {});
		vi.mocked(navigator.serviceWorker.getRegistration).mockRejectedValue(
			new Error("no"),
		);
		const answer = Promise.withResolvers<Response>();
		serverAnswers(() => answer.promise);
		const detach = attachWindowReadingSession({
			articleId: "01938e82-7c00-7a7b-9b10-000000000001",
			surface: ReadingSurface.GALLERY,
			bodyElement: document.body,
			endSentinel: document.body,
		});
		await openSidebarSettings();

		await page.getByRole("button", { name: "Log out" }).click();
		await vi.waitFor(() => expect(sentTo).toEqual([READING_RPC]));
		await new Promise((resolve) => setTimeout(resolve, 100));
		expect(submitted).toHaveLength(0);

		answer.resolve(await deleted());
		await vi.waitFor(() => expect(submitted).toHaveLength(1));
		detach?.();
	});

	it("still logs out when the browser does not answer about its registration", async () => {
		vi.mocked(navigator.serviceWorker.getRegistration).mockImplementation(
			never,
		);
		await openSidebarSettings();

		await page.getByRole("button", { name: "Log out" }).click();

		await vi.waitFor(() => expect(submitted).toHaveLength(1), 5_000);
	});

	it("logs out once when pressed twice", async () => {
		browserSubscribed();
		const answer = Promise.withResolvers<Response>();
		serverAnswers(() => answer.promise);
		await openSidebarSettings();
		const logout = page.getByRole("button", { name: "Log out" });

		await logout.click();
		await logout.click();
		answer.resolve(await deleted());

		await vi.waitFor(() => expect(submitted).toHaveLength(1));
		expect(sentTo).toEqual([DELETE_RPC]);
	});
});
