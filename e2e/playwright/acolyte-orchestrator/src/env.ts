/**
 * Suite configuration, read once per process (the config file, global setup and
 * every worker each evaluate this module).
 *
 * Everything here is *required*. There are no defaults, deliberately: CLAUDE.md
 * rule 9 forbids warn-and-limp startup config, and a default URL is that same
 * failure mode wearing a test-harness hat — a suite pointed at a host that does
 * not exist reports "connection refused" on scenario 1 instead of "you forgot
 * to export BASE_URL", and a suite pointed at the *wrong* host reports green.
 * `run.sh` is the single place these are set.
 */
import { requiredEnv, requiredSecretFile, runId } from "../../_shared/env.js";

export const env = {
	baseURL: requiredEnv("BASE_URL"),
	plaintextURL: requiredEnv("PLAINTEXT_URL"),
	clientCert: requiredEnv("TLS_CLIENT_CERT_FILE"),
	clientKey: requiredEnv("TLS_CLIENT_KEY_FILE"),
	deniedCert: requiredEnv("TLS_DENIED_CERT_FILE"),
	deniedKey: requiredEnv("TLS_DENIED_KEY_FILE"),
	backendTokenSigningKey: requiredSecretFile("BACKEND_TOKEN_SIGNING_KEY_FILE"),
	meiliSeedDocs: requiredEnv("MEILI_SEED_DOCS"),
	runId: runId(),
} as const;

/**
 * Values only `setup/global-setup.ts` needs.
 *
 * A function rather than a const because `requiredSecretFile` touches the
 * filesystem: making it module-level would mean every one of the four workers
 * re-reads the Meilisearch master key at import time, and a permissions problem
 * on that file would fail the whole suite with a confusing error rather than
 * failing the seed step that actually depends on it.
 */
export function seedEnv() {
	return {
		meiliURL: requiredEnv("MEILI_URL"),
		meiliMasterKey: requiredSecretFile("MEILI_MASTER_KEY_FILE"),
		meiliSeedDocs: env.meiliSeedDocs,
		searchIndexerURL: requiredEnv("SEARCH_INDEXER_URL"),
		searchClientCert: requiredEnv("SEARCH_TLS_CLIENT_CERT_FILE"),
		searchClientKey: requiredEnv("SEARCH_TLS_CLIENT_KEY_FILE"),
		ollamaStubURL: requiredEnv("OLLAMA_STUB_URL"),
	} as const;
}

export { ZERO_UUID } from "../../_shared/env.js";
