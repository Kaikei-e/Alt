import type {
	HTMLAnchorAttributes,
	HTMLButtonAttributes,
} from "svelte/elements";
import { cn, type WithElementRef } from "#lib/utils.js";

/** The looks of `#lib/ui/Button.svelte` under their old names. */
const VARIANTS = {
	default: "a-btn",
	destructive: "a-btn a-btn--danger",
	outline: "a-btn a-btn--secondary",
	secondary: "a-btn a-btn--secondary",
	ghost: "a-btn a-btn--quiet",
	link: "a-btn a-btn--quiet",
};

const SIZES = {
	default: "",
	sm: "",
	lg: "",
	icon: "size-11 justify-center p-0",
	"icon-sm": "size-11 justify-center p-0",
	"icon-lg": "size-12 justify-center p-0",
};

export type ButtonVariant = keyof typeof VARIANTS;
export type ButtonSize = keyof typeof SIZES;

export function buttonVariants({
	variant = "default",
	size = "default",
}: {
	variant?: ButtonVariant;
	size?: ButtonSize;
} = {}): string {
	return cn(VARIANTS[variant], SIZES[size]);
}

export type ButtonProps = WithElementRef<HTMLButtonAttributes> &
	WithElementRef<HTMLAnchorAttributes> & {
		variant?: ButtonVariant;
		size?: ButtonSize;
	};
