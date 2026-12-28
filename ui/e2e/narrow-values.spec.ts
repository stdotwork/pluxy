import { expect, type Locator, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();
test.use({ hasTouch: true, trace: "off", screenshot: "off", video: "off" });

const lines = (text: Locator) =>
  text.evaluate((node) => {
    const range = document.createRange();
    range.selectNodeContents(node);
    return new Set([...range.getClientRects()].map((r) => Math.round(r.top))).size;
  });

for (const theme of ["", "pluxy/paper"]) {
  test(`a revealed key stays readable beside its actions on a phone in ${theme || "default"}`, async ({
    page,
  }) => {
    await core.mgmt("PUT", "/theme", { id: theme });
    await openPanel(page, core, "/panel/#/tools");
    await signIn(page, core);
    await page.evaluate(() => {
      Object.defineProperty(navigator, "clipboard", { value: { writeText: async () => {} } });
      document.execCommand = () => false;
    });
    const keys = page.getByRole("region", { name: "Keys", exact: true });
    for (const width of [320, 390]) {
      await page.setViewportSize({ width, height: 640 });
      await keys.getByRole("button", { name: "Show key", exact: true }).first().tap();
      const notice = keys.locator('[data-part="key-notice"]');
      const value = notice.locator('[data-part="key-value"]');
      await expect(value).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      expect.soft(await lines(value)).toBeLessThanOrEqual(4);
      await notice.getByRole("button", { name: "Copy", exact: true }).tap();
      await expect(notice.getByRole("button", { name: "Copied", exact: true })).toBeVisible();
      expect.soft(await lines(value)).toBeLessThanOrEqual(4);
      await notice.getByRole("button", { name: "Close" }).tap();
      await expect(value).toHaveCount(0);
    }
  });

  test(`About keeps the address and a settings error readable on a phone in ${theme || "default"}`, async ({
    page,
  }) => {
    await core.mgmt("PUT", "/theme", { id: theme });
    const status = await core.mgmt<{ desired: object }>("GET", "/status");
    await page.route("**/v0/management/status", (route) =>
      route.fulfill({
        json: { ...status.body, desired: { ...status.body.desired, error: "listen: port in use" } },
      }),
    );
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "About");
    const facts = page.locator(".about-facts");
    const address = facts.getByText(core.base, { exact: true });
    const error = facts.getByText(/listen: port in use/);
    await expect(error).toBeVisible();
    for (const width of [320, 390]) {
      await page.setViewportSize({ width, height: 640 });
      await page.evaluate(() => document.fonts.ready);
      expect.soft(await lines(address)).toBe(1);
      expect.soft(await lines(error)).toBeLessThanOrEqual(6);
    }
  });
}
