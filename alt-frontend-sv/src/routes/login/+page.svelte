<script lang="ts">
import type { UiNode } from "@ory/client";
import AuthFrame from "#lib/components/auth/AuthFrame.svelte";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import TextField from "#lib/ui/TextField.svelte";
import type { PageData } from "./$types";

const { data }: { data: PageData } = $props();
// This page always redirects, so data is never, but we need to handle the type
const flow = $derived(
	(
		data as {
			flow?: {
				ui: {
					nodes: UiNode[];
					action?: string;
					method?: string;
					messages?: Array<{ text: string; type?: string }>;
				};
			};
		}
	)?.flow,
);

// Helper to find node by name
function getNode(name: string): UiNode | undefined {
	if (!flow) return undefined;
	return flow.ui.nodes.find(
		(n: UiNode) => (n.attributes as { name?: string }).name === name,
	);
}

// Helper to get value from node
function getValue(node: UiNode | undefined): string {
	return (node?.attributes as { value?: string })?.value || "";
}

// Helper to get error message
function getError(node: UiNode | undefined): string {
	return node?.messages?.map((m) => m.text).join(" ") || "";
}
</script>

<svelte:head>
	<title>Log in - Alt</title>
</svelte:head>

<AuthFrame title="Log in">
	{#if flow}
		<form action={flow.ui.action} method={(flow.ui.method || "post").toLowerCase() as "get" | "post"}>
			<!-- CSRF Token -->
			{#if getNode("csrf_token")}
				{@const csrfNode = getNode("csrf_token")}
				<input type="hidden" name="csrf_token" value={getValue(csrfNode)} />
			{/if}

			{#if getNode("identifier")}
				{@const identifierNode = getNode("identifier")}
				<TextField
					label="Email"
					id="identifier"
					name="identifier"
					type="email"
					autocomplete="username"
					value={getValue(identifierNode)}
					placeholder="you@example.com"
					error={getError(identifierNode) || undefined}
					required
				/>
			{/if}

			{#if getNode("password")}
				{@const passwordNode = getNode("password")}
				<TextField
					label="Password"
					id="password"
					name="password"
					type="password"
					autocomplete="current-password"
					error={getError(passwordNode) || undefined}
					required
				/>
			{/if}

			{#each flow.ui.messages ?? [] as message}
				<Notice tone={message.type === "error" || !message.type ? "bad" : "warn"}>{message.text}</Notice>
			{/each}

			<Button type="submit">Log in</Button>
		</form>
	{:else}
		<p class="t-body" role="status">Redirecting…</p>
	{/if}
	<Button variant="quiet" href="/register">Create an account</Button>
</AuthFrame>
