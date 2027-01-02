import { expect, it, vi } from "vitest";
import { useToastStore } from "./toast.svelte";

it("holds one message, the latest", () => {
	const toasts = useToastStore();
	toasts.push("Removed.", "success");
	const id = toasts.push("Marked as read.", "success");
	expect(toasts.items.map((item) => item.message)).toEqual(["Marked as read."]);
	toasts.remove(id);
	expect(toasts.items).toHaveLength(0);
});

it("carries an action to take back", () => {
	const toasts = useToastStore();
	const action = { label: "Undo", run: vi.fn() };
	toasts.push("Removed.", "success", { action });
	expect(toasts.items[0]?.action).toStrictEqual(action);
});
