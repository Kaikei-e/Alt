import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { AnnotationStance } from "#lib/connect/reading.js";
import "../../routes/layout.css";
import TakeawayEntry from "./TakeawayEntry.svelte";

function isBefore(a: Element | null, b: Element | null): boolean {
	if (!a || !b) return false;
	return Boolean(
		a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING,
	);
}

describe("TakeawayEntry", () => {
	it("renders stance, note and excerpt in that order without a source line when no title is given", async () => {
		const { container } = await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.QUESTION,
				note: "Does this hold under backpressure?",
				excerpt: "Zero-copy parsing cuts allocations by 40%.",
			},
		});

		const stance = container.querySelector('[data-testid="takeaway-stance"]');
		const note = container.querySelector('[data-testid="takeaway-note"]');
		const excerpt = container.querySelector('[data-testid="takeaway-excerpt"]');
		expect(stance?.textContent?.trim()).toBe("Question");
		expect(note?.textContent).toContain("Does this hold under backpressure?");
		expect(excerpt?.textContent).toContain("Zero-copy parsing");
		expect(isBefore(stance ?? null, note ?? null)).toBe(true);
		expect(isBefore(note ?? null, excerpt ?? null)).toBe(true);
		expect(
			container.querySelector('[data-testid="takeaway-source"]'),
		).toBeNull();
	});

	it("omits an empty note element", async () => {
		const { container } = await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.INSIGHT,
				note: "",
				excerpt: "Only quote",
			},
		});
		expect(container.querySelector('[data-testid="takeaway-note"]')).toBeNull();
		expect(
			container.querySelector('[data-testid="takeaway-excerpt"]'),
		).not.toBeNull();
	});

	it("renders title, source label and relative saved age when a title is given", async () => {
		const { container } = await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.INSIGHT,
				note: "Note",
				excerpt: "",
				title: "Zero-Copy Log Ingestion",
				sourceLabel: "example.com",
				savedAt: new Date("2026-11-25T12:00:00Z"),
				now: new Date("2026-11-28T12:00:00Z"),
			},
		});
		const source = container.querySelector('[data-testid="takeaway-source"]');
		expect(source?.textContent).toContain("Zero-Copy Log Ingestion");
		expect(source?.textContent).toContain("example.com");
		expect(
			container.querySelector('[data-testid="takeaway-saved"]')?.textContent,
		).toBe("saved 3 days ago");
	});

	it("tells your words from the article's by color, weight and face", async () => {
		const { container } = await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.SURPRISE,
				note: "止めるのは簡単だった",
				excerpt: "Stopping is easy.",
			},
		});
		const style = (testId: string) => {
			const el = container.querySelector(`[data-testid="${testId}"]`);
			return getComputedStyle(el as Element);
		};
		expect(style("takeaway-stance").color).toBe("rgb(29, 79, 145)");
		expect(style("takeaway-note").fontWeight).toBe("700");
		expect(style("takeaway-note").fontFamily).toMatch(/^"?Source Sans 3/);
		expect(
			container
				.querySelector('[data-testid="takeaway-note"]')
				?.getAttribute("lang"),
		).toBe("ja");
		const excerpt = container.querySelector(
			'[data-testid="takeaway-excerpt"] blockquote',
		) as HTMLElement;
		expect(excerpt.textContent).toBe("“Stopping is easy.”");
		expect(getComputedStyle(excerpt).fontStyle).toBe("normal");
		expect(getComputedStyle(excerpt).fontFamily).toContain("Playfair Display");
	});

	it("puts the reason on the same meta line as the stance, in the body face", async () => {
		const { container } = await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.QUESTION,
				note: "n",
				excerpt: "",
				reason: 'Related to "日本語の記事"',
			},
		});
		const stance = container.querySelector('[data-testid="takeaway-stance"]');
		const reason = container.querySelector(
			'[data-testid="takeaway-reason"]',
		) as HTMLElement;
		expect(reason.textContent).toBe('Related to "日本語の記事"');
		expect(stance?.parentElement).toBe(reason.parentElement);
		const style = getComputedStyle(reason);
		expect(style.fontFamily.toLowerCase()).not.toContain("plex mono");
		expect(style.textTransform).toBe("none");
		expect(Number.parseFloat(style.fontSize)).toBeGreaterThanOrEqual(12.8);
	});

	it("renders the title as a button that calls onOpen when given", async () => {
		const onOpen = vi.fn();
		await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.INSIGHT,
				note: "n",
				excerpt: "",
				title: "Arena allocators",
				onOpen,
			},
		});
		await page.getByRole("button", { name: "Arena allocators" }).click();
		expect(onOpen).toHaveBeenCalledTimes(1);
	});

	it("keeps the title as plain text without onOpen", async () => {
		const { container } = await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.INSIGHT,
				note: "n",
				excerpt: "",
				title: "Arena allocators",
			},
		});
		expect(container.querySelector("button")).toBeNull();
	});

	it("does not repeat the host as the source label when the title is that host", async () => {
		const { container } = await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.INSIGHT,
				note: "n",
				excerpt: "",
				title: "example.com",
				sourceLabel: "example.com",
				savedAt: new Date("2026-11-25T12:00:00Z"),
				now: new Date("2026-11-28T12:00:00Z"),
			},
		});
		const source = container.querySelector(
			'[data-testid="takeaway-source"]',
		) as HTMLElement;
		expect(source.textContent?.match(/example\.com/g)).toHaveLength(1);
	});

	it("puts the resolution note between the excerpt and the source", async () => {
		const { container } = await render(TakeawayEntry, {
			props: {
				stance: AnnotationStance.QUESTION,
				note: "Which table does a read see?",
				excerpt: "Rename swaps the table.",
				resolution: "新しい表を見る。",
				title: "Three steps",
			},
		});
		const resolution = container.querySelector(
			'[data-testid="takeaway-resolution"]',
		);
		expect(resolution?.getAttribute("lang")).toBe("ja");
		expect(
			isBefore(
				container.querySelector('[data-testid="takeaway-excerpt"]'),
				resolution,
			),
		).toBe(true);
		expect(
			isBefore(
				resolution,
				container.querySelector('[data-testid="takeaway-source"]'),
			),
		).toBe(true);
	});
});
