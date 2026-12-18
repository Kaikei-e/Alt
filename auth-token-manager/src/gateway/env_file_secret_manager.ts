/**
 * File-based secret management for OAuth tokens (.env format)
 */

import {
  INOREADER_OAUTH_SCOPE,
  type SecretData,
  type TokenResponse,
} from "../domain/types.ts";
import type { SecretManager } from "../port/secret_manager.ts";
import { logger } from "../infra/logger.ts";
import { AsyncMutex } from "../infra/async_mutex.ts";

const UNSAFE_ENV_VALUE_RE = /[\r\n\0]/;

function assertSafeEnvValue(fieldName: string, value: string): void {
  if (UNSAFE_ENV_VALUE_RE.test(value)) {
    throw new Error(
      `Invalid ${fieldName}: contains forbidden control characters (\\r, \\n, or \\0)`,
    );
  }
}

export class EnvFileSecretManager implements SecretManager {
  private readonly writeMutex = new AsyncMutex();

  constructor(private filePath: string) {}

  async updateTokenSecret(tokens: TokenResponse): Promise<void> {
    await this.writeMutex.runExclusive(async () => {
      await this.updateTokenSecretUnlocked(tokens);
    });
  }

  private async updateTokenSecretUnlocked(
    tokens: TokenResponse,
  ): Promise<void> {
    try {
      logger.info("Updating token file");

      assertSafeEnvValue("access_token", tokens.access_token);
      assertSafeEnvValue("refresh_token", tokens.refresh_token);
      if (tokens.token_type !== undefined) {
        assertSafeEnvValue("token_type", tokens.token_type);
      }
      if (tokens.scope !== undefined) {
        assertSafeEnvValue("scope", tokens.scope);
      }

      let content = "";
      try {
        content = await Deno.readTextFile(this.filePath);
      } catch (error) {
        if (!(error instanceof Deno.errors.NotFound)) {
          throw error;
        }
      }

      const lines = content.split("\n");
      const newLines: string[] = [];

      const tokenKeys = [
        "OAUTH2_ACCESS_TOKEN",
        "OAUTH2_REFRESH_TOKEN",
        "OAUTH2_TOKEN_TYPE",
        "OAUTH2_SCOPE",
        "OAUTH2_EXPIRES_AT",
        "OAUTH2_EXPIRES_IN",
        "OAUTH2_UPDATED_AT",
      ];

      for (const line of lines) {
        const trimmed = line.trim();
        if (!trimmed) continue;

        let isTokenKey = false;
        for (const key of tokenKeys) {
          if (trimmed.startsWith(`${key}=`)) {
            isTokenKey = true;
            break;
          }
        }

        if (!isTokenKey) {
          newLines.push(line);
        }
      }

      const expiresIn = Math.floor(
        (tokens.expires_at.getTime() - Date.now()) / 1000,
      );
      const updatedAt = new Date().toISOString();

      newLines.push(`OAUTH2_ACCESS_TOKEN=${tokens.access_token}`);
      newLines.push(`OAUTH2_REFRESH_TOKEN=${tokens.refresh_token}`);
      newLines.push(`OAUTH2_TOKEN_TYPE=${tokens.token_type || "Bearer"}`);
      newLines.push(
        `OAUTH2_SCOPE=${tokens.scope || INOREADER_OAUTH_SCOPE}`,
      );
      newLines.push(`OAUTH2_EXPIRES_AT=${tokens.expires_at.toISOString()}`);
      newLines.push(`OAUTH2_EXPIRES_IN=${expiresIn}`);
      newLines.push(`OAUTH2_UPDATED_AT=${updatedAt}`);

      // Ensure parent directory exists
      const dir = this.filePath.substring(
        0,
        this.filePath.lastIndexOf("/"),
      );
      if (dir) {
        try {
          await Deno.mkdir(dir, { recursive: true });
        } catch {
          // Directory may already exist
        }
      }

      const tmpPath = `${this.filePath}.tmp-${crypto.randomUUID()}`;
      try {
        await Deno.writeTextFile(tmpPath, newLines.join("\n") + "\n", {
          mode: 0o640,
        });
        await Deno.chmod(tmpPath, 0o640);
        const file = await Deno.open(tmpPath, { write: true });
        try {
          await file.sync();
        } finally {
          file.close();
        }
        await Deno.rename(tmpPath, this.filePath);
      } catch (err) {
        try {
          await Deno.remove(tmpPath);
        } catch {
          // Temp file may not exist if writeTextFile failed before creation
        }
        throw err;
      }

      logger.info("Token file updated successfully", {
        expires_at: tokens.expires_at.toISOString(),
        updated_at: updatedAt,
      });
    } catch (error) {
      const errorMessage = error instanceof Error
        ? error.message
        : String(error);
      logger.error("Failed to update token file", { error: errorMessage });
      throw new Error(`File update failed: ${errorMessage}`);
    }
  }

  async getTokenSecret(): Promise<SecretData | null> {
    try {
      const content = await Deno.readTextFile(this.filePath);
      const lines = content.split("\n");

      const data: Record<string, string> = {};

      for (const line of lines) {
        const trimmed = line.trim();
        if (!trimmed || trimmed.startsWith("#")) continue;

        const eqIndex = trimmed.indexOf("=");
        if (eqIndex > 0) {
          const key = trimmed.substring(0, eqIndex).trim();
          const value = trimmed.substring(eqIndex + 1).trim();
          data[key] = value;
        }
      }

      if (!data["OAUTH2_ACCESS_TOKEN"] || !data["OAUTH2_REFRESH_TOKEN"]) {
        return null;
      }

      return {
        access_token: data["OAUTH2_ACCESS_TOKEN"],
        refresh_token: data["OAUTH2_REFRESH_TOKEN"],
        expires_at: data["OAUTH2_EXPIRES_AT"] || "",
        updated_at: data["OAUTH2_UPDATED_AT"] || "",
        token_type: data["OAUTH2_TOKEN_TYPE"] || "Bearer",
        scope: data["OAUTH2_SCOPE"] || INOREADER_OAUTH_SCOPE,
      };
    } catch (error) {
      if (error instanceof Deno.errors.NotFound) {
        return null;
      }
      logger.error("Failed to read token file", {
        error: error instanceof Error ? error.message : String(error),
      });
      throw error;
    }
  }

  async checkSecretExists(): Promise<boolean> {
    try {
      await Deno.stat(this.filePath);
      return true;
    } catch {
      return false;
    }
  }
}
