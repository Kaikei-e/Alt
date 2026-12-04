import { describe, it } from "@std/testing/bdd";
import {
  assertEquals,
  assertRejects,
  assertThrows,
} from "@std/testing/asserts";
import { stub } from "@std/testing/mock";
import { DaemonLoop, runDisabledDaemon } from "../../../src/handler/daemon.ts";
import type { RefreshTokenUsecase } from "../../../src/usecase/refresh_token.ts";
import type { GetTokenUsecase } from "../../../src/usecase/get_token.ts";
import type { OAuthServer } from "../../../src/handler/oauth_server.ts";
import type {
  AuthenticationResult,
  SecretData,
} from "../../../src/domain/types.ts";

describe("DaemonLoop", {
  sanitizeResources: false,
  sanitizeOps: false,
}, () => {
  it("should fail fast when required dependencies are missing", () => {
    const refresh = {} as RefreshTokenUsecase;
    const getToken = {} as GetTokenUsecase;
    const oauth = {} as OAuthServer;

    assertThrows(
      () =>
        new DaemonLoop(null as unknown as RefreshTokenUsecase, getToken, oauth),
      Error,
      "DaemonLoop: all dependencies (refreshUsecase, getTokenUsecase, oauthServer) are required and must be wired at composition root",
    );
    assertThrows(
      () => new DaemonLoop(refresh, null as unknown as GetTokenUsecase, oauth),
      Error,
      "DaemonLoop: all dependencies (refreshUsecase, getTokenUsecase, oauthServer) are required and must be wired at composition root",
    );
    assertThrows(
      () => new DaemonLoop(refresh, getToken, null as unknown as OAuthServer),
      Error,
      "DaemonLoop: all dependencies (refreshUsecase, getTokenUsecase, oauthServer) are required and must be wired at composition root",
    );
  });

  it("should trigger refresh when token expires in less than 2 hours", async () => {
    let refreshCalled = false;
    const mockRefresh = {
      execute: () => {
        refreshCalled = true;
        return Promise.resolve({ success: true } as AuthenticationResult);
      },
    } as unknown as RefreshTokenUsecase;

    const expiringDate = new Date(Date.now() + 60 * 60 * 1000).toISOString(); // 1 hour from now
    const mockGetToken = {
      execute: () =>
        Promise.resolve({
          access_token: "access",
          refresh_token: "valid-refresh-token",
          expires_at: expiringDate,
          updated_at: new Date().toISOString(),
        } as SecretData),
    } as unknown as GetTokenUsecase;

    const mockOAuth = {
      start: () => {},
    } as unknown as OAuthServer;

    const daemon = new DaemonLoop(mockRefresh, mockGetToken, mockOAuth);
    await (daemon as unknown as { checkAndRefreshToken(): Promise<void> })
      .checkAndRefreshToken();

    assertEquals(refreshCalled, true);
  });

  it("should skip refresh when token is still valid (> 2 hours)", async () => {
    let refreshCalled = false;
    const mockRefresh = {
      execute: () => {
        refreshCalled = true;
        return Promise.resolve({ success: true } as AuthenticationResult);
      },
    } as unknown as RefreshTokenUsecase;

    const validDate = new Date(Date.now() + 5 * 60 * 60 * 1000).toISOString(); // 5 hours from now
    const mockGetToken = {
      execute: () =>
        Promise.resolve({
          access_token: "access",
          refresh_token: "valid-refresh-token",
          expires_at: validDate,
          updated_at: new Date().toISOString(),
        } as SecretData),
    } as unknown as GetTokenUsecase;

    const mockOAuth = {
      start: () => {},
    } as unknown as OAuthServer;

    const daemon = new DaemonLoop(mockRefresh, mockGetToken, mockOAuth);
    await (daemon as unknown as { checkAndRefreshToken(): Promise<void> })
      .checkAndRefreshToken();

    assertEquals(refreshCalled, false);
  });

  it("should skip refresh when no refresh token exists", async () => {
    let refreshCalled = false;
    const mockRefresh = {
      execute: () => {
        refreshCalled = true;
        return Promise.resolve({ success: true } as AuthenticationResult);
      },
    } as unknown as RefreshTokenUsecase;

    const mockGetToken = {
      execute: () => Promise.resolve(null),
    } as unknown as GetTokenUsecase;

    const mockOAuth = {
      start: () => {},
    } as unknown as OAuthServer;

    const daemon = new DaemonLoop(mockRefresh, mockGetToken, mockOAuth);
    await (daemon as unknown as { checkAndRefreshToken(): Promise<void> })
      .checkAndRefreshToken();

    assertEquals(refreshCalled, false);
  });

  it("should reject from start() and not enter the refresh loop when OAuthServer.start() throws", async () => {
    let refreshLoopEntered = false;
    let abortDaemon: (() => void) | undefined;

    const addSigStub = stub(
      Deno,
      "addSignalListener",
      (_sig: Deno.Signal, handler: () => void) => {
        abortDaemon = handler;
      },
    );
    const removeSigStub = stub(
      Deno,
      "removeSignalListener",
      () => {},
    );

    const mockRefresh = {
      execute: () => {
        refreshLoopEntered = true;
        return Promise.resolve({ success: true } as AuthenticationResult);
      },
    } as unknown as RefreshTokenUsecase;

    const mockGetToken = {
      execute: () => {
        refreshLoopEntered = true;
        setTimeout(() => abortDaemon?.(), 5);
        return Promise.resolve(null);
      },
    } as unknown as GetTokenUsecase;

    const mockOAuth = {
      start: () => {
        throw new Error("AddrInUse: address already in use");
      },
    } as unknown as OAuthServer;

    const daemon = new DaemonLoop(mockRefresh, mockGetToken, mockOAuth);

    try {
      await assertRejects(
        () => daemon.start(),
        Error,
        "AddrInUse: address already in use",
      );
      assertEquals(refreshLoopEntered, false);
    } finally {
      addSigStub.restore();
      removeSigStub.restore();
    }
  });

  it("runDisabledDaemon stays idle until aborted", async () => {
    const ac = new AbortController();
    let settled = false;
    const done = runDisabledDaemon(ac.signal).then(() => {
      settled = true;
    });

    await new Promise((resolve) => setTimeout(resolve, 30));
    assertEquals(settled, false);

    ac.abort();
    await done;
    assertEquals(settled, true);
  });
});
