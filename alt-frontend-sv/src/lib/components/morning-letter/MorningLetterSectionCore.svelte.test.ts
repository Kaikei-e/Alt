import { describe, expect, it } from "vitest";
import { render } from "vitest-browser-svelte";
import type { MorningLetterSection } from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import MorningLetterSectionCore from "./MorningLetterSectionCore.svelte";

function makeSection(
	overrides: Partial<MorningLetterSection> = {},
): MorningLetterSection {
	return {
		$typeName: "alt.morning_letter.v2.MorningLetterSection",
		key: "top3",
		title: "Top Stories",
		bullets: ["First bullet point", "Second bullet point"],
		genre: "",
		narrative: "Overnight developments across distributed systems.",
		whyReasons: [
			{
				$typeName: "alt.morning_letter.v2.WhyReason",
				code: "in_weekly_recap",
				refId: "",
				tag: "",
			},
			{
				$typeName: "alt.morning_letter.v2.WhyReason",
				code: "tag_hotspot",
				refId: "",
				tag: "rust",
			},
		],
		...overrides,
	};
}

describe("MorningLetterSectionCore", () => {
	it("renders WhySurfacedBadge when whyReasons length matches bullets 1:1 and omits when mismatched", async () => {
		const { container, unmount } = await render(MorningLetterSectionCore, {
			props: {
				section: makeSection(),
			},
		});

		expect(container.querySelectorAll(".section-bullet-why")).toHaveLength(2);
		await unmount();

		const { container: mismatchedContainer } = await render(
			MorningLetterSectionCore,
			{
				props: {
					section: makeSection({
						bullets: ["First bullet", "Second bullet"],
						whyReasons: [
							{
								$typeName: "alt.morning_letter.v2.WhyReason",
								code: "in_weekly_recap",
								refId: "",
								tag: "",
							},
						],
					}),
				},
			},
		);

		expect(
			mismatchedContainer.querySelectorAll(".section-bullet-why"),
		).toHaveLength(0);
	});

	it("renders section narrative", async () => {
		const { container } = await render(MorningLetterSectionCore, {
			props: {
				section: makeSection({
					narrative: "Editorial synthesis of the morning wire.",
				}),
			},
		});

		const narrative = container.querySelector(
			'[data-role="section-narrative"]',
		);
		expect(narrative).not.toBeNull();
		expect(narrative?.textContent?.trim()).toBe(
			"Editorial synthesis of the morning wire.",
		);
	});
});
