import type {
	RecapCard,
	RecapCardsJob,
	SurfaceStatus,
} from "#lib/connect/index.js";
import { formatDate, formatTime } from "#lib/ui/format.js";

export type CardsPageState =
	"loading" | "error" | "empty" | "degraded" | "populated";

export interface CardsPageStateInput {
	isLoading: boolean;
	error: Error | null;
	data: {
		job?: RecapCardsJob | null;
		cards: RecapCard[];
		surfaceStatus?: SurfaceStatus | null;
	} | null;
}

/**
 * Determines the current display state of the topic cards page.
 */
export function determineCardsPageState({
	isLoading,
	error,
	data,
}: CardsPageStateInput): CardsPageState {
	if (isLoading) return "loading";
	if (error) return "error";
	if (!data?.job || data.cards.length === 0) return "empty";
	if (data.job.degraded) return "degraded";
	return "populated";
}

/** `Sep 19, 06:00 to Sep 22, 06:00` */
export function formatJobWindow(from: string, to: string): string {
	const moment = (at: string) =>
		[formatDate(at), formatTime(at)].filter(Boolean).join(", ");
	const [start, end] = [moment(from), moment(to)];
	return start && end ? `${start} to ${end}` : "";
}

/**
 * Returns the empty state description text depending on whether a job has run.
 */
export function getCardsEmptyMessage(hasJob: boolean): string {
	return hasJob
		? "No topic cards were selected in the latest run."
		: "Topic cards will appear here after the first daily run.";
}
