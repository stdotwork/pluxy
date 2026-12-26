import { expect, type Page, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const LATER_MS = 18_000;
const EVERY_READ = /\/v0\/management\/(?!events)/;
const refresh = (page: Page) => page.getByRole("button", { name: "Refresh", exact: true });
const state = (page: Page) => page.locator('[data-part="page-refresh"]:not([inert] *)');
const warnings = (page: Page) => page.locator(":is(.refresh-notice, .stale-notice):not([inert] *)");

for (const { hash, polls, follows } of [
  { hash: "home", polls: true },
  { hash: "accounts", polls: true },
  { hash: "accounts/work-max", polls: true },
  { hash: "requests", polls: false },
  { hash: "logs", polls: false, follows: true },
  { hash: "settings/config-file", polls: false },
]) {
  test(`when pluxy stops answering, ${hash} says so once, and Try again recovers`, async ({ page }) => {
    test.setTimeout(120_000);
    await openPanel(page, core);
    await signIn(page, core);
    await page.goto(`${core.base}/panel/#/${hash}`);
    await expect(refresh(page)).toBeVisible();
    await refresh(page).click();
    await expect(state(page)).toHaveAttribute("data-phase", /done|idle/, { timeout: 30_000 });
    let hung = true;
    await page.route(EVERY_READ, (route) => (hung ? undefined : route.fallback()));
    await refresh(page).click();
    await expect(state(page)).toHaveAttribute("data-phase", "running");
    await expect(state(page)).toHaveAttribute("data-phase", "failed", { timeout: 45_000 });
    await expect(warnings(page)).toHaveCount(1);
    if (polls) await page.waitForTimeout(LATER_MS);
    await expect(warnings(page)).toHaveCount(1);
    await expect(warnings(page)).toContainText("Could not refresh");
    if (follows) await page.getByRole("switch", { name: "Follow new lines", exact: true }).uncheck();
    hung = false;
    await warnings(page).getByRole("button", { name: "Try again" }).click();
    await expect(state(page)).toHaveAttribute("data-phase", /done|idle/, { timeout: 45_000 });
    await expect(warnings(page)).toHaveCount(0);
  });
}
