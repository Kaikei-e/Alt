import { expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import LoadFailed from "./LoadFailed.svelte";

it("reports a failed page of a list in place, with one retry", async () => {
	const onRetry = vi.fn();
	await render(LoadFailed, { props: { onRetry } });
	const alert = page.getByRole("alert");
	await expect.element(alert).toMatchTextContent(/^Could not load more\./);
	expect(getComputedStyle(alert.element()).borderLeftWidth).toBe("0px");
	const retry = alert.getByRole("button", { name: "Retry" });
	expect(retry.element().getBoundingClientRect().height).toBeGreaterThan(43);
	await retry.click();
	expect(onRetry).toHaveBeenCalledOnce();
});
