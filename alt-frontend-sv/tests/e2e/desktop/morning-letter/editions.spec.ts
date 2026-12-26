import type { Page, Route } from "@playwright/test";
import { CONNECT_RPC_PATHS } from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillConnectError, fulfillJson } from "../../utils/mockHelpers";

function edition(targetDate: string, lead: string, previous?: string) {
	return {
		id: `letter-${targetDate}`,
		targetDate,
		editionTimezone: "Asia/Tokyo",
		body: {
			lead,
			...(previous && {
				previousLetterRef: {
					id: `letter-${previous}`,
					targetDate: previous,
					throughLine: "Compilers got faster.",
				},
			}),
		},
	};
}

const LATEST = edition("2026-04-07", "Databases got smaller.", "2026-04-06");
const PREVIOUS = edition("2026-04-06", "Linkers got quicker.");

/** A request that stays open until the test lets it go. */
function held() {
	let release = () => {};
	const until = new Promise<void>((resolve) => {
		release = resolve;
	});
	return { until, release: () => release() };
}

/** Lets a held answer arrive and the page react to it. */
async function deliverLate(page: Page, rpc: string, release: () => void) {
	const answer = page.waitForResponse((response) =>
		response.url().endsWith(rpc),
	);
	release();
	await (await answer).finished();
	await page.evaluate(
		() =>
			new Promise((resolve) =>
				requestAnimationFrame(() => requestAnimationFrame(resolve)),
			),
	);
}

const requestedDate = (route: Route): string =>
	route.request().postDataJSON().targetDate;

const latestLead = (page: Page) => page.getByText("Databases got smaller.");
const previousLead = (page: Page) => page.getByText("Linkers got quicker.");
const previousEdition = (page: Page) =>
	page.getByRole("button", { name: /^2026-04-06/ });
const loadError = (page: Page) =>
	page
		.getByRole("alert")
		.filter({ hasText: "Could not load the Morning Letter." });

test.describe("Desktop Morning Letter editions", () => {
	test.beforeEach(async ({ page }) => {
		await page.route(CONNECT_RPC_PATHS.morningLetterGetLatest, (route) =>
			fulfillJson(route, { letter: LATEST }),
		);
		await page.route(CONNECT_RPC_PATHS.morningLetterGetByDate, (route) =>
			fulfillJson(route, {
				letter: requestedDate(route) === "2026-04-06" ? PREVIOUS : LATEST,
			}),
		);
	});

	test("opens the previous edition, and Back returns to the one before", async ({
		page,
		desktopMorningLetterPage,
	}) => {
		await desktopMorningLetterPage.goto();
		await expect(latestLead(page)).toBeVisible();

		await previousEdition(page).click();
		await expect(page).toHaveURL(/date=2026-04-06/);
		await expect(previousLead(page)).toBeVisible();
		await expect(latestLead(page)).toHaveCount(0);
		await expect(desktopMorningLetterPage.pageTitle).toContainText("2026-4-6");

		await page.goBack();
		await expect(latestLead(page)).toBeVisible();
		await expect(previousLead(page)).toHaveCount(0);
	});

	test("says the previous edition could not be loaded, and Retry loads it", async ({
		page,
		desktopMorningLetterPage,
	}) => {
		let failing = true;
		await page.route(CONNECT_RPC_PATHS.morningLetterGetByDate, (route) =>
			failing
				? fulfillConnectError(route, "upstream")
				: fulfillJson(route, { letter: PREVIOUS }),
		);
		await desktopMorningLetterPage.goto();
		await previousEdition(page).click();

		await expect(loadError(page)).toBeVisible();
		await expect(latestLead(page)).toHaveCount(0);

		failing = false;
		await loadError(page).getByRole("button", { name: "Retry" }).click();
		await expect(previousLead(page)).toBeVisible();
		await expect(loadError(page)).toHaveCount(0);
	});

	test("says there is no edition for a date without one", async ({
		page,
		desktopMorningLetterPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.morningLetterGetByDate, (route) =>
			fulfillConnectError(route, "no letter", "not_found", 404),
		);
		await desktopMorningLetterPage.goto();
		await previousEdition(page).click();

		await expect(page.getByText("No Edition For 2026-04-06")).toBeVisible();
		await expect(latestLead(page)).toHaveCount(0);
	});

	test("asks once when the first load fails, and once more on Retry", async ({
		page,
		desktopMorningLetterPage,
	}) => {
		let requests = 0;
		await page.route(CONNECT_RPC_PATHS.morningLetterGetLatest, (route) => {
			requests += 1;
			return requests === 1
				? fulfillConnectError(route, "upstream")
				: fulfillJson(route, { letter: LATEST });
		});
		await desktopMorningLetterPage.goto();

		await expect(loadError(page)).toBeVisible();
		expect(requests).toBe(1);

		await loadError(page).getByRole("button", { name: "Retry" }).click();
		await expect(latestLead(page)).toBeVisible();
		expect(requests).toBe(2);
	});

	test("does not report the sources of an edition the reader has left", async ({
		page,
		desktopMorningLetterPage,
	}) => {
		const latestSources = held();
		await page.route(
			CONNECT_RPC_PATHS.morningLetterGetSources,
			async (route) => {
				if (route.request().postDataJSON().letterId === LATEST.id) {
					await latestSources.until;
					return fulfillConnectError(route, "upstream");
				}
				return fulfillJson(route, { sources: [] });
			},
		);
		await desktopMorningLetterPage.goto();
		await previousEdition(page).click();
		await expect(previousLead(page)).toBeVisible();

		await deliverLate(page, "/GetLetterSources", latestSources.release);

		await expect(previousLead(page)).toBeVisible();
		await expect(page.getByText("Could not load sources.")).toHaveCount(0);
	});

	for (const late of ["failure", "letter"]) {
		test(`keeps the edition the reader went back to when Retry brings a late ${late}`, async ({
			page,
			desktopMorningLetterPage,
		}) => {
			const retried = held();
			let requests = 0;
			await page.route(
				CONNECT_RPC_PATHS.morningLetterGetByDate,
				async (route) => {
					requests += 1;
					if (requests === 1) return fulfillConnectError(route, "upstream");
					await retried.until;
					return late === "failure"
						? fulfillConnectError(route, "upstream")
						: fulfillJson(route, { letter: PREVIOUS });
				},
			);
			await desktopMorningLetterPage.goto();
			await previousEdition(page).click();
			await loadError(page).getByRole("button", { name: "Retry" }).click();
			await page.goBack();
			await expect(latestLead(page)).toBeVisible();

			await deliverLate(page, "/GetLetterByDate", retried.release);

			await expect(latestLead(page)).toBeVisible();
			await expect(loadError(page)).toHaveCount(0);
		});
	}

	test("stays on the edition the reader went back to when a letter is ready late", async ({
		page,
		desktopMorningLetterPage,
	}) => {
		const generated = held();
		await page.route(CONNECT_RPC_PATHS.morningLetterGetByDate, (route) =>
			fulfillConnectError(route, "no letter", "not_found", 404),
		);
		await page.route(
			CONNECT_RPC_PATHS.morningLetterRegenerate,
			async (route) => {
				await generated.until;
				return fulfillJson(route, {
					letter: edition("2026-04-08", "Kernels got calmer."),
					regenerated: true,
				});
			},
		);
		await desktopMorningLetterPage.goto();
		await previousEdition(page).click();
		await page.getByRole("button", { name: "Generate today's letter" }).click();
		await expect(
			page.getByRole("button", { name: "Composing…" }),
		).toBeVisible();
		await page.goBack();
		await expect(latestLead(page)).toBeVisible();

		await deliverLate(page, "/RegenerateLatest", generated.release);

		await expect(latestLead(page)).toBeVisible();
		await expect(page).not.toHaveURL(/date=/);
	});

	test("keeps a freshly generated letter when loading it by its date fails", async ({
		page,
		desktopMorningLetterPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.morningLetterGetLatest, (route) =>
			fulfillConnectError(route, "no letter", "not_found", 404),
		);
		await page.route(CONNECT_RPC_PATHS.morningLetterGetByDate, (route) =>
			fulfillConnectError(route, "upstream"),
		);
		await page.route(CONNECT_RPC_PATHS.morningLetterRegenerate, (route) =>
			fulfillJson(route, { letter: LATEST, regenerated: true }),
		);
		await desktopMorningLetterPage.goto();
		await page.getByRole("button", { name: "Generate today's letter" }).click();

		await expect(page).toHaveURL(/date=2026-04-07/);
		await expect(latestLead(page)).toBeVisible();
		await expect(loadError(page)).toHaveCount(0);
	});
});
