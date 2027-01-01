import type { Locator, Page } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for the desktop Acolyte report detail page
 * (/acolyte/reports/{id}). Auto-polling kicks in when the URL carries
 * `?run=<runId>` so the user does not need to press Generate manually.
 */
export class DesktopAcolyteReportPage extends BasePage {
	private readonly reportId: string;

	readonly title: Locator;
	readonly generatingStatus: Locator;
	readonly updatedBanner: Locator;
	readonly generateButton: Locator;
	readonly errorBanner: Locator;

	constructor(page: Page, reportId = "rep-001") {
		super(page);
		this.reportId = reportId;
		this.title = page.getByRole("heading", { level: 1 });
		this.generatingStatus = page.getByText(/writing edition/i);
		this.updatedBanner = page.getByTestId("update-notice");
		this.generateButton = page.getByRole("button", { name: /^generate/i });
		this.errorBanner = page.getByTestId("report-failure");
	}

	get url(): string {
		return `/acolyte/reports/${this.reportId}`;
	}

	urlWithRun(runId: string): string {
		return `${this.url}?run=${runId}`;
	}

	urlWithAutostartFailed(): string {
		return `${this.url}?autostart_failed=1`;
	}
}
