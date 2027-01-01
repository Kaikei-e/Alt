import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPressHold } from "./press-hold.js";

describe("createPressHold", () => {
	let list: HTMLDivElement;
	let button: HTMLButtonElement;
	let hold: ReturnType<typeof createPressHold>;
	const pressed = vi.fn();

	const wait = (ms: number) =>
		new Promise((resolve) => setTimeout(resolve, ms));

	beforeEach(() => {
		pressed.mockReset();
		hold = createPressHold();
		list = document.createElement("div");
		list.addEventListener("click", hold.drop, { capture: true });
		button = document.createElement("button");
		button.addEventListener("click", pressed);
		list.append(button);
		document.body.append(list);
	});

	afterEach(() => list.remove());

	it("lets presses through while no row has gone", () => {
		button.click();
		expect(pressed).toHaveBeenCalledTimes(1);
	});

	it("drops presses for 500 ms after a row has gone, then lets them through", async () => {
		hold.start();
		button.click();
		await wait(300);
		button.click();
		expect(pressed).not.toHaveBeenCalled();

		await wait(260);
		button.click();
		expect(pressed).toHaveBeenCalledTimes(1);
	});

	it("says it is held for 500 ms without dropping anything by itself", async () => {
		const arrival = createPressHold();
		expect(arrival.held()).toBe(false);
		arrival.start();
		expect(arrival.held()).toBe(true);
		button.click();
		expect(pressed).toHaveBeenCalledTimes(1);

		await wait(560);
		expect(arrival.held()).toBe(false);
	});

	it("does not follow a link that slid under the finger", () => {
		hold.start();
		const press = new MouseEvent("click", { bubbles: true, cancelable: true });
		button.dispatchEvent(press);
		expect(press.defaultPrevented).toBe(true);
	});
});
