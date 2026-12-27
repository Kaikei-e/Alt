import { describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("$app/state", () => ({ page: { data: {}, state: {} } }));

import ConfirmActionDialog from "./ConfirmActionDialog.svelte";

const props = {
	open: true,
	title: "Delete conversation?",
	description: "This cannot be undone.",
	confirmLabel: "Delete",
	onConfirm: vi.fn(),
};

describe("ConfirmActionDialog", () => {
	for (const [name, dismiss] of [
		["Escape", () => userEvent.keyboard("{Escape}")],
		[
			"the close button",
			() => page.getByRole("button", { name: "Close" }).click(),
		],
		["Cancel", () => page.getByRole("button", { name: "Cancel" }).click()],
	] as const) {
		it(`tells its owner when it is dismissed with ${name}`, async () => {
			const onCancel = vi.fn();
			await render(ConfirmActionDialog, { props: { ...props, onCancel } });
			await expect.element(page.getByRole("dialog")).toBeVisible();

			await dismiss();

			await vi.waitFor(() => expect(onCancel).toHaveBeenCalledTimes(1));
			expect(props.onConfirm).not.toHaveBeenCalled();
		});
	}
});
