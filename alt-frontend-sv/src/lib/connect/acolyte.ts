/**
 * AcolyteService client — REST wrapper until proto codegen is complete.
 *
 * All calls go through the SvelteKit /api/v2 proxy → BFF → acolyte-orchestrator.
 * When TypeScript proto generation is ready, replace with createClient(AcolyteService, ...).
 */

const BASE = "/api/v2";

async function rpc<T>(
	method: string,
	body: Record<string, unknown> = {},
): Promise<T> {
	const resp = await fetch(`${BASE}/alt.acolyte.v1.AcolyteService/${method}`, {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		credentials: "include",
		body: JSON.stringify(body),
	});
	if (!resp.ok) {
		const err = await resp
			.json()
			.catch(() => ({ code: "unknown", message: resp.statusText }));
		throw new AcolyteRpcError(
			err.code ?? "unknown",
			err.message ?? `RPC ${method} failed: ${resp.status}`,
		);
	}
	return resp.json();
}

// --- Connect-RPC Error ---

export class AcolyteRpcError extends Error {
	code: string;
	constructor(code: string, message: string) {
		super(message);
		this.name = "AcolyteRpcError";
		this.code = code;
	}
}

export function isAlreadyRunning(err: unknown): err is AcolyteRpcError {
	return err instanceof AcolyteRpcError && err.code === "failed_precondition";
}

export function isFailedPrecondition(err: unknown): err is AcolyteRpcError {
	return err instanceof AcolyteRpcError && err.code === "failed_precondition";
}

export function isNotFound(err: unknown): err is AcolyteRpcError {
	return err instanceof AcolyteRpcError && err.code === "not_found";
}

// --- Types ---

export interface AcolyteReport {
	reportId: string;
	title: string;
	reportType: string;
	currentVersion: number;
	latestSuccessfulRunId?: string;
	createdAt: string;
	scope?: Record<string, string>;
}

export interface AcolyteReportSummary {
	reportId: string;
	title: string;
	reportType: string;
	currentVersion: number;
	latestRunStatus: string;
	createdAt: string;
}

export interface AcolyteCitation {
	claim_id: string;
	source_id: string;
	source_type: string;
	quote: string;
	offset_start: number;
	offset_end: number;
	// Absent from reports written before the orchestrator stored them.
	short_id?: string;
	title?: string;
	url?: string;
	published_at?: string;
}

export interface AcolyteSection {
	sectionKey: string;
	currentVersion: number;
	displayOrder: number;
	body: string;
	citationsJson: string;
}

export interface AcolyteChangeItem {
	fieldName: string;
	changeKind: string;
	oldFingerprint: string;
	newFingerprint: string;
}

export interface AcolyteVersionSummary {
	versionNo: number;
	changeReason: string;
	createdAt: string;
	changeItems: AcolyteChangeItem[];
}

export interface AcolyteRun {
	runId: string;
	reportId: string;
	targetVersionNo: number;
	runStatus: string;
	startedAt?: string;
	finishedAt?: string;
	failureCode?: string;
	failureMessage?: string;
}

// --- API calls ---

export async function createReport(
	title: string,
	reportType: string,
	scope?: Record<string, string>,
): Promise<{ reportId: string }> {
	return rpc("CreateReport", { title, reportType, scope: scope ?? {} });
}

export async function getReport(reportId: string): Promise<{
	report: AcolyteReport;
	sections: AcolyteSection[];
	activeRun?: AcolyteRun;
}> {
	return rpc("GetReport", { reportId });
}

export async function listReports(
	cursor?: string,
	limit = 20,
): Promise<{
	reports: AcolyteReportSummary[];
	nextCursor: string;
	hasMore: boolean;
}> {
	return rpc("ListReports", { cursor, limit });
}

export async function listReportVersions(
	reportId: string,
	cursor?: string,
	limit = 20,
): Promise<{
	versions: AcolyteVersionSummary[];
	nextCursor: string;
	hasMore: boolean;
}> {
	return rpc("ListReportVersions", { reportId, cursor, limit });
}

export async function startReportRun(
	reportId: string,
): Promise<{ runId: string }> {
	return rpc("StartReportRun", { reportId });
}

export async function getRunStatus(
	runId: string,
): Promise<{ run: AcolyteRun }> {
	return rpc("GetRunStatus", { runId });
}

export async function rerunSection(
	reportId: string,
	sectionKey: string,
): Promise<{ runId: string }> {
	return rpc("RerunSection", { reportId, sectionKey });
}

export async function deleteReport(
	reportId: string,
): Promise<Record<string, never>> {
	return rpc("DeleteReport", { reportId });
}
