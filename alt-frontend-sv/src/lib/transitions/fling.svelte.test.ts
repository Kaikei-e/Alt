import { afterEach, describe, expect, it, vi } from "vitest";
import * as motion from "#lib/stores/motion.svelte.js";
import { createFling } from "./fling.js";

vi.mock("#lib/stores/motion.svelte.js", { spy: true });

const card = document.createElement("div");

describe("createFling", () => {
	afterEach(() => {
		vi.mocked(motion.prefersReducedMotion).mockReset();
	});

	it("flies a card that was aimed", () => {
		vi.mocked(motion.prefersReducedMotion).mockReturnValue(false);
		const fling = createFling();
		fling.aim(-40, -390);

		expect(fling.leave(card).duration).toBeGreaterThan(0);
	});

	it("only takes the card away when less motion is asked for", () => {
		vi.mocked(motion.prefersReducedMotion).mockReturnValue(true);
		const fling = createFling();
		fling.aim(-40, -390);

		expect(fling.leave(card).duration).toBe(0);
	});
});
