/**
 * VisualPreviewCard Component Tests
 */

import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { RenderFeed } from "#lib/schema/feed.js";
import VisualPreviewCard from "./VisualPreviewCard.svelte";

const { loadProxyImageDefault, resolveOgImage } = vi.hoisted(() => ({
	loadProxyImageDefault: vi.fn(),
	resolveOgImage: vi.fn(),
}));

vi.mock("#lib/utils/loadProxyImage.js", () => ({ loadProxyImageDefault }));
vi.mock("#lib/utils/ogImageResolver.js", () => ({
	ogImageResolver: () => ({ resolve: resolveOgImage }),
}));

const PROXY_URL =
	"/v1/images/proxy/testsig/aHR0cHM6Ly9jZG4uZXhhbXBsZS5jb20vaGVyby5qcGc";

function settle(): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, 50));
}

const mockFeed: RenderFeed = {
	id: "feed-test-1",
	feedId: "feeds-row-uuid-1",
	title: "Test Article Title",
	description: "This is a test description for the article.",
	link: "https://example.com/test-article",
	published: "2025-01-15T10:00:00Z",
	created_at: "2025-01-15T09:00:00Z",
	author: "Test Author",
	mergedTagsLabel: "Test / Svelte",
	normalizedUrl: "https://example.com/test-article",
	excerpt: "This is a test excerpt for the article content.",
};

describe("VisualPreviewCard", () => {
	const defaultProps = {
		feed: mockFeed,
		statusMessage: null,
		onDismiss: vi.fn(),
		onOpenArticle: vi.fn(),
		thumbnailProxyUrl: PROXY_URL,
	};

	beforeEach(() => {
		vi.clearAllMocks();
		loadProxyImageDefault.mockReset();
		loadProxyImageDefault.mockResolvedValue({ status: "loaded" });
		resolveOgImage.mockReset();
		resolveOgImage.mockResolvedValue({ status: "absent" });
	});

	describe("rendering and removed in-card reader controls", () => {
		it("renders card title and description without Keep stamp, Article button, or Summary button", async () => {
			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			await expect
				.element(page.getByRole("heading", { name: mockFeed.title }))
				.toBeInTheDocument();
			await expect
				.element(page.getByTestId("visual-preview-card"))
				.toBeInTheDocument();
			await expect
				.element(page.getByText(mockFeed.description))
				.toBeInTheDocument();

			await expect
				.element(page.getByTestId("action-footer"))
				.not.toBeInTheDocument();
			await expect
				.element(page.getByRole("button", { name: /^article$/i }))
				.not.toBeInTheDocument();
			await expect
				.element(page.getByTestId("keep-stamp"))
				.not.toBeInTheDocument();
			await expect
				.element(page.getByRole("button", { name: /summary/i }))
				.not.toBeInTheDocument();
			await expect
				.element(page.getByTestId("summary-speech-button"))
				.not.toBeInTheDocument();
		});

		it("formats the dateline compactly without time of day", async () => {
			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			await expect.element(page.getByText("Jan 15, 2025")).toBeInTheDocument();
		});
	});

	it("marks Japanese text as Japanese", async () => {
		await render(VisualPreviewCard, {
			props: {
				...defaultProps,
				feed: { ...mockFeed, title: "光格子時計で高さを測る" },
			},
		});

		await expect
			.element(page.getByRole("heading", { level: 2 }))
			.toHaveAttribute("lang", "ja");
	});

	describe("drag direction labels", () => {
		it("shows Pass while dragging left and Read today while dragging right", async () => {
			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			const card = page.getByTestId("visual-preview-card").element();

			card.dispatchEvent(
				new CustomEvent("swipe:move", {
					detail: { deltaX: -48, deltaY: 0 },
				}),
			);
			await expect
				.element(page.getByTestId("swipe-direction-label"))
				.toHaveTextContent("Pass");

			card.dispatchEvent(
				new CustomEvent("swipe:move", {
					detail: { deltaX: 48, deltaY: 0 },
				}),
			);
			await expect
				.element(page.getByTestId("swipe-direction-label"))
				.toHaveTextContent("Read today");

			card.dispatchEvent(
				new CustomEvent("swipe:end", {
					detail: { deltaX: 0, deltaY: 0 },
				}),
			);
			await expect
				.element(page.getByTestId("swipe-direction-label"))
				.not.toBeInTheDocument();
		});
	});

	describe("opening the reader overlay", () => {
		it("calls onOpenArticle when the card surface is tapped", async () => {
			const onOpenArticle = vi.fn();
			await render(VisualPreviewCard, {
				props: { ...defaultProps, onOpenArticle },
			});

			await page.getByText(mockFeed.description).click();
			expect(onOpenArticle).toHaveBeenCalledTimes(1);
		});

		it("does not call onOpenArticle when the link to the original is clicked", async () => {
			const onOpenArticle = vi.fn();
			await render(VisualPreviewCard, {
				props: { ...defaultProps, onOpenArticle },
			});

			const link = page.getByRole("link", { name: "Open original" });
			(link.element() as HTMLAnchorElement).addEventListener("click", (e) => {
				e.preventDefault();
			});
			await link.click();

			expect(onOpenArticle).not.toHaveBeenCalled();
		});
	});

	describe("thumbnail pipeline", () => {
		it("renders the thumbnail once the proxy load resolves", async () => {
			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			await expect
				.element(page.getByTestId("thumbnail-image"))
				.toBeInTheDocument();
			await expect
				.element(page.getByTestId("thumbnail-fallback"))
				.not.toBeInTheDocument();
		});

		it("renders the fallback when there is no image to be had", async () => {
			resolveOgImage.mockResolvedValue({ status: "absent" });

			await render(VisualPreviewCard, {
				props: {
					...defaultProps,
					thumbnailProxyUrl: null,
				},
			});

			await expect
				.element(page.getByTestId("thumbnail-fallback"))
				.toBeInTheDocument();
			await expect
				.element(page.getByTestId("thumbnail-image"))
				.not.toBeInTheDocument();
		});

		it("renders exactly the proxy URL the load probed, never a publisher URL", async () => {
			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			const img = page.getByTestId("thumbnail-image");
			await expect.element(img).toHaveAttribute("src", PROXY_URL);

			const src = (img.element() as HTMLImageElement).getAttribute("src");
			expect(src).toMatch(/^\/v1\/images\/proxy\//);
			expect(loadProxyImageDefault).toHaveBeenCalledWith(
				src,
				expect.any(AbortSignal),
			);
		});

		it("keeps a still placeholder while a transient failure is retried inside the loader", async () => {
			loadProxyImageDefault.mockReturnValue(new Promise<never>(() => {}));

			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			await vi.waitFor(() =>
				expect(loadProxyImageDefault).toHaveBeenCalledTimes(1),
			);

			await expect
				.element(page.getByTestId("thumbnail-pending"))
				.toBeInTheDocument();
			await expect
				.element(page.getByTestId("thumbnail-fallback"))
				.not.toBeInTheDocument();
			await expect
				.element(page.getByTestId("thumbnail-image"))
				.not.toBeInTheDocument();
		});

		it("settles on the fallback once the loader gives up for good", async () => {
			loadProxyImageDefault.mockResolvedValue({ status: "absent" });

			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			await vi.waitFor(() =>
				expect(loadProxyImageDefault).toHaveBeenCalledTimes(1),
			);

			await expect
				.element(page.getByTestId("thumbnail-fallback"))
				.toBeInTheDocument();
			await expect
				.element(page.getByTestId("thumbnail-pending"))
				.not.toBeInTheDocument();
		});

		it("carries the LCP hints on the first card only", async () => {
			await render(VisualPreviewCard, {
				props: { ...defaultProps, isLcp: true },
			});

			const img = page.getByTestId("thumbnail-image");
			await expect.element(img).toHaveAttribute("loading", "eager");
			await expect.element(img).toHaveAttribute("fetchpriority", "high");
		});

		it("leaves later cards lazy and unprioritised", async () => {
			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			const img = page.getByTestId("thumbnail-image");
			await expect.element(img).toHaveAttribute("loading", "lazy");
			await expect.element(img).not.toHaveAttribute("fetchpriority");
		});
	});

	describe("on-demand og:image resolution", () => {
		it("asks on feeds.id, never on the render key", async () => {
			resolveOgImage.mockResolvedValue({ status: "resolved", url: PROXY_URL });

			await render(VisualPreviewCard, {
				props: { ...defaultProps, thumbnailProxyUrl: null },
			});

			await vi.waitFor(() => expect(resolveOgImage).toHaveBeenCalled());
			expect(resolveOgImage.mock.calls).toEqual([
				["feeds-row-uuid-1", mockFeed.link],
			]);

			await expect
				.element(page.getByTestId("thumbnail-image"))
				.toHaveAttribute("src", PROXY_URL);
		});

		it("does not resolve when the card already has a proxy URL", async () => {
			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			await settle();
			expect(resolveOgImage).not.toHaveBeenCalled();
		});
	});

	describe("cleanup", () => {
		it("aborts an in-flight image load when the card is destroyed", async () => {
			loadProxyImageDefault.mockReturnValue(new Promise<never>(() => {}));

			const { unmount } = await render(VisualPreviewCard, {
				props: defaultProps,
			});

			await vi.waitFor(() =>
				expect(loadProxyImageDefault).toHaveBeenCalledTimes(1),
			);
			const signal = loadProxyImageDefault.mock.calls[0]?.[1] as AbortSignal;
			expect(signal.aborted).toBe(false);

			await unmount();

			expect(signal.aborted).toBe(true);
		});
	});

	describe("accessibility", () => {
		it("names the link to the original", async () => {
			await render(VisualPreviewCard, {
				props: defaultProps,
			});

			await expect
				.element(page.getByRole("link", { name: "Open original" }))
				.toBeInTheDocument();
		});

		it("sets aria-busy when component is busy", async () => {
			await render(VisualPreviewCard, {
				props: {
					...defaultProps,
					isBusy: true,
				},
			});

			const card = page.getByTestId("visual-preview-card");
			await expect.element(card).toHaveAttribute("aria-busy", "true");
		});
	});

	describe("flicking", () => {
		it("reports its own feed.id before the finger's event is over", async () => {
			const onDismiss = vi.fn().mockReturnValue(true);
			await render(VisualPreviewCard, {
				props: { ...defaultProps, onDismiss },
			});

			page
				.getByTestId("visual-preview-card")
				.element()
				.dispatchEvent(
					new CustomEvent("swipe", { detail: { direction: "left" } }),
				);

			expect(onDismiss).toHaveBeenCalledTimes(1);
			expect(onDismiss).toHaveBeenCalledWith(-1, mockFeed.id);
		});

		it("does not open the article with the click that ends a flick too short for a move", async () => {
			const onOpenArticle = vi.fn();
			await render(VisualPreviewCard, {
				props: {
					...defaultProps,
					onDismiss: vi.fn().mockReturnValue(true),
					onOpenArticle,
				},
			});
			const card = page.getByTestId("visual-preview-card").element();
			const at = (type: string, clientX: number) =>
				card.dispatchEvent(
					new PointerEvent(type, {
						bubbles: true,
						pointerId: 7,
						clientX,
						clientY: 200,
					}),
				);

			at("pointerdown", 200);
			at("pointerup", 80);
			(card as HTMLElement).click();
			expect(onOpenArticle).not.toHaveBeenCalled();

			await settle();
			(card as HTMLElement).click();
			expect(onOpenArticle).toHaveBeenCalledTimes(1);
		});
	});
});
