import { defineConfig, devices } from "@playwright/test";

const viewport = { width: 1280, height: 800 };
const allBrowsers = Boolean(process.env.CI) || process.env.PLUXY_ALL_BROWSERS === "1";
export default defineConfig({
  testDir: "e2e",
  timeout: 120_000,
  workers: 1,
  reporter: process.env.CI ? "list" : "line",
  use: { headless: true, trace: "retain-on-failure" },
  projects: [
    { name: "chromium", use: { ...devices["Desktop Chrome"], viewport, screenshot: "on" } },
    ...(allBrowsers
      ? [
          {
            name: "firefox",
            testMatch: "extension-pages.spec.ts",
            use: { ...devices["Desktop Firefox"], viewport },
          },
          {
            name: "webkit",
            testMatch: "extension-pages.spec.ts",
            use: { ...devices["Desktop Safari"], viewport },
          },
        ]
      : []),
  ],
});
