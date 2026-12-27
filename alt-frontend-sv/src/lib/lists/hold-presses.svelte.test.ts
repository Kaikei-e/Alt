import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { holdPresses } from "./hold-presses.js";

describe("holdPresses", () => {
	let list: HTMLDivElement;
	let button: HTMLButtonElement;
	const pressed = vi.fn();
	let action: ReturnType<typeof holdPresses>;

	const wait = (ms: number) =>
		new Promise((resolve) => setTimeout(resolve, ms));

	beforeEach(() => {
		pressed.mockReset();
		list = document.createElement("div");
		button = document.createElement("button");
		button.addEventListener("click", pressed);
		list.append(button);
		document.body.append(list);
		action = holdPresses(list, 3);
	});

	afterEach(() => {
		action.destroy();
		list.remove();
	});

	it("lets presses through while no row has gone", () => {
		button.click();
		action.update(4);
		button.click();
		expect(pressed).toHaveBeenCalledTimes(2);
	});

	it("drops presses for 500 ms after a row has gone, then lets them through", async () => {
		action.update(2);
		button.click();
		await wait(300);
		button.click();
		expect(pressed).not.toHaveBeenCalled();

		await wait(260);
		button.click();
		expect(pressed).toHaveBeenCalledTimes(1);
	});

	it("does not follow a link that slid under the finger", () => {
		action.update(2);
		const press = new MouseEvent("click", { bubbles: true, cancelable: true });
		button.dispatchEvent(press);
		expect(press.defaultPrevented).toBe(true);
	});
});
