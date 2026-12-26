import { type Journey, finishSetupLater, signIn } from "./lib.ts";

const DEVICE = process.env.PV_DEVICE ?? "device-1";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  const map = page.locator('[data-part="devices-map"]');
  const node = map.getByRole("button", { name: new RegExp(`^${DEVICE}`) });

  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await step("map", async () => {
    await page.goto(`${core.base}/panel/#/devices`);
    await expect(node).toBeVisible();
  });
  await step("details", async () => {
    await node.click();
    const details = page.getByLabel(`Details: ${DEVICE}`);
    await expect(details.getByRole("button", { name: "Unlink" })).toBeVisible();
    note(`details: ${(await details.innerText()).replace(/\s+/g, " ")}`);
    note(core.cli("device", "list").out);
  });
  await step("provider", async () => {
    if (!(await map.isVisible())) await page.getByRole("button", { name: "Back to the map" }).click();
    await map.locator('[data-node^="provider:"]').first().click();
    await expect(page.getByLabel(/^Details: /)).toBeVisible();
  });
  await step("usage", async () => {
    if (!(await map.isVisible())) await page.getByRole("button", { name: "Back to the map" }).click();
    await node.click();
    await page.getByLabel(`Details: ${DEVICE}`).getByRole("link", { name: /usage/i }).click();
    await expect(page.locator('[data-part="usage-chip"]')).toContainText(DEVICE);
  });
}
