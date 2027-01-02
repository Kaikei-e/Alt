import { createRawSnippet } from "svelte";

export function html(markup: string) {
	return createRawSnippet(() => ({ render: () => markup }));
}
