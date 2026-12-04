/**
 * HealthCheckUsecase - Health check business logic
 */

import type { SecretManager } from "../port/secret_manager.ts";
import type {
  HealthChecks,
  HealthStatus,
  InoreaderSyncMode,
} from "../domain/types.ts";
import { config } from "../infra/config.ts";
import { logger } from "../infra/logger.ts";

export interface HealthCheckResult {
  status: HealthStatus;
  checks: HealthChecks;
  passing: number;
  total: number;
  inoreader_sync?: InoreaderSyncMode;
}

export class HealthCheckUsecase {
  constructor(private secretManager: SecretManager) {}

  async execute(): Promise<HealthCheckResult> {
    logger.info("Running health check");

    const checks: HealthChecks = {
      config_valid: false,
      environment_ready: false,
      storage_ready: false,
      refresh_token_available: false,
      token_expiry_status: false,
    };

    let syncMode: InoreaderSyncMode;
    try {
      syncMode = config.getInoreaderSyncMode();
    } catch (error) {
      logger.error("Health check failed - invalid INOREADER_SYNC", {
        error: error instanceof Error ? error.message : String(error),
      });
      return {
        status: "unhealthy",
        checks,
        passing: 0,
        total: Object.keys(checks).length,
      };
    }

    if (syncMode === "disabled") {
      checks.config_valid = true;
      logger.info("Health check completed", {
        status: "healthy",
        inoreader_sync: "disabled",
        passing: 1,
        total: 1,
        checks,
      });
      return {
        status: "healthy",
        inoreader_sync: "disabled",
        checks,
        passing: 1,
        total: 1,
      };
    }

    checks.config_valid = config.validateConfig();

    checks.environment_ready = Boolean(
      config.getEnvOrFile("INOREADER_CLIENT_ID") &&
        config.getEnvOrFile("INOREADER_CLIENT_SECRET"),
    );

    try {
      const tokenData = await this.secretManager.getTokenSecret();
      checks.storage_ready = true;

      if (tokenData && tokenData.refresh_token) {
        checks.refresh_token_available = tokenData.refresh_token.length > 10;

        if (tokenData.expires_at) {
          const expiresAt = new Date(tokenData.expires_at);
          const timeUntilExpiry = expiresAt.getTime() - Date.now();
          const oneHour = 60 * 60 * 1000;
          checks.token_expiry_status = timeUntilExpiry > oneHour;
        }
      }
    } catch (error) {
      logger.warn("Storage check failed", {
        error: error instanceof Error ? error.message : String(error),
      });
    }

    const healthyChecks = Object.values(checks).filter(Boolean).length;
    const totalChecks = Object.keys(checks).length;

    let status: HealthStatus;
    if (healthyChecks === totalChecks) {
      status = "healthy";
    } else if (healthyChecks >= 3) {
      status = "degraded";
    } else {
      status = "unhealthy";
    }

    logger.info("Health check completed", {
      status,
      inoreader_sync: syncMode,
      passing: healthyChecks,
      total: totalChecks,
      checks,
    });

    return {
      status,
      inoreader_sync: syncMode,
      checks,
      passing: healthyChecks,
      total: totalChecks,
    };
  }
}
