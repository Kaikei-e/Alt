import { expect, type Locator } from "@playwright/test";

/** The article starts at the left edge, its side column stands right beside it, and the row above ends with them. */
export async function expectTextBesideRail(reader: Locator): Promise<void> {
	await expect(async () => {
		const title = await reader.getByRole("heading", { level: 1 }).boundingBox();
		const text = await reader.locator(".article-content").first().boundingBox();
		const rail = await reader.getByTestId("article-rail").boundingBox();
		const top = await reader.locator("header").first().boundingBox();
		if (!title || !text || !rail || !top) throw new Error("not laid out yet");
		expect(Math.abs(text.x - title.x)).toBeLessThanOrEqual(1);
		expect(Math.abs(top.x - title.x)).toBeLessThanOrEqual(1);
		expect(text.width).toBeLessThanOrEqual(960);
		expect(rail.x - (text.x + text.width)).toBeLessThanOrEqual(96);
		// A scroll bar and the room for a focus ring may stand between the two edges.
		expect(
			Math.abs(top.x + top.width - (rail.x + rail.width)),
		).toBeLessThanOrEqual(20);
	}).toPass({ timeout: 5000 });
}
