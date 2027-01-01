import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useToastStore } from "./toast.svelte";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

it("keeps a message for six seconds", () => {
	const toasts = useToastStore();
	toasts.push("Marked as read.", "success");
	vi.advanceTimersByTime(5_999);
	expect(toasts.items).toHaveLength(1);
	vi.advanceTimersByTime(1);
	expect(toasts.items).toHaveLength(0);
});

it("carries an action to take back", () => {
	const toasts = useToastStore();
	const action = { label: "Undo", run: vi.fn() };
	toasts.push("Removed.", "success", { action });
	expect(toasts.items[0]?.action).toStrictEqual(action);
});
