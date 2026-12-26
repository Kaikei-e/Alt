/// <reference types="@vitest/browser/matchers" />
/// <reference types="@vitest/browser-playwright" />

import { beforeEach } from "vitest";

// Every test of a file runs in one tab, which would hand one test's drafts to the next.
beforeEach(() => sessionStorage.clear());
