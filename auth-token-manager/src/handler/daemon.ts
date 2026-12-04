/**
 * Daemon loop handler - manages token refresh lifecycle
 * Uses sequential execution (no setInterval overlap risk)
 */

import type { RefreshTokenUsecase } from "../usecase/refresh_token.ts";
import type { GetTokenUsecase } from "../usecase/get_token.ts";
import type { OAuthServer } from "./oauth_server.ts";
import { logger } from "../infra/logger.ts";

const CHECK_INTERVAL_MS = 5 * 60 * 1000; // 5 minutes
const TWO_HOURS_MS = 2 * 60 * 60 * 1000;

function delay(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const onAbort = () => {
      clearTimeout(timer);
      reject(new DOMException("Aborted", "AbortError"));
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

/**
 * Keeps the process up idle while INOREADER_SYNC=disabled without wiring any
 * Inoreader client, OAuth server, or refresh loop. Emits one loud structured
 * startup log line and waits for SIGINT/SIGTERM (or an external AbortSignal).
 */
export async function runDisabledDaemon(
  signal?: AbortSignal,
): Promise<void> {
  logger.warn("inoreader_sync_disabled", {
    reason: "INOREADER_SYNC=disabled",
    detail:
      "Inoreader client, refresh loop, and OAuth server are not wired; staying idle",
    how_to_enable:
      "set INOREADER_SYNC=enabled and provide INOREADER_CLIENT_ID and INOREADER_CLIENT_SECRET",
  });

  if (signal?.aborted) {
    return;
  }

  const ac = new AbortController();
  const onExternalAbort = () => ac.abort();
  signal?.addEventListener("abort", onExternalAbort, { once: true });

  const signalHandlers: Array<{ sig: Deno.Signal; handler: () => void }> = [];
  if (!signal) {
    const signals: Deno.Signal[] = ["SIGINT", "SIGTERM"];
    for (const sig of signals) {
      const handler = () => {
        logger.info("Received termination signal, shutting down gracefully", {
          signal: sig,
        });
        ac.abort();
      };
      Deno.addSignalListener(sig, handler);
      signalHandlers.push({ sig, handler });
    }
  }

  try {
    await new Promise<void>((resolve) => {
      if (ac.signal.aborted) {
        resolve();
        return;
      }
      ac.signal.addEventListener("abort", () => resolve(), { once: true });
    });
  } finally {
    signal?.removeEventListener("abort", onExternalAbort);
    for (const { sig, handler } of signalHandlers) {
      Deno.removeSignalListener(sig, handler);
    }
  }
}

export class DaemonLoop {
  constructor(
    private refreshUsecase: RefreshTokenUsecase,
    private getTokenUsecase: GetTokenUsecase,
    private oauthServer: OAuthServer,
  ) {
    if (!refreshUsecase || !getTokenUsecase || !oauthServer) {
      throw new Error(
        "DaemonLoop: all dependencies (refreshUsecase, getTokenUsecase, oauthServer) are required and must be wired at composition root",
      );
    }
  }

  async start(): Promise<void> {
    logger.info("Starting auth-token-manager in DAEMON mode");

    const ac = new AbortController();

    // Graceful shutdown
    const signals: Deno.Signal[] = ["SIGINT", "SIGTERM"];
    for (const signal of signals) {
      Deno.addSignalListener(signal, () => {
        logger.info("Received termination signal, shutting down gracefully", {
          signal,
        });
        ac.abort();
      });
    }

    // Start OAuth server in background
    try {
      this.oauthServer.start(ac.signal);
    } catch (err) {
      logger.error("Failed to start OAuth server", {
        error: err instanceof Error ? err.message : String(err),
      });
      throw err;
    }

    // Token monitor loop
    logger.info("Starting token monitor loop (interval: 5 minutes)");

    try {
      while (!ac.signal.aborted) {
        await this.checkAndRefreshToken();

        try {
          await delay(CHECK_INTERVAL_MS, ac.signal);
        } catch {
          // AbortError - shutdown requested
          break;
        }
      }
    } finally {
      logger.info("Daemon loop stopped");
    }
  }

  private async checkAndRefreshToken(): Promise<void> {
    try {
      const tokenData = await this.getTokenUsecase.execute();

      if (!tokenData || !tokenData.refresh_token) {
        logger.warn(
          "No valid refresh token found - waiting for user authorization",
        );
        return;
      }

      const expiresAt = tokenData.expires_at
        ? new Date(tokenData.expires_at)
        : null;

      if (!expiresAt || isNaN(expiresAt.getTime())) {
        logger.warn(
          "Token exists but has no valid expiry date - refreshing",
          { expires_at: tokenData.expires_at },
        );
        await this.refreshUsecase.execute();
        return;
      }

      const timeUntilExpiry = expiresAt.getTime() - Date.now();

      logger.info("Token status check", {
        expires_at: expiresAt.toISOString(),
        time_until_expiry_minutes: Math.round(timeUntilExpiry / 1000 / 60),
      });

      if (timeUntilExpiry < TWO_HOURS_MS) {
        logger.info(
          "Token expiring soon (< 2 hours) - triggering refresh",
        );
        await this.refreshUsecase.execute();
      } else {
        logger.info("Token is still valid - no action needed");
      }
    } catch (err) {
      logger.error("Failed to check/refresh token", {
        error: err instanceof Error ? err.message : String(err),
      });
    }
  }
}
