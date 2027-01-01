import { describe, expect, it } from "vitest";
import { buttonVariants } from "./button-variants";

describe("buttonVariants", () => {
	it("falls back to the default look and size", () => {
		expect(buttonVariants()).toBe("a-btn");
		expect(buttonVariants({ variant: undefined, size: undefined })).toBe(
			buttonVariants(),
		);
	});

	it("dresses a link without the frame of a button", () => {
		expect(buttonVariants({ variant: "link", size: "sm" })).toBe(
			"a-btn a-btn--quiet",
		);
	});
});
