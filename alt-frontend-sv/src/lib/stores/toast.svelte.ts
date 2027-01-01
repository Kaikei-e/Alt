export interface ToastItem {
	id: string;
	kind: "success" | "error" | "info";
	message: string;
	/** One way to take it back. */
	action?: { label: string; run: () => void };
}

export function useToastStore() {
	let items = $state<ToastItem[]>([]);

	function push(
		message: string,
		kind: ToastItem["kind"] = "info",
		{
			timeoutMs = 6000,
			action,
		}: { timeoutMs?: number; action?: ToastItem["action"] } = {},
	) {
		const id = crypto.randomUUID();
		items = [...items, { id, kind, message, action }];
		if (timeoutMs > 0) {
			setTimeout(() => {
				remove(id);
			}, timeoutMs);
		}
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
