import fs from "node:fs";
import path from "node:path";
import { expect, type Locator, test } from "@playwright/test";
import {
	ACOLYTE_EXPECTED_TEXTS,
	ACOLYTE_REPORT_ID,
	mockAcolyteRoutes,
} from "./fixtures/acolyte";
import {
	AUGUR_CONVERSATION_ID,
	AUGUR_EXPECTED_TEXTS,
	mockAugurRoutes,
} from "./fixtures/augur";
import {
	MORNING_LETTER_EXPECTED_TEXTS,
	mockMorningLetterRoutes,
} from "./fixtures/morningLetter";
import {
	mockReaderRoutes,
	READER_ARTICLE,
	READER_EXPECTED_TEXTS,
	READER_PATH,
	READER_SUMMARY,
} from "./fixtures/reader";
import {
	mockSwipeRoutes,
	SWIPE_DECK_ITEMS,
	SWIPE_EXPECTED_TITLES,
} from "./fixtures/swipeDeck";
import {
	mockThemeRoutes,
	THEME_EXPECTED_TEXTS,
	THEME_ID,
	THEME_PAGE,
} from "./fixtures/themes";
import {
	mockTodayRoutes,
	TODAY_QUEUE_TITLES,
	TODAY_REVISIT_ITEMS,
} from "./fixtures/todayQueue";
import { browserFrame, frameDocument, phoneFrame } from "./frames";
import {
	CAPTURE_OUTPUT_DIR,
	CAPTURE_RAW_DIR,
	captureSurface,
	DESKTOP_CONTEXT,
	installCaptureNetworkGuard,
	PHONE_CONTEXT,
	prepareCapturePage,
} from "./helpers";

function readRawDataUri(filename: string): string {
	const filePath = path.join(CAPTURE_RAW_DIR, filename);
	return `data:image/png;base64,${fs.readFileSync(filePath).toString("base64")}`;
}

async function topOf(locator: Locator): Promise<number> {
	return Math.floor((await locator.boundingBox())?.y ?? 0);
}

async function waitForStageAssets(
	page: import("@playwright/test").Page,
): Promise<void> {
	await page.evaluate(() => document.fonts.ready);
	await expect
		.poll(() =>
			page.evaluate(() => {
				const imgs = Array.from(document.querySelectorAll("img"));
				return (
					imgs.length > 0 &&
					imgs.every((img) => img.complete && img.naturalWidth > 0)
				);
			}),
		)
		.toBe(true);
}

const STAGE_CSS = `html, body {
	margin: 0;
	padding: 0;
	background: transparent;
}
.stage {
	display: inline-block;
	padding: 32px 32px 56px;
	background: transparent;
}
.browser-window, .phone-frame {
	box-shadow: 0 18px 36px -18px rgba(0, 0, 0, 0.22);
}`;

const HERO_CSS = `html, body {
	margin: 0;
	padding: 0;
	width: 1600px;
	height: 1000px;
	overflow: hidden;
}
body {
	position: relative;
	background: #faf9f7;
}
.hero-browser {
	position: absolute;
	left: 50px;
	top: 80px;
	box-shadow:
		0 34px 70px -24px rgba(0, 0, 0, 0.26),
		0 14px 28px -14px rgba(0, 0, 0, 0.18);
}
.hero-phone {
	position: absolute;
	right: 50px;
	bottom: 60px;
	box-shadow: 0 30px 60px -20px rgba(0, 0, 0, 0.36);
}`;

const DESKTOP_FRAMES = [
	{ filename: "today-desktop.png", address: "localhost/today" },
	{
		filename: "reader-desktop.png",
		address: `localhost/articles/${READER_ARTICLE.articleId}`,
	},
	{
		filename: "gallery-desktop.png",
		address: "localhost/feeds/visual-preview",
	},
	{
		filename: "augur-desktop.png",
		address: `localhost/augur/${AUGUR_CONVERSATION_ID}`,
	},
	{
		filename: "morning-letter-desktop.png",
		address: "localhost/recap/morning-letter",
	},
	{
		filename: "acolyte-desktop.png",
		address: `localhost/acolyte/reports/${ACOLYTE_REPORT_ID}`,
	},
] as const;

const STEPS = [
	"step-pick.png",
	"step-keep.png",
	"step-collect.png",
	"step-ask.png",
] as const;

test.describe("README Screenshot Captures", () => {
	test.describe("Theme page (desktop)", () => {
		test.use(DESKTOP_CONTEXT);

		test("Theme page on desktop", async ({ page }) => {
			await prepareCapturePage(page);
			await mockThemeRoutes(page);

			await page.goto(`/knowledge/themes/${THEME_ID}`);

			await expect(
				page.getByRole("heading", { level: 1, name: THEME_PAGE.title }),
			).toBeVisible();
			await expect(page.getByTestId("theme-keypoint-row")).toHaveCount(
				THEME_PAGE.keyPoints.length,
			);
			await expect(
				page.getByTestId("theme-section-promoted-insights"),
			).toBeAttached();

			await captureSurface(page, {
				filename: "theme-desktop.png",
				contentLocator: page.getByTestId("theme-section-key-points"),
				expectedTitles: THEME_EXPECTED_TEXTS,
			});
		});
	});

	test.describe("Today (desktop)", () => {
		test.use(DESKTOP_CONTEXT);

		test("Today on desktop", async ({ page }) => {
			await prepareCapturePage(page);
			await mockTodayRoutes(page);

			await page.goto("/today");

			await expect(
				page.getByRole("heading", { level: 1, name: "Today" }),
			).toBeVisible();
			await expect(page.getByTestId("today-queue-count")).toContainText(
				"5 of 7 articles",
			);
			await expect(page.getByTestId("today-recall-row")).toHaveCount(
				TODAY_REVISIT_ITEMS.length,
			);

			await captureSurface(page, {
				filename: "today-desktop.png",
				contentLocator: page.getByTestId("today-recall-list"),
				expectedTitles: TODAY_QUEUE_TITLES,
			});
		});
	});

	test.describe("Today (phone)", () => {
		test.use(PHONE_CONTEXT);

		test("Today on phone", async ({ page }) => {
			await prepareCapturePage(page);
			await mockTodayRoutes(page);

			await page.goto("/today");

			await expect(
				page.getByRole("heading", { level: 1, name: "Today" }),
			).toBeVisible();
			await expect(
				page.getByRole("navigation", { name: "Main navigation" }),
			).toBeVisible();
			await expect(page.getByTestId("today-queue-count")).toContainText(
				"5 of 7 articles",
			);

			await captureSurface(page, {
				filename: "today-phone.png",
				contentLocator: page.getByTestId("today-queue-list"),
				expectedTitles: TODAY_QUEUE_TITLES,
			});
		});
	});

	test.describe("Reader (desktop)", () => {
		test.use(DESKTOP_CONTEXT);

		test("Reader with takeaways on desktop", async ({ page }) => {
			await prepareCapturePage(page);
			await mockReaderRoutes(page);

			await page.goto(READER_PATH);

			await expect(page.getByTestId("article-rail")).toBeVisible();
			await expect(page.getByTestId("article-takeaway-list")).toBeVisible();

			await page.getByTestId("summarize-button").click();
			await expect(page.getByTestId("ai-summary")).toContainText(
				READER_SUMMARY,
			);

			await captureSurface(page, {
				filename: "reader-desktop.png",
				contentLocator: page.getByTestId("article-capture-bar"),
				expectedTitles: READER_EXPECTED_TEXTS,
			});
		});
	});

	test.describe("Gallery (desktop)", () => {
		test.use(DESKTOP_CONTEXT);

		test("Gallery on desktop", async ({ page }) => {
			await prepareCapturePage(page);
			await mockSwipeRoutes(page);

			await page.goto("/feeds/visual-preview");

			const images = page.getByTestId("tile-image");
			await expect(images.first()).toBeVisible();
			await expect
				.poll(() =>
					images.evaluateAll((els) =>
						els.every(
							(el) =>
								el instanceof HTMLImageElement &&
								el.complete &&
								el.naturalWidth > 0,
						),
					),
				)
				.toBe(true);

			await captureSurface(page, {
				filename: "gallery-desktop.png",
				contentLocator: images.first(),
				expectedTitles: SWIPE_DECK_ITEMS.map((item) => item.title),
			});
		});
	});

	test.describe("Ask Augur (desktop)", () => {
		test.use(DESKTOP_CONTEXT);

		test("Ask Augur on desktop", async ({ page }) => {
			await prepareCapturePage(page);
			await mockAugurRoutes(page);

			await page.goto(`/augur/${AUGUR_CONVERSATION_ID}`);

			await expect(page.locator(".citation-rail")).toBeVisible();
			// A saved conversation opens at its end; the picture starts at the first question.
			await page.locator(".augur-thread").evaluate((thread) => {
				thread.scrollTop = 0;
			});

			await captureSurface(page, {
				filename: "augur-desktop.png",
				contentLocator: page.locator(".citation-rail"),
				expectedTitles: AUGUR_EXPECTED_TEXTS,
			});
		});
	});

	test.describe("Morning Letter (desktop)", () => {
		test.use(DESKTOP_CONTEXT);

		test("Morning Letter on desktop", async ({ page }) => {
			await prepareCapturePage(page);
			await mockMorningLetterRoutes(page);

			await page.goto("/recap/morning-letter");

			const letter = page.getByRole("article").first();
			await expect(letter).toBeVisible();

			await captureSurface(page, {
				filename: "morning-letter-desktop.png",
				contentLocator: letter,
				expectedTitles: MORNING_LETTER_EXPECTED_TEXTS,
			});
		});
	});

	test.describe("Acolyte Report (desktop)", () => {
		test.use(DESKTOP_CONTEXT);

		test("Acolyte report detail on desktop", async ({ page }) => {
			await prepareCapturePage(page);
			await mockAcolyteRoutes(page);

			await page.goto(`/acolyte/reports/${ACOLYTE_REPORT_ID}`);

			await expect(page.getByRole("heading", { level: 1 })).toBeVisible();

			await captureSurface(page, {
				filename: "acolyte-desktop.png",
				contentLocator: page.getByRole("region", { name: "Executive summary" }),
				expectedTitles: ACOLYTE_EXPECTED_TEXTS,
			});
		});
	});

	test.describe("Steps (phone width)", () => {
		// Wide enough to be read at its own size beside a paragraph.
		test.use({ ...PHONE_CONTEXT, viewport: { width: 393, height: 640 } });
		const NAV = 60;

		test("Pick", async ({ page }) => {
			await page.setViewportSize({ width: 393, height: 580 });
			await prepareCapturePage(page);
			await mockSwipeRoutes(page);
			await page.goto("/today");
			await page
				.getByRole("navigation", { name: "Main navigation" })
				.getByRole("link", { name: "Swipe" })
				.click();
			const card = page.getByTestId("visual-preview-card");
			await page.getByTestId("swipe-pass-button").click();
			await expect(
				card.getByRole("heading", { name: READER_ARTICLE.title }),
			).toBeVisible();
			await expect(card.getByTestId("thumbnail-image")).toBeVisible();
			await captureSurface(page, {
				filename: "step-pick.png",
				contentLocator: card,
				expectedTitles: SWIPE_EXPECTED_TITLES,
				minVisibleTitles: 1,
			});
		});

		test("Keep", async ({ page }) => {
			await prepareCapturePage(page);
			await mockReaderRoutes(page);
			await page.goto(READER_PATH);
			const takeaways = page.getByTestId("article-takeaway-list");
			await expect(takeaways).toBeVisible();
			await page.getByText("We changed one rule").evaluate((paragraph) => {
				const { top } = paragraph.getBoundingClientRect();
				window.scrollTo(0, top + scrollY - 64);
			});
			const next = await topOf(
				page.getByText("Surprise", { exact: true }).first(),
			);
			await captureSurface(page, {
				filename: "step-keep.png",
				contentLocator: takeaways,
				expectedTitles: READER_EXPECTED_TEXTS,
				minVisibleTitles: 2,
				clip: { x: 0, y: 0, width: 393, height: next - 18 },
			});
		});

		test("Collect", async ({ page }) => {
			await prepareCapturePage(page);
			await mockThemeRoutes(page);
			await page.goto(`/knowledge/themes/${THEME_ID}`);
			const next = await topOf(page.getByTestId("theme-keypoint-row").nth(1));
			await captureSurface(page, {
				filename: "step-collect.png",
				contentLocator: page.getByTestId("theme-section-key-points"),
				expectedTitles: THEME_EXPECTED_TEXTS,
				clip: { x: 0, y: 0, width: 393, height: next - 4 },
			});
		});

		test("Ask", async ({ page }) => {
			await prepareCapturePage(page);
			await mockAugurRoutes(page);
			await page.goto(`/augur/${AUGUR_CONVERSATION_ID}`);
			const thread = page.locator(".augur-thread");
			await expect(thread).toBeVisible();
			await thread.evaluate((element) => {
				element.scrollTop = 0;
			});
			await captureSurface(page, {
				filename: "step-ask.png",
				contentLocator: thread,
				expectedTitles: AUGUR_EXPECTED_TEXTS,
				minVisibleTitles: 2,
				clip: { x: 0, y: 0, width: 393, height: 640 - NAV },
			});
		});
	});

	test.describe("Frame Composition", () => {
		test.describe("Desktop frames", () => {
			test.use({
				viewport: { width: 1600, height: 1200 },
				deviceScaleFactor: 2,
				colorScheme: "light",
				contextOptions: { reducedMotion: "reduce" },
				locale: "en-US",
				timezoneId: "UTC",
			});

			for (const entry of DESKTOP_FRAMES) {
				test(`Compose browser frame for ${entry.filename}`, async ({
					page,
				}) => {
					await installCaptureNetworkGuard(page);

					const html = frameDocument({
						body: `<div class="stage">${browserFrame({
							src: readRawDataUri(entry.filename),
							address: entry.address,
							width: 1440,
						})}</div>`,
						extraCss: STAGE_CSS,
					});
					await page.setContent(html);
					await waitForStageAssets(page);

					fs.mkdirSync(CAPTURE_OUTPUT_DIR, { recursive: true });
					await page.locator(".stage").screenshot({
						path: path.join(CAPTURE_OUTPUT_DIR, entry.filename),
						omitBackground: true,
						animations: "disabled",
					});
				});
			}
		});

		test.describe("Step frames", () => {
			test.use({ viewport: { width: 500, height: 800 }, deviceScaleFactor: 3 });

			for (const filename of STEPS) {
				test(`Outline ${filename}`, async ({ page }) => {
					await installCaptureNetworkGuard(page);
					await page.setContent(
						`<style>body{margin:0}img{display:block;box-sizing:border-box;width:393px;border:1px solid #c8c8c8}</style><img src="${readRawDataUri(filename)}" alt="">`,
					);
					await waitForStageAssets(page);
					fs.mkdirSync(CAPTURE_OUTPUT_DIR, { recursive: true });
					await page.locator("img").screenshot({
						path: path.join(CAPTURE_OUTPUT_DIR, filename),
						animations: "disabled",
					});
				});
			}
		});
	});

	test.describe("Hero Composition", () => {
		test.use({
			viewport: { width: 1600, height: 1000 },
			deviceScaleFactor: 2,
			colorScheme: "light",
			contextOptions: { reducedMotion: "reduce" },
			locale: "en-US",
			timezoneId: "UTC",
		});

		test("Compose hero image from desktop and phone captures", async ({
			page,
		}) => {
			await installCaptureNetworkGuard(page);

			const themeDataUri = readRawDataUri("theme-desktop.png");
			const todayDataUri = readRawDataUri("today-phone.png");

			const html = frameDocument({
				body: `${browserFrame({
					src: themeDataUri,
					address: `localhost/knowledge/themes/${THEME_ID}`,
					width: 1220,
					className: "hero-browser",
				})}
${phoneFrame({
	src: todayDataUri,
	screenWidth: 270,
	className: "hero-phone",
})}`,
				extraCss: HERO_CSS,
			});
			await page.setContent(html);
			await waitForStageAssets(page);

			const phoneBox = await page.locator(".phone-frame").boundingBox();
			expect(phoneBox).not.toBeNull();
			if (phoneBox) {
				expect(phoneBox.x).toBeGreaterThanOrEqual(0);
				expect(phoneBox.y).toBeGreaterThanOrEqual(0);
				expect(phoneBox.x + phoneBox.width).toBeLessThanOrEqual(1600);
				expect(phoneBox.y + phoneBox.height).toBeLessThanOrEqual(1000);
			}

			fs.mkdirSync(CAPTURE_OUTPUT_DIR, { recursive: true });
			await page.screenshot({
				path: path.join(CAPTURE_OUTPUT_DIR, "hero.png"),
				fullPage: false,
				animations: "disabled",
			});
		});
	});
});
