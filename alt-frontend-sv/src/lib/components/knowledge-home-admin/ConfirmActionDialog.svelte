<script lang="ts">
import { Button } from "#lib/components/ui/button/index.js";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "#lib/components/ui/dialog/index.js";

interface Props {
	open: boolean;
	title: string;
	description: string;
	confirmLabel?: string;
	variant?: "default" | "danger";
	onConfirm: () => void;
	onCancel: () => void;
}

let {
	open = false,
	title,
	description,
	confirmLabel = "Confirm",
	variant = "default",
	onConfirm,
	onCancel,
}: Props = $props();

// Browsers count two clicks within 500 ms as one double click, and its second
// half can land here when the dialog opens under the pointer.
const DOUBLE_CLICK_MS = 500;
let armed = $state(false);

$effect(() => {
	if (!open) return;
	const timer = setTimeout(() => {
		armed = true;
	}, DOUBLE_CLICK_MS);
	return () => {
		clearTimeout(timer);
		armed = false;
	};
});
</script>

<Dialog
	bind:open={() => open, (next) => {
		if (!next) onCancel();
	}}
>
	<DialogContent
		data-testid="confirm-action-dialog"
		interactOutsideBehavior="ignore"
	>
		<DialogHeader>
			<DialogTitle>{title}</DialogTitle>
			<DialogDescription>{description}</DialogDescription>
		</DialogHeader>
		<DialogFooter>
			<Button variant="outline" size="sm" onclick={onCancel}>Cancel</Button>
			<Button
				variant={variant === "danger" ? "destructive" : "default"}
				size="sm"
				data-testid="confirm-action-confirm"
				disabled={!armed}
				onclick={onConfirm}
			>
				{confirmLabel}
			</Button>
		</DialogFooter>
	</DialogContent>
</Dialog>
