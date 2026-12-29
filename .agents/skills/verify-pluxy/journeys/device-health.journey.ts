import { type Journey, signIn, finishSetupLater } from "./lib.ts";
export default async function (j: Journey) {
  const { page, expect, core, step, note } = j;
  await signIn(j);
  await finishSetupLater(page);
  await page.goto(core.base + "/panel/#/devices");
  const node = page.locator('[data-part="devices-map"]').getByRole("button", { name: /^device-1,/ });
  await step("failed", async () => {
    await expect(node).toContainText("1 failed");
  });
  await step("report", async () => {
    await node.click();
    const details = page.getByLabel("Details: device-1");
    await details.locator("summary").click();
    await expect(details).toContainText("Ready");
    note(core.cli("device", "show", "device-1").out);
  });
  await step("test-at-home", async () => {
    const details = page.getByLabel("Details: device-1");
    await details.getByRole("button", { name: "Test from home" }).click({ timeout: 5000 });
    await expect(details).toContainText("From home · Works", { timeout: 10000 });
    await expect(details.locator('a[href="#/accounts/chatgpt"]').first()).toBeVisible();
  });
  await step("filtered", async () => {
    await page.getByRole("link", { name: "See failed requests" }).click();
    await expect(page.getByText("Model not served").filter({ visible: true }).first()).toBeVisible();
  });
  await step("request-log", async () => {
    await page.locator('[data-part="request-row"]').click();
    const request = page.locator('[data-part="detail"]');
    await expect(request).toContainText("Ran on device-1");
    await expect(request).toContainText("Requests → All requests");
    await expect(request).toContainText("Search requests");
    await expect(request).toContainText("pluxy skips the log when it tries no accounts");
    await expect(request.getByRole("button", { name: /^Copy trace ID / })).toBeVisible();
    await expect(request.locator('a[href^="#/failed-requests/"]')).toHaveCount(0);
  });
}
