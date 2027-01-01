<script lang="ts">
import type { UiNode } from "@ory/client";
import AuthFrame from "#lib/components/auth/AuthFrame.svelte";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import TextField from "#lib/ui/TextField.svelte";
import type { PageData } from "./$types";

const { data }: { data: PageData } = $props();
const flow = $derived(data.flow);

// Helper to find node by name
function getNode(name: string): UiNode | undefined {
	return flow.ui.nodes.find(
		(n) => (n.attributes as { name?: string }).name === name,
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
	<title>Create account - Alt</title>
</svelte:head>

<AuthFrame title="Create your account">
	<form action={flow.ui.action} method={(flow.ui.method || "post").toLowerCase() as "get" | "post"}>
			<!-- CSRF Token -->
			{#if getNode("csrf_token")}
				{@const csrfNode = getNode("csrf_token")}
				<input type="hidden" name="csrf_token" value={getValue(csrfNode)} />
			{/if}

			<!-- Method: password strategy -->
			<input type="hidden" name="method" value="password" />

			{#if getNode("traits.email")}
				{@const identifierNode = getNode("traits.email")}
				<TextField
					label="Email"
					id="traits.email"
					name="traits.email"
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
					autocomplete="new-password"
					error={getError(passwordNode) || undefined}
					required
				/>
			{/if}

			{#each flow.ui.messages ?? [] as message}
				<Notice tone={message.type === "error" || !message.type ? "bad" : "warn"}>{message.text}</Notice>
			{/each}

			<Button type="submit">Create account</Button>
		</form>
	<Button variant="quiet" href="/login">Log in instead</Button>
</AuthFrame>
