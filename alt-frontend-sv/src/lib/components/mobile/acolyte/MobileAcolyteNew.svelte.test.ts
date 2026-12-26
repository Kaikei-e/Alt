import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import MobileAcolyteNew from "./MobileAcolyteNew.svelte";

describe("MobileAcolyteNew", () => {
	it("renders form header", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn() },
		});

		await expect
			.element(page.getByText("Compose New Report"))
			.toBeInTheDocument();
	});

	it("renders back link to /acolyte", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn() },
		});

		const link = page.getByRole("link", { name: /all reports/i });
		await expect.element(link).toBeInTheDocument();
		await expect.element(link).toHaveAttribute("href", "/acolyte");
	});

	it("renders title input", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn() },
		});

		const input = page.getByLabelText(/title/i);
		await expect.element(input).toBeInTheDocument();
	});

	it("renders all 4 report type options", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn() },
		});

		await expect.element(page.getByText("Weekly Briefing")).toBeInTheDocument();
		await expect.element(page.getByText("Market Analysis")).toBeInTheDocument();
		await expect
			.element(page.getByText("Technology Review"))
			.toBeInTheDocument();
		await expect.element(page.getByText("Custom Report")).toBeInTheDocument();
	});

	it("renders topic textarea", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn() },
		});

		// Match the label exactly rather than /topic/i: the "Custom Report"
		// radio option is wrapped in its own <label> whose accessible name
		// includes the description "Free-form topic with full pipeline", so a
		// loose /topic/i also resolves to that radio (strict mode violation).
		const textarea = page.getByLabelText("Topic / Scope", { exact: true });
		await expect.element(textarea).toBeInTheDocument();
		expect(textarea.element().tagName).toBe("TEXTAREA");
	});

	it("submit button is disabled when title is empty", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn() },
		});

		const btn = page.getByRole("button", { name: /create report/i });
		await expect.element(btn).toBeDisabled();
	});

	it("renders cancel link", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn() },
		});

		const link = page.getByRole("link", { name: /cancel/i });
		await expect.element(link).toHaveAttribute("href", "/acolyte");
	});

	it("shows error message when error prop is set", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn(), error: "Title is required" },
		});

		await expect
			.element(page.getByText("Title is required"))
			.toBeInTheDocument();
	});

	it("shows submitting state", async () => {
		await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn(), submitting: true },
		});

		await expect.element(page.getByText(/creating/i)).toBeInTheDocument();
	});

	it("gives the unsent report back when the page opens again", async () => {
		sessionStorage.clear();
		const first = await render(MobileAcolyteNew, {
			props: { onSubmit: vi.fn() },
		});
		const topic = page.getByLabelText("Topic / Scope", { exact: true });
		await topic.fill("Semiconductor supply chain");
		await expect.element(topic).toHaveValue("Semiconductor supply chain");
		await first.unmount();

		await render(MobileAcolyteNew, { props: { onSubmit: vi.fn() } });

		await expect.element(topic).toHaveValue("Semiconductor supply chain");
	});
});
