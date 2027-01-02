export interface ToastItem {
	id: string;
	kind: "success" | "error" | "info";
	message: string;
	/** One way to take it back. */
	action?: { label: string; run: () => void };
}

export function useToastStore() {
	let items = $state<ToastItem[]>([]);

	/** A new message takes the place of the one before it. */
	function push(
		message: string,
		kind: ToastItem["kind"] = "info",
		{ action }: { action?: ToastItem["action"] } = {},
	) {
		const id = crypto.randomUUID();
		items = [{ id, kind, message, action }];
		return id;
	}

	function remove(id: string) {
		items = items.filter((item) => item.id !== id);
	}

	return {
		get items() {
			return items;
		},
		push,
		remove,
	};
}
