import { expect, type Page, test } from "@playwright/test";
import { extensionRow, extensionState, goTo, nav, openPanel, signIn, useCore } from "./support";

const core = useCore();

const isStream = (url: string) => new URL(url).pathname.endsWith("/v0/management/events");

const streamsOf = (page: Page) => {
  const opened: string[] = [];
  page.on("request", (r) => {
    if (isStream(r.url())) opened.push(r.url());
  });
  return opened;
};

test("the panel opens one event stream, and going from page to page opens no other", async ({ page }) => {
  const opened = streamsOf(page);
  await openPanel(page, core);
  await signIn(page, core);
  for (const name of [
    "Accounts",
    "Requests",
    "Usage",
    "Tools",
    "Extensions",
    "Devices",
    "Settings",
    "Overview",
  ]) {
    await goTo(page, name);
    await page.waitForTimeout(500);
  }
  expect(opened).toHaveLength(1);
});

test("a change made after a page was read but before its stream opened still shows", async ({ page }) => {
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route(
    (url) => isStream(url.href),
    async (route) => {
      await held;
      await route.continue();
    },
  );
  await openPanel(page, core, "/panel/#/extensions");
  await signIn(page, core);
  await expect(nav(page)).toBeVisible();
  const row = extensionRow(page, "test/beta");
  const state = extensionState(row);
  await expect(state).toHaveText("Turned off");
  expect((await core.mgmt("POST", "/packages/test/beta/enable")).status).toBe(200);
  await page.waitForTimeout(1_000);
  await expect(state).toHaveText("Turned off");
  release();
  await expect(state).not.toHaveText("Turned off");
  await expect(state).toHaveText("On");
  await expect(row).toBeVisible();
});
