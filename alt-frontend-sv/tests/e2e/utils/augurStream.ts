import type { Page } from "@playwright/test";

type Send = (event: unknown) => void;

/** Answers StreamChat in the page, so a test can hand over one event at a time and look in between. */
export async function holdAugurStream(page: Page): Promise<Send> {
	await page.addInitScript(() => {
		const envelope = (flag: number, body: unknown) => {
			const payload = new TextEncoder().encode(JSON.stringify(body));
			const bytes = new Uint8Array(5 + payload.length);
			bytes[0] = flag;
			new DataView(bytes.buffer).setUint32(1, payload.length);
			bytes.set(payload, 5);
			return bytes;
		};
		const original = window.fetch;
		window.fetch = async (input, init) => {
			const url = input instanceof Request ? input.url : String(input);
			if (!url.includes("AugurService/StreamChat"))
				return original(input, init);
			const stream = new ReadableStream<Uint8Array>({
				start(controller) {
					Object.assign(window, {
						augurSend: (event: unknown) =>
							controller.enqueue(envelope(0, event)),
					});
				},
			});
			return new Response(stream, {
				headers: { "content-type": "application/connect+json" },
			});
		};
	});
	return async (event) => {
		await page.waitForFunction(() => "augurSend" in window);
		await page.evaluate(
			(e) => (window as unknown as { augurSend: Send }).augurSend(e),
			event,
		);
	};
}
