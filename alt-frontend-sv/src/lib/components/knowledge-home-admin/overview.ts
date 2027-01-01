import type {
	ServiceHealthStatusData,
	SLOStatusData,
} from "#lib/connect/knowledge_home_admin.js";
import { pluralize } from "#lib/ui/format.js";

export type Lag = { seconds: number; limit: number } | "unmeasured" | null;

/** The freshness SLI is the only lag the server measures; the projector counter is never written. */
export function lagOf(slo: SLOStatusData | null): Lag {
	const sli = slo?.slis.find((s) => s.name === "freshness");
	if (!sli) return null;
	if (sli.currentValue < 0) return "unmeasured";
	return { seconds: sli.currentValue, limit: sli.targetValue };
}

/** Three polls of ten seconds: one slow answer is not a stall. */
export function isOverdue(loadedAt: Date | null, now: number): boolean {
	return loadedAt !== null && now - loadedAt.getTime() > 30_000;
}

export function formatLag(seconds: number): string {
	const s = Math.round(seconds);
	if (s < 60) return `${s} s`;
	const minutes = Math.floor(s / 60);
	if (minutes < 60) return `${minutes} min`;
	return `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

/** The lag that has long drawn a warning here, well under the server's own limit. */
export const LAG_WARNING_SECONDS = 60;

export function headline({
	sloStatus,
	serviceHealth,
	staleSince,
}: {
	sloStatus: SLOStatusData | null;
	serviceHealth: ServiceHealthStatusData[];
	/** `null` while current; the time of the last good load, or `""` if there was none. */
	staleSince: string | null;
}): string {
	if (staleSince !== null) {
		return staleSince
			? `The projection was last checked at ${staleSince}`
			: "Could not check the projection";
	}
	const lag = lagOf(sloStatus);
	const down = serviceHealth.filter((s) => s.status !== "healthy").length;
	const missed =
		sloStatus?.slis.filter(
			(s) => s.name !== "freshness" && s.status !== "meeting",
		).length ?? 0;
	const alerts = sloStatus?.activeAlerts.length ?? 0;
	const problems = [
		lag === "unmeasured" && "The projection lag could not be measured",
		lag !== null &&
			lag !== "unmeasured" &&
			lag.seconds >= LAG_WARNING_SECONDS &&
			`The projection is ${formatLag(lag.seconds)} behind`,
		down > 0 &&
			`${pluralize(down, "service")} ${down === 1 ? "is" : "are"} not answering`,
		missed > 0 &&
			`${pluralize(missed, "SLO")} ${missed === 1 ? "is" : "are"} not being met`,
		alerts > 0 &&
			`${pluralize(alerts, "alert")} ${alerts === 1 ? "is" : "are"} firing`,
	].filter(Boolean);
	if (problems.length > 0) return problems.join(", ");
	return lag === null
		? "The projection lag could not be read"
		: "The projection is up to date";
}
