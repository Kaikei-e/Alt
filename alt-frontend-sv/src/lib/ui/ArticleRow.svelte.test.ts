import { describe, expect, it } from "vitest";
import "../../routes/layout.css";

describe("the lines between rows", () => {
	it.each([
		["side by side", (row: string) => row],
		["in list items", (row: string) => `<li>${row}</li>`],
	])("stand between rows and not under the last one, %s", (_name, wrap) => {
		const list = document.createElement("ul");
		list.innerHTML = Array.from({ length: 3 }, () =>
			wrap('<button type="button" class="a-row">A row</button>'),
		).join("");
		document.body.append(list);
		const lines = Array.from(
			list.querySelectorAll(".a-row"),
			(row) => getComputedStyle(row).borderBottomWidth,
		);
		list.remove();
		expect(lines).toEqual(["1px", "1px", "0px"]);
	});
});
