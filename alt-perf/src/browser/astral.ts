/**
 * Browser automation wrapper using Astral (Deno-native Puppeteer)
 */
import { type Browser, launch, type Page } from "@astral/astral";
import { DEFAULT_DEVICE_PROFILE, DEVICE_PROFILES, type DeviceProfile } from "../config/schema.ts";
import { debug, info, warn } from "../utils/logger.ts";

export interface BrowserOptions {
  headless: boolean;
  viewport?: { width: number; height: number };
  userAgent?: string;
  /** Base URL used to derive cookie Secure / sourceScheme / sourcePort. */
  baseUrl?: string;
}

export interface SessionCookie {
  name: string;
  value: string;
  domain: string;
  path: string;
  httpOnly?: boolean;
  sameSite?: "Lax" | "Strict" | "None";
  expires?: number;
}

/**
 * Browser manager for performance testing
 */
export class BrowserManager {
  private browser: Browser | null = null;
  private options: BrowserOptions;

  constructor(options: BrowserOptions = { headless: true }) {
    this.options = options;
  }

  /**
   * Launch browser instance
   */
  async launch(): Promise<Browser> {
    if (this.browser) {
      return this.browser;
    }

    // Use system Chromium if available (for Docker/Alpine compatibility)
    const chromePath = Deno.env.get("CHROME_BIN") ||
      Deno.env.get("PUPPETEER_EXECUTABLE_PATH");

    debug("Launching browser", {
      headless: this.options.headless,
      path: chromePath || "bundled",
    });

    this.browser = await launch({
      headless: this.options.headless,
      path: chromePath,
      args: [
        "--no-sandbox",
        "--disable-setuid-sandbox",
        "--disable-dev-shm-usage",
        "--disable-gpu",
        "--disable-software-rasterizer",
        "--disable-breakpad",
        "--headless=new",
        // Removed --single-process as it can cause instability
        "--disable-extensions",
        "--disable-background-networking",
        "--disable-sync",
        "--disable-translate",
        "--metrics-recording-only",
        "--no-first-run",
        "--safebrowsing-disable-auto-update",
      ],
    });

    info("Browser launched");
    return this.browser;
  }

  /**
   * Create a new page with device profile
   */
  async createPage(
    deviceName: string = "desktop-chrome",
    cookies?: SessionCookie[],
  ): Promise<Page> {
    const browser = this.browser ?? await this.launch();

    const device = this.resolveDeviceProfile(deviceName);
    debug("Creating page", { device: device.name });

    const page = await browser.newPage();

    // Set viewport
    await page.setViewportSize({
      width: device.viewport.width,
      height: device.viewport.height,
    });

    // Set cookies if provided — Secure / scheme / port follow base URL.
    if (cookies && cookies.length > 0) {
      const baseUrl = this.options.baseUrl ||
        Deno.env.get("PERF_BASE_URL") ||
        "http://localhost";
      const parsed = new URL(baseUrl);
      const isSecure = parsed.protocol === "https:";
      const sourcePort = parsed.port ? Number(parsed.port) : isSecure ? 443 : 80;

      await page.setCookies(
        cookies.map((cookie) => ({
          name: cookie.name,
          value: cookie.value,
          domain: cookie.domain,
          path: cookie.path,
          expires: cookie.expires ?? -1,
          size: cookie.name.length + cookie.value.length,
          httpOnly: cookie.httpOnly ?? false,
          secure: isSecure,
          session: cookie.expires === undefined,
          sameSite: cookie.sameSite ?? "Lax",
          priority: "Medium" as const,
          sameParty: false,
          sourceScheme: (isSecure ? "Secure" : "NonSecure") as
            | "Secure"
            | "NonSecure",
          sourcePort,
        })),
      );
      debug("Cookies set", { count: cookies.length, secure: isSecure });
    }

    return page;
  }

  /**
   * Navigate to URL and wait for load
   */
  async navigateTo(
    page: Page,
    url: string,
    options: { waitFor?: string; timeout?: number } = {},
  ): Promise<{ loadTime: number }> {
    const startTime = performance.now();
    const timeout = options.timeout ?? 30000; // Default 30 second timeout

    debug("Navigating to", { url, timeout });

    // Race between navigation and timeout. If the timeout wins, the loser
    // promise is left pending and must not be allowed to reject unhandled
    // later, and its timer must be cleared so it doesn't outlive the race.
    const gotoPromise = page.goto(url, { waitUntil: "networkidle2" });
    gotoPromise.catch(() => {});

    let navigationTimer: ReturnType<typeof setTimeout> | undefined;
    const timeoutPromise = new Promise<never>((_, reject) => {
      navigationTimer = setTimeout(() => {
        reject(new Error(`Navigation timeout after ${timeout}ms: ${url}`));
      }, timeout);
    });

    try {
      await Promise.race([gotoPromise, timeoutPromise]);
    } finally {
      clearTimeout(navigationTimer);
    }

    // Wait for specific element if specified
    if (options.waitFor) {
      const selectorPromise = page.waitForSelector(options.waitFor, {
        timeout: 10000,
      });
      selectorPromise.catch(() => {});

      let selectorTimer: ReturnType<typeof setTimeout> | undefined;
      const selectorTimeoutPromise = new Promise<never>((_, reject) => {
        selectorTimer = setTimeout(
          () => reject(new Error(`Selector timeout: ${options.waitFor}`)),
          10000,
        );
      });

      try {
        await Promise.race([selectorPromise, selectorTimeoutPromise]);
      } finally {
        clearTimeout(selectorTimer);
      }
    }

    const loadTime = performance.now() - startTime;
    debug("Page loaded", { url, loadTime: `${loadTime.toFixed(0)}ms` });

    return { loadTime };
  }

  /**
   * Close browser instance
   */
  async close(): Promise<void> {
    if (this.browser) {
      debug("Closing browser");
      await this.browser.close();
      this.browser = null;
      info("Browser closed");
    }
  }

  /**
   * Get device profile by name
   */
  getDeviceProfile(name: string): DeviceProfile {
    return this.resolveDeviceProfile(name);
  }

  private resolveDeviceProfile(name: string): DeviceProfile {
    const profile = DEVICE_PROFILES[name];
    if (profile) return profile;
    warn(`Unknown device profile "${name}", falling back to desktop-chrome`);
    return DEFAULT_DEVICE_PROFILE;
  }

  /**
   * List available device profiles
   */
  listDeviceProfiles(): string[] {
    return Object.keys(DEVICE_PROFILES);
  }
}

/**
 * Create a configured browser manager
 */
export function createBrowserManager(options?: BrowserOptions): BrowserManager {
  return new BrowserManager(options);
}

// Re-export types
export type { Browser, Page };
