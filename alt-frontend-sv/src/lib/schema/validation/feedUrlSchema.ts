import * as v from "valibot";
import { safeUrlSchema } from "./urlValidation";

export type FeedUrlInput = {
	feed_url: string;
};

export const feedUrlSchema = v.object({
	feed_url: v.pipe(
		v.string("Invalid or unsafe URL"),
		v.transform((url) => url.trim()),
		v.transform((url) => url.replace(/^@/, "")), // Remove @ prefix if present
		safeUrlSchema,
	),
});
