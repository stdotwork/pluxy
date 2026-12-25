import { type Journey, finishSetupLater, signIn } from "./lib.ts";

const DEVICE = process.env.PV_DEVICE ?? "device-1";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  const devices = page.locator('[data-part="settings"]').getByRole("region", { name: "Devices", exact: true });
  const group = devices.getByRole("group", { name: "Your home and its devices" });

  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await step("map", async () => {
    await page.goto(`${core.base}/panel/#/settings/devices`);
    await expect(group.getByRole("button", { name: new RegExp(`^${DEVICE}`) })).toBeVisible();
  });
  for (const view of ["Timeline", "Cards", "List"]) {
    await step(view.toLowerCase(), async () => {
      await devices.getByRole("radio", { name: view, exact: true }).check();
      await expect(devices.getByText(DEVICE).first()).toBeVisible();
    });
  }
  await step("details", async () => {
    await devices.getByRole("radio", { name: "Map", exact: true }).check();
    await group.getByRole("button", { name: new RegExp(`^${DEVICE}`) }).click();
    const details = devices.getByRole("region", { name: `Details: ${DEVICE}` });
    await expect(details.getByText(/in the last hour/)).toBeVisible();
    note(`details: ${(await details.innerText()).replace(/\s+/g, " ")}`);
    note(core.cli("device", "list").out);
  });
  await step("usage", async () => {
    await devices.getByRole("link", { name: `View usage for ${DEVICE}` }).click();
    await expect(page.locator('[data-part="usage-chip"]')).toContainText(DEVICE);
  });
}
