// Route sovereign admin calls via BFF so the frontend never holds sovereign credentials.

import type {
	RawRetentionRun,
	SovereignAdminWire,
} from "#lib/server/sovereign-admin-wire.js";
import {
	normalizeRetentionRun,
	normalizeSnapshotMetadata,
	normalizeSovereignAdminSnapshot,
} from "#lib/server/sovereign-admin-wire.js";
import type {
	RetentionRunResponse,
	SnapshotMetadata,
	SovereignAdminSnapshot,
} from "#lib/types/sovereign-admin.js";
import { BACKEND_CONNECT_URL, BACKEND_REST_URL } from "$app/env/private";

const READ_TIMEOUT_MS = 10_000;
// Longer than the 30 s the BFF allows itself, so that its own answer arrives.
const RUN_TIMEOUT_MS = 35_000;

function bffBaseUrl(): string {
	const raw =
		BACKEND_REST_URL ||
		BACKEND_CONNECT_URL ||
		"http://alt-butterfly-facade:9250";
	return raw.replace(/\/+$/, "");
}

function backendHeaders(
	backendToken: string,
	extra?: Record<string, string>,
): Record<string, string> {
	if (!backendToken.trim()) {
		throw new Error("Backend token is required for sovereign admin calls");
	}
	return { ...extra, "X-Alt-Backend-Token": backendToken };
}

async function fetchJSON<T>(path: string, backendToken: string): Promise<T> {
	const url = `${bffBaseUrl()}${path}`;
	const response = await fetch(url, {
		headers: backendHeaders(backendToken),
		signal: AbortSignal.timeout(READ_TIMEOUT_MS),
	});
	if (!response.ok) {
		throw new Error(`Sovereign API error: ${response.status} ${url}`);
	}
	return response.json() as Promise<T>;
}

export async function fetchSovereignAdminSnapshot(
	backendToken: string,
): Promise<SovereignAdminSnapshot> {
	const [storage, snapshotList, latestSnapshot, retentionStatus, eligible] =
		await Promise.all([
			fetchJSON<SovereignAdminWire["storage"]>(
				"/v1/dashboard/sovereign/storage/stats",
				backendToken,
			),
			fetchJSON<SovereignAdminWire["snapshotList"]>(
				"/v1/dashboard/sovereign/snapshots/list",
				backendToken,
			),
			fetchJSON<SovereignAdminWire["latestSnapshot"]>(
				"/v1/dashboard/sovereign/snapshots/latest",
				backendToken,
			),
			fetchJSON<SovereignAdminWire["retentionStatus"]>(
				"/v1/dashboard/sovereign/retention/status",
				backendToken,
			),
			fetchJSON<SovereignAdminWire["eligible"]>(
				"/v1/dashboard/sovereign/retention/eligible",
				backendToken,
			),
		]);

	return normalizeSovereignAdminSnapshot({
		storage,
		snapshotList,
		latestSnapshot,
		retentionStatus,
		eligible,
	});
}

export async function createSovereignSnapshot(
	backendToken: string,
): Promise<SnapshotMetadata> {
	const response = await fetch(
		`${bffBaseUrl()}/v1/dashboard/sovereign/snapshots/create`,
		{
			method: "POST",
			headers: backendHeaders(backendToken),
			signal: AbortSignal.timeout(RUN_TIMEOUT_MS),
		},
	);
	if (!response.ok) {
		throw new Error(`Failed to create snapshot: ${response.status}`);
	}
	return normalizeSnapshotMetadata(await response.json());
}

export async function runSovereignRetention(
	dryRun: boolean,
	backendToken: string,
): Promise<RetentionRunResponse> {
	const response = await fetch(
		`${bffBaseUrl()}/v1/dashboard/sovereign/retention/run`,
		{
			method: "POST",
			headers: backendHeaders(backendToken, {
				"Content-Type": "application/json",
			}),
			body: JSON.stringify({ dry_run: dryRun }),
			signal: AbortSignal.timeout(RUN_TIMEOUT_MS),
		},
	);
	if (!response.ok) {
		throw new Error(`Failed to run retention: ${response.status}`);
	}
	return normalizeRetentionRun((await response.json()) as RawRetentionRun);
}
