import { expect, it } from "vitest";
import "../routes/layout.css";

/** Relative luminance as WCAG 2.2 defines it. */
function luminance(rgb: string): number {
	const [r = 0, g = 0, b = 0] = (rgb.match(/[\d.]+/g) ?? [])
		.slice(0, 3)
		.map((part) => Number(part) / 255)
		.map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
	return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

const colorOf = (name: string) => {
	const probe = document.createElement("p");
	probe.style.color = "rgb(1, 2, 3)";
	const inner = probe.appendChild(document.createElement("span"));
	inner.style.color = `var(${name})`;
	document.body.append(probe);
	const { color } = getComputedStyle(inner);
	probe.remove();
	return color;
};

it.each(["--accent-primary", "--alt-text-secondary"])(
	"gives text in %s a colour that reads on every surface",
	(name) => {
		const text = colorOf(name);
		expect(text).not.toBe("rgb(1, 2, 3)");
		for (const surface of ["--surface-bg", "--surface-2", "--surface-hover"]) {
			const contrast =
				(luminance(colorOf(surface)) + 0.05) / (luminance(text) + 0.05);
			expect(contrast).toBeGreaterThanOrEqual(4.5);
		}
	},
);

it("gives a border in --border-color the colour of the other borders", () => {
	expect(colorOf("--border-color")).toBe(colorOf("--surface-border"));
});
