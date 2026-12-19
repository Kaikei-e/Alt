/**
 * Suite configuration, read once per process (the config file, global setup
 * and every worker each evaluate this module).
 *
 * Everything here is *required*. There are no defaults, deliberately:
 * CLAUDE.md rule 9 forbids warn-and-limp startup config, and a default URL is
 * exactly that failure mode wearing a test-harness hat — a suite pointed at a
 * host that does not exist reports "connection refused" on the first scenario
 * instead of "you forgot to export BASE_URL", and a suite pointed at the
 * *wrong* host reports green. `run.sh` is the single place these are set.
 *
 * The wrong-host case is not hypothetical for this suite. The slice runs a
 * `recap-pipeline-stub` container that answers to four network aliases and
 * serves `GET /health` with `{"status":"ok"}`; a BASE_URL that drifted onto
 * one of those aliases would still answer plenty of requests.
 * tests/topology.spec.ts pins that `GET /health` — which the stub answers and
 * recap-worker does not — is a 404 here.
 */
import { requiredEnv, runId } from "../../_shared/env.js";

export const env = {
	/**
	 * The mutual-TLS axum listener (`https://recap-worker:9443`, `MTLS_PORT`).
	 * Serves the full router — every `/v1/*` and `/admin/*` route plus
	 * `/health/*` and `/metrics` — behind `MTLS_ENFORCE=true` and
	 * `MTLS_ALLOWED_PEERS` (ADR-001075).
	 */
	baseURL: requiredEnv("BASE_URL"),

	/**
	 * The plaintext axum listener (`http://recap-worker:9005`,
	 * `RECAP_WORKER_HTTP_BIND`). `main.rs` mounts only `api::health_router`
	 * here (`/health/ready`, `/health/live`, `/metrics`); every `/v1/*` and
	 * `/admin/*` route must answer 404.
	 */
	plaintextURL: requiredEnv("PLAINTEXT_URL"),

	/** Staging mTLS client certificate for an allowlisted peer (`alt-backend`). */
	clientCert: requiredEnv("TLS_CLIENT_CERT_FILE"),
	clientKey: requiredEnv("TLS_CLIENT_KEY_FILE"),

	/** Staging mTLS client certificate for an unlisted peer (`denied-peer`). */
	deniedCert: requiredEnv("TLS_DENIED_CERT_FILE"),
	deniedKey: requiredEnv("TLS_DENIED_KEY_FILE"),

	/**
	 * `RECAP_GENRES` as the slice sets it (a single genre, `ai`).
	 *
	 * `trigger_recap` falls back to `state.config().recap_genres()` when the
	 * request body omits `genres` (api/generate.rs:60), and echoes the
	 * resolved list back in the 202. Reading the compose value from here makes
	 * the configuration and the expectation one fact instead of two that drift.
	 */
	defaultGenre: requiredEnv("DEFAULT_GENRE"),

	/** Unique per dispatch; embedded in seeded names so reruns never collide. */
	runId: runId(),
} as const;
