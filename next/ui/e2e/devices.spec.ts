import { expect, test } from "@playwright/test";
import { goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

test("Devices lets a device link and stops, and a core on loopback says no other computer can reach it", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const modal = settingsModal(page);
  await expect(modal.getByText("Link this pluxy to your home")).toBeVisible();

  await modal.getByRole("button", { name: "Let a device link" }).click();
  await expect(modal.getByText("Taking link requests")).toBeVisible();
  await expect(modal.getByText(/only listens on this computer/)).toBeVisible();
  const open = await core.mgmt("GET", "/devices");
  expect((open.body as { linking: { open: boolean } }).linking.open).toBe(true);

  await modal.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(modal.getByRole("button", { name: "Let a device link" })).toBeVisible();
  const closed = await core.mgmt("GET", "/devices");
  expect((closed.body as { linking: { open: boolean } }).linking.open).toBe(false);
});
