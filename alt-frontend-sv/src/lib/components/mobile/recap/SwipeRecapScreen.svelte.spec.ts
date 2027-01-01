import { tick } from "svelte";
import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { RecapGenre } from "#lib/schema/recap.js";
import { assertDefined } from "#lib/test-utils/assert.js";
import "../../../../routes/layout.css";
import SwipeRecapScreen from "./SwipeRecapScreen.svelte";

const genre = (name: string): RecapGenre => ({
	genre: name,
	summary: `${name} in brief.`,
	topTerms: [],
	articleCount: 3,
	clusterCount: 1,
	evidenceLinks: [],
	bullets: [`${name} bullet`],
});

const frontGenre = () =>
	Array.from(document.querySelectorAll(".genre-title"))
		.find((title) => !title.closest("[inert]"))
		?.textContent?.trim();

async function flick(direction: "left" | "right") {
	const pile = assertDefined(document.querySelector(".card-container"));
	const box = pile.getBoundingClientRect();
	const clientX = box.x + box.width / 2;
	const clientY = box.y + box.height / 2;
	const touched = assertDefined(document.elementFromPoint(clientX, clientY));
	const send = (type: string, x: number) =>
		touched.dispatchEvent(
			new PointerEvent(type, {
				bubbles: true,
				pointerId: 7,
				clientX: x,
				clientY,
			}),
		);
	const end = clientX + (direction === "left" ? -120 : 120);
	send("pointerdown", clientX);
	send("pointermove", end);
	send("pointerup", end);
	await tick();
}

describe("SwipeRecapScreen", () => {
	it("shows the next genre as soon as the finger lifts, and takes the next flick at once", async () => {
		await render(SwipeRecapScreen, {
			props: { genres: ["alpha", "beta", "gamma"].map(genre) },
		});

		await flick("left");
		expect(frontGenre()).toBe("Beta");
		await flick("left");
		expect(frontGenre()).toBe("Gamma");
		await flick("right");
		expect(frontGenre()).toBe("Beta");

		await expect.element(page.getByTestId("swipe-recap-card")).toBeVisible();
		expect(frontGenre()).toBe("Beta");
	});

	it("lets the only genre fall back into place", async () => {
		await render(SwipeRecapScreen, { props: { genres: [genre("alpha")] } });
		const card = page.getByTestId("swipe-recap-card").element();
		const restX = card.getBoundingClientRect().x;

		await flick("left");

		expect(frontGenre()).toBe("Alpha");
		await expect
			.poll(() => Math.round(card.getBoundingClientRect().x))
			.toBe(Math.round(restX));
	});

	it("scrolls with a finger up and down, and swipes sideways", async () => {
		await render(SwipeRecapScreen, { props: { genres: [genre("alpha")] } });

		const card = page.getByTestId("swipe-recap-card").element();
		expect(getComputedStyle(card).touchAction).toBe("pan-y");
	});
});
