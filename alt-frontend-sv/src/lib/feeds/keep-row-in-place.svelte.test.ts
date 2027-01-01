import { afterEach, describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { keepRowInPlace } from "./keep-row-in-place";

const frames = async (count = 4) => {
	for (let i = 0; i < count; i++) await new Promise(requestAnimationFrame);
};

describe("keepRowInPlace", () => {
	let stop: () => void = () => {};
	const list = document.createElement("div");

	afterEach(() => {
		stop();
		list.remove();
		window.scrollTo(0, 0);
	});

	async function turnAt(scrollY: number) {
		await page.viewport(1000, 600);
		list.innerHTML = '<p style="height:60px">A row</p>'.repeat(60);
		document.body.append(list);
		stop = keepRowInPlace(() => [...list.children] as HTMLElement[]);
		await frames();
		window.scrollTo(0, scrollY);
		await frames();
		await page.viewport(700, 600);
		await frames();
	}

	it("puts back a scroll that nobody asked for after a change of width", async () => {
		await turnAt(800);
		window.scrollBy(0, 200);
		await frames();
		expect(window.scrollY).toBe(800);
	});

	it("gives way to a finger that was already down when the width changed", async () => {
		await turnAt(800);
		window.dispatchEvent(new Event("touchmove"));
		window.scrollBy(0, 200);
		await frames();
		expect(window.scrollY).toBe(1000);
	});
});
