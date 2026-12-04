import { afterEach, beforeEach, describe, it } from "@std/testing/bdd";
import { assertEquals, assertThrows } from "@std/testing/asserts";
import {
  ConfigManager,
  parseInoreaderSyncMode,
} from "../../../src/infra/config.ts";

describe(
  "ConfigManager",
  { sanitizeResources: false, sanitizeOps: false },
  () => {
    let originalEnv: Record<string, string | undefined>;

    beforeEach(() => {
      originalEnv = {
        INOREADER_SYNC: Deno.env.get("INOREADER_SYNC"),
        INOREADER_CLIENT_ID: Deno.env.get("INOREADER_CLIENT_ID"),
        INOREADER_CLIENT_SECRET: Deno.env.get("INOREADER_CLIENT_SECRET"),
        INOREADER_REDIRECT_URI: Deno.env.get("INOREADER_REDIRECT_URI"),
        TOKEN_STORAGE_PATH: Deno.env.get("TOKEN_STORAGE_PATH"),
        RETRY_MAX_ATTEMPTS: Deno.env.get("RETRY_MAX_ATTEMPTS"),
        LOG_LEVEL: Deno.env.get("LOG_LEVEL"),
        NODE_ENV: Deno.env.get("NODE_ENV"),
        DENO_ENV: Deno.env.get("DENO_ENV"),
      };
    });

    afterEach(() => {
      for (const [key, value] of Object.entries(originalEnv)) {
        if (value === undefined) {
          Deno.env.delete(key);
        } else {
          Deno.env.set(key, value);
        }
      }
      // Reset singleton cache
      ConfigManager.getInstance().resetCache();
    });

    it("should validate config when INOREADER_SYNC=enabled and required env vars are set", () => {
      Deno.env.set("INOREADER_SYNC", "enabled");
      Deno.env.set("INOREADER_CLIENT_ID", "valid-client-id-12345");
      Deno.env.set("INOREADER_CLIENT_SECRET", "valid-client-secret-12345");

      const config = ConfigManager.getInstance();
      assertEquals(config.validateConfig(), true);
    });

    it("should validate config when INOREADER_SYNC=disabled without Inoreader credentials", () => {
      Deno.env.set("INOREADER_SYNC", "disabled");
      Deno.env.delete("INOREADER_CLIENT_ID");
      Deno.env.delete("INOREADER_CLIENT_SECRET");

      const config = ConfigManager.getInstance();
      assertEquals(config.validateConfig(), true);
      assertEquals(config.getInoreaderSyncMode(), "disabled");
    });

    it("should fail fast when INOREADER_SYNC is unset or invalid", () => {
      Deno.env.delete("INOREADER_SYNC");
      Deno.env.set("INOREADER_CLIENT_ID", "valid-client-id-12345");
      Deno.env.set("INOREADER_CLIENT_SECRET", "valid-client-secret-12345");

      const config = ConfigManager.getInstance();
      assertThrows(
        () => config.getInoreaderSyncMode(),
        Error,
        "INOREADER_SYNC",
      );
      assertEquals(config.validateConfig(), false);

      for (const bad of ["", "false", "true", "off", "ENABLED", "DISABLED"]) {
        assertThrows(
          () => parseInoreaderSyncMode(bad),
          Error,
          "INOREADER_SYNC",
        );
        Deno.env.set("INOREADER_SYNC", bad);
        assertEquals(config.validateConfig(), false);
      }
    });

    it("should fail validation when env vars are missing in enabled mode", () => {
      Deno.env.set("INOREADER_SYNC", "enabled");
      Deno.env.delete("INOREADER_CLIENT_ID");
      Deno.env.delete("INOREADER_CLIENT_SECRET");

      const config = ConfigManager.getInstance();
      assertEquals(config.validateConfig(), false);
    });

    it("should reject placeholder values in enabled mode", () => {
      Deno.env.set("INOREADER_SYNC", "enabled");
      Deno.env.set("INOREADER_CLIENT_ID", "demo-client-id");
      Deno.env.set("INOREADER_CLIENT_SECRET", "valid-client-secret-12345");

      const config = ConfigManager.getInstance();
      assertEquals(config.validateConfig(), false);
    });

    it("should reject too-short values in enabled mode", () => {
      Deno.env.set("INOREADER_SYNC", "enabled");
      Deno.env.set("INOREADER_CLIENT_ID", "ab");
      Deno.env.set("INOREADER_CLIENT_SECRET", "valid-client-secret-12345");

      const config = ConfigManager.getInstance();
      assertEquals(config.validateConfig(), false);
    });

    it("should return credentials from env", () => {
      Deno.env.set("INOREADER_CLIENT_ID", "test-client-id-12345");
      Deno.env.set("INOREADER_CLIENT_SECRET", "test-secret-12345");
      Deno.env.set(
        "INOREADER_REDIRECT_URI",
        "http://localhost:9090/callback",
      );

      const config = ConfigManager.getInstance();
      const creds = config.getInoreaderCredentials();

      assertEquals(creds.client_id, "test-client-id-12345");
      assertEquals(creds.client_secret, "test-secret-12345");
      assertEquals(creds.redirect_uri, "http://localhost:9090/callback");
    });

    it("should fall back to the _FILE variant (Docker/Compose secrets) when the plain env var is unset", async () => {
      const tmpFile = await Deno.makeTempFile();
      await Deno.writeTextFile(tmpFile, "secret-from-file-12345\n");
      Deno.env.set("INOREADER_SYNC", "enabled");
      Deno.env.delete("INOREADER_CLIENT_SECRET");
      Deno.env.set("INOREADER_CLIENT_SECRET_FILE", tmpFile);
      Deno.env.set("INOREADER_CLIENT_ID", "test-client-id-12345");

      try {
        const config = ConfigManager.getInstance();
        // The file content is trimmed (trailing newline stripped), and the
        // plain env var still wins validateConfig()'s presence check.
        assertEquals(
          config.getEnvOrFile("INOREADER_CLIENT_SECRET"),
          "secret-from-file-12345",
        );
        assertEquals(config.validateConfig(), true);
      } finally {
        Deno.env.delete("INOREADER_CLIENT_SECRET_FILE");
        await Deno.remove(tmpFile);
      }
    });

    it("should prefer the plain env var over the _FILE variant when both are set", async () => {
      const tmpFile = await Deno.makeTempFile();
      await Deno.writeTextFile(tmpFile, "value-from-file\n");
      Deno.env.set("INOREADER_CLIENT_SECRET", "value-from-env");
      Deno.env.set("INOREADER_CLIENT_SECRET_FILE", tmpFile);

      try {
        const config = ConfigManager.getInstance();
        assertEquals(
          config.getEnvOrFile("INOREADER_CLIENT_SECRET"),
          "value-from-env",
        );
      } finally {
        Deno.env.delete("INOREADER_CLIENT_SECRET_FILE");
        await Deno.remove(tmpFile);
      }
    });

    it("should use default redirect URI when not set", () => {
      Deno.env.set("INOREADER_CLIENT_ID", "test-client-id-12345");
      Deno.env.set("INOREADER_CLIENT_SECRET", "test-secret-12345");
      Deno.env.delete("INOREADER_REDIRECT_URI");

      const config = ConfigManager.getInstance();
      const creds = config.getInoreaderCredentials();

      assertEquals(creds.redirect_uri, "http://localhost:8080/callback");
    });

    it("should load config with defaults", async () => {
      const config = ConfigManager.getInstance();
      config.resetCache();
      const opts = await config.loadConfig();

      assertEquals(opts.retry.max_attempts, 3);
      assertEquals(opts.retry.base_delay, 1000);
      assertEquals(opts.network.http_timeout, 30000);
      assertEquals(opts.network.connectivity_check, true);
    });

    it("should load config from env overrides", async () => {
      Deno.env.set("RETRY_MAX_ATTEMPTS", "5");
      Deno.env.set("HTTP_TIMEOUT", "60000");
      Deno.env.set("LOG_LEVEL", "debug");

      const config = ConfigManager.getInstance();
      config.resetCache();
      const opts = await config.loadConfig();

      assertEquals(opts.retry.max_attempts, 5);
      assertEquals(opts.network.http_timeout, 60000);
      assertEquals(opts.logger.level, "DEBUG");
    });

    it("should detect production mode", () => {
      const config = ConfigManager.getInstance();

      Deno.env.delete("NODE_ENV");
      Deno.env.delete("DENO_ENV");
      assertEquals(config.isProductionMode(), false);

      Deno.env.set("NODE_ENV", "production");
      assertEquals(config.isProductionMode(), true);

      Deno.env.delete("NODE_ENV");
      Deno.env.set("DENO_ENV", "production");
      assertEquals(config.isProductionMode(), true);
    });

    it("should cache config after first load", async () => {
      const config = ConfigManager.getInstance();
      config.resetCache();

      Deno.env.set("RETRY_MAX_ATTEMPTS", "7");
      const opts1 = await config.loadConfig();
      assertEquals(opts1.retry.max_attempts, 7);

      // Change env var, but cache should return same value
      Deno.env.set("RETRY_MAX_ATTEMPTS", "10");
      const opts2 = await config.loadConfig();
      assertEquals(opts2.retry.max_attempts, 7); // cached
    });
  },
);
