/**
 * ThreadEntry component tests.
 *
 * A reader-facing turn must never show the article id. The id lives in the
 * message body because rag-orchestrator scopes retrieval on it
 * (query_intent.go), so the wire text keeps it and this component is the one
 * place that decides what a person sees.
 */

import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import { parseMarkdown } from "#lib/utils/simpleMarkdown.js";
import ThreadEntry from "./ThreadEntry.svelte";

const { loadProxyImageDefault, resolveThumbnail } = vi.hoisted(() => ({
	loadProxyImageDefault: vi.fn(),
	resolveThumbnail: vi.fn(),
}));

vi.mock("#lib/utils/loadProxyImage.js", () => ({ loadProxyImageDefault }));
vi.mock("#lib/utils/articleThumbnail.js", () => ({
	articleThumbnailResolver: () => ({ resolve: resolveThumbnail }),
}));

const ARTICLE_ID = "c6463b44-589f-4959-879f-40eda019f95a";
const ARTICLE_TITLE =
	"Love me, love my bruised ego: what the narcissist-artist film tells us about the fear of ageing | Film | The Guardian";
const SCOPED_MESSAGE = `Regarding the article: ${ARTICLE_TITLE} [articleId: ${ARTICLE_ID}]\n\nQuestion:\n3行でまとめると？`;
const PROXY_URL = "/api/og-image?u=https%3A%2F%2Falt.ai%2Fog.png";

describe("ThreadEntry", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		resolveThumbnail.mockResolvedValue(null);
		loadProxyImageDefault.mockResolvedValue({ status: "absent" });
	});

	it("shows the question alone and never the article id", async () => {
		await render(ThreadEntry, {
			props: { message: SCOPED_MESSAGE, role: "user" },
		});

		await expect
			.element(page.getByText("3行でまとめると？"))
			.toBeInTheDocument();
		expect(document.body.textContent).not.toContain(ARTICLE_ID);
		expect(document.body.textContent).not.toContain("articleId");
		expect(document.body.textContent).not.toContain("Regarding the article:");
	});

	it("keeps the article visible as its own scope card", async () => {
		await render(ThreadEntry, {
			props: { message: SCOPED_MESSAGE, role: "user" },
		});

		await expect
			.element(page.getByTestId("article-scope-card"))
			.toBeInTheDocument();
		await expect.element(page.getByText(ARTICLE_TITLE)).toBeInTheDocument();
	});

	it("renders the thumbnail once it resolves", async () => {
		resolveThumbnail.mockResolvedValue(PROXY_URL);
		loadProxyImageDefault.mockResolvedValue({ status: "loaded" });

		await render(ThreadEntry, {
			props: { message: SCOPED_MESSAGE, role: "user" },
		});

		await expect
			.element(page.getByTestId("article-scope-thumbnail"))
			.toBeInTheDocument();
		// The thread has no source URL to hand over — the resolver looks it up.
		expect(resolveThumbnail).toHaveBeenCalledWith(ARTICLE_ID, null);
	});

	it("keeps the card readable when no image can be had", async () => {
		await render(ThreadEntry, {
			props: { message: SCOPED_MESSAGE, role: "user" },
		});

		await expect.element(page.getByText(ARTICLE_TITLE)).toBeInTheDocument();
		await expect
			.element(page.getByTestId("article-scope-thumbnail"))
			.not.toBeInTheDocument();
	});

	it("leaves an unscoped question exactly as written", async () => {
		await render(ThreadEntry, {
			props: { message: "What changed today?", role: "user" },
		});

		await expect
			.element(page.getByText("What changed today?"))
			.toBeInTheDocument();
		expect(document.querySelector('[data-testid="article-scope-card"]')).toBe(
			null,
		);
		expect(resolveThumbnail).not.toHaveBeenCalled();
	});

	// The footer is the citation surface below 1280px — the width every phone
	// reads at — so it is the one that meets an unsanitized url first.
	it("never binds a javascript: citation url to an href", async () => {
		await render(ThreadEntry, {
			props: {
				message: "answer",
				role: "assistant",
				citations: [{ URL: "javascript:alert(1)", Title: "Malicious source" }],
			},
		});

		await expect
			.element(page.getByText("Malicious source"))
			.toBeInTheDocument();
		expect(document.querySelector('a[href^="javascript:"]')).toBe(null);
	});

	it("sends an article citation to the article, not to a dead relative url", async () => {
		await render(ThreadEntry, {
			props: {
				message: "answer",
				role: "assistant",
				citations: [
					{
						URL: "",
						Title: "A stored article",
						Kind: "ARTICLE" as const,
						RefID: ARTICLE_ID,
					},
				],
			},
		});

		const link = page.getByRole("link", { name: "A stored article" });
		await expect
			.element(link)
			.toHaveAttribute("href", `/articles/${ARTICLE_ID}`);
	});

	it("still links a legacy citation that carries only a url", async () => {
		await render(ThreadEntry, {
			props: {
				message: "answer",
				role: "assistant",
				citations: [{ URL: "https://example.com/a", Title: "Legacy source" }],
			},
		});

		const link = page.getByRole("link", { name: "Legacy source" });
		await expect.element(link).toHaveAttribute("href", "https://example.com/a");
		await expect.element(link).toHaveAttribute("target", "_blank");
	});

	it("sets an answer as prose, without a face or a clock", async () => {
		await render(ThreadEntry, {
			props: {
				message: "**Bold** answer",
				role: "assistant",
				timestamp: "21:57:30",
			},
		});

		await expect
			.element(page.getByRole("article", { name: "Augur's answer" }))
			.toBeInTheDocument();
		await expect.element(page.getByText("Bold")).toBeInTheDocument();
		expect(document.body.textContent).not.toContain("21:57:30");
		expect(document.querySelector("img")).toBeNull();
	});

	it("marks the languages of the question and the answer", async () => {
		await render(ThreadEntry, {
			props: { message: "燃料と期限の違いは", role: "user" },
		});
		await render(ThreadEntry, {
			props: { message: "期限は本番向きです。", role: "assistant" },
		});

		await expect
			.element(page.getByRole("heading", { level: 2 }))
			.toHaveAttribute("lang", "ja");
		expect(document.querySelector(".entry-prose")?.getAttribute("lang")).toBe(
			"ja",
		);
	});

	it("keeps the context of a question out of the question itself", async () => {
		await render(ThreadEntry, {
			props: {
				message: "Context:\nAI chip summary\n\nQuestion:\nWhat changed?",
				role: "user",
			},
		});

		await expect
			.element(page.getByRole("heading", { level: 2 }))
			.toHaveTextContent("What changed?");
		await expect
			.element(page.getByRole("heading", { level: 2 }))
			.not.toHaveTextContent("AI chip summary");
		await expect.element(page.getByText("AI chip summary")).toBeInTheDocument();
	});

	it("goes from a number to its source without changing the address", async () => {
		const before = location.href;
		await render(ThreadEntry, {
			props: {
				message: "One [1] and two [2].",
				role: "assistant",
				index: 3,
				citations: [
					{ URL: "", Title: "Alpha", Kind: "ARTICLE" as const, RefID: "a" },
					{ URL: "", Title: "Beta" },
				],
			},
		});

		await page.getByRole("link", { name: "Source 1" }).click();
		await expect
			.element(page.getByRole("link", { name: "Alpha" }))
			.toHaveFocus();

		await page.getByRole("link", { name: "Source 2" }).click();
		expect(document.activeElement?.id).toBe("turn-3-2");
		expect(location.href).toBe(before);
	});

	it.each([
		[393, "block"],
		[1280, "none"],
	])(
		"leaves the sources of the latest answer to the rail at %ipx",
		async (width, display) => {
			await page.viewport(width, 800);
			await render(ThreadEntry, {
				props: {
					message: "answer",
					role: "assistant",
					sourcesInRail: true,
					citations: [{ URL: "https://example.com/a", Title: "Source" }],
				},
			});

			const sources = document.querySelector(".entry-sources");
			expect(sources && getComputedStyle(sources).display).toBe(display);
		},
	);

	// ===== Streaming render path (typewriter restoration, ADR-000985) =====

	it("renders a completed answer as markdown exactly as before", async () => {
		// Regression guard for stored conversations and the citation e2e specs:
		// when the turn is not streaming, the prose must be the byte-for-byte
		// output of one parseMarkdown pass over the whole message.
		const message =
			"# Heading\n\nFirst paragraph with **bold** text.\n\n```\nconst a = 1;\n```\n\n- item one\n- item two";
		await render(ThreadEntry, {
			props: { message, role: "assistant" },
		});

		const prose = document.querySelector(".entry-prose");
		expect(prose).not.toBeNull();
		// Svelte leaves `<!---->` anchor comments for the {@html} island and the
		// {#if} tail block. Comment nodes render nothing; every element,
		// attribute and text byte must be exactly one parseMarkdown pass.
		expect(prose?.innerHTML.replaceAll("<!---->", "")).toBe(
			parseMarkdown(message),
		);
	});

	// THE anti-flicker assertion: a growing tail must not tear down the blocks
	// that are already finished. `{@html}` rebuilds its whole subtree whenever
	// its string changes, so the settled prefix has to be its own island.
	it("does not re-create the settled blocks when the tail grows", async () => {
		const { rerender } = await render(ThreadEntry, {
			props: {
				message: "First paragraph, fully settled.\n\nSecond para str",
				role: "assistant",
				streaming: true,
			},
		});

		const before = document.querySelector(".entry-prose > p");
		expect(before).not.toBeNull();
		expect(before?.textContent).toBe("First paragraph, fully settled.");

		await rerender({
			message: "First paragraph, fully settled.\n\nSecond para streams onward",
		});

		const after = document.querySelector(".entry-prose > p");
		expect(Object.is(before, after)).toBe(true);
		expect(document.querySelector(".entry-prose")?.textContent).toContain(
			"Second para streams onward",
		);
	});

	it("marks the prose aria-busy while streaming and clears it when done", async () => {
		const { rerender } = await render(ThreadEntry, {
			props: {
				message: "Still being written",
				role: "assistant",
				streaming: true,
			},
		});

		expect(
			document.querySelector(".entry-prose")?.getAttribute("aria-busy"),
		).toBe("true");

		await rerender({ streaming: false });

		expect(
			document.querySelector(".entry-prose")?.hasAttribute("aria-busy"),
		).toBe(false);
	});

	// Retrieval sends every passage it found before anything is cited; listed here they bury the answer.
	it("lists no sources until the answer is finished", async () => {
		const view = await render(ThreadEntry, {
			props: {
				message: "Being written [1].",
				role: "assistant",
				streaming: true,
				citations: [{ URL: "https://example.com/a", Title: "Found passage" }],
			},
		});
		expect(document.querySelector(".entry-sources")).toBeNull();

		await view.rerender({ streaming: false });

		await expect
			.element(page.getByRole("link", { name: "Found passage" }))
			.toBeInTheDocument();
	});
});
