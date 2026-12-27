import { describe, expect, it } from "vitest";
import { buttonVariants } from "./button-variants";

const classes = (value: string) => value.split(" ");

describe("buttonVariants", () => {
	it("falls back to the default look and size", () => {
		expect(buttonVariants()).toBe(
			buttonVariants({ variant: "default", size: "default" }),
		);
		expect(buttonVariants({ variant: undefined, size: undefined })).toBe(
			buttonVariants(),
		);
		expect(classes(buttonVariants())).toEqual(
			expect.arrayContaining(["border-2", "h-9", "px-4", "text-base"]),
		);
	});

	it("lets the size's text and icon padding win over the base", () => {
		const large = classes(buttonVariants({ size: "lg" }));
		expect(large).toContain("text-lg");
		expect(large).not.toContain("text-base");
		expect(large).toContain("has-[>svg]:px-4");
	});

	it("dresses a link without the frame of a button", () => {
		const link = classes(buttonVariants({ variant: "link", size: "sm" }));
		expect(link).toEqual(
			expect.arrayContaining(["border-0", "bg-transparent", "shadow-none"]),
		);
		expect(link).not.toContain("border-2");
	});
});
