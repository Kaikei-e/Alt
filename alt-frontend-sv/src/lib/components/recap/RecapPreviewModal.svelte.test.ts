import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import RecapPreviewModal from "./RecapPreviewModal.svelte";
import type { RecapModalData } from "./types";

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

const fullData: RecapModalData = {
	genre: "Technology",
	summary: "AI advances including LLM breakthroughs",
	topTerms: ["LLM", "agents", "RAG"],
	windowDays: 3,
	executedAt: "2026-04-08T12:00:00Z",
	bullets: ["Models improved significantly", "New architectures emerged"],
	tags: ["ai", "tech"],
	jobId: "job-abc",
};

function renderModal(overrides: Partial<RecapModalData> | null = {}) {
	const data = overrides === null ? null : { ...fullData, ...overrides };
	return render(RecapPreviewModal, {
		props: {
			data,
			open: true,
			onOpenChange: vi.fn(),
		},
	});
}

describe("RecapPreviewModal", () => {
	it("renders genre title when open", async () => {
		await renderModal();
		await expect.element(page.getByText("Technology")).toBeInTheDocument();
	});

	it("renders summary text", async () => {
		await renderModal();
		await expect
			.element(page.getByText("AI advances including LLM breakthroughs"))
			.toBeInTheDocument();
	});

	it("leads with the headline under a readable genre", async () => {
		await renderModal({
			genre: "software_dev",
			summary: "Compilers got faster\nOne point.",
			bullets: ["One point."],
		});

		await expect
			.element(page.getByRole("heading", { name: "Compilers got faster" }))
			.toBeVisible();
		await expect
			.element(page.getByText("Software dev · Apr 8, 2026 · 3-day"))
			.toBeVisible();
		expect(page.getByText("One point.").elements()).toHaveLength(1);
	});

	it("renders bullet points when present", async () => {
		await renderModal();
		await expect
			.element(page.getByText("Models improved significantly"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("New architectures emerged"))
			.toBeInTheDocument();
	});

	it("does not render Key points when bullets is undefined", async () => {
		await renderModal({ bullets: undefined });
		await expect.element(page.getByText("Key points")).not.toBeInTheDocument();
	});

	it("does not render Key Points section when bullets is empty", async () => {
		await renderModal({ bullets: [] });
		await expect.element(page.getByText("Key points")).not.toBeInTheDocument();
	});

	it("lists the top terms in words", async () => {
		await renderModal();
		await expect
			.element(page.getByText("Keywords: LLM, agents, RAG"))
			.toBeVisible();
	});

	it("renders tags when present", async () => {
		await renderModal();
		await expect.element(page.getByText("Tags: ai, tech")).toBeVisible();
	});

	it("does not render Tags section when tags is undefined", async () => {
		await renderModal({ tags: undefined });
		await expect.element(page.getByText(/^Tags:/)).not.toBeInTheDocument();
	});

	it("says how many days the recap covers", async () => {
		await renderModal();
		await expect.element(page.getByText("3-day")).toBeInTheDocument();
	});

	it("does not render content when data is null", async () => {
		await renderModal(null);
		await expect.element(page.getByText("Technology")).not.toBeInTheDocument();
	});
});
