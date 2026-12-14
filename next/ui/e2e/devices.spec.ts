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
  await expect(modal.getByRole("link", { name: "Open to other computers" })).toBeVisible();
  await expect(modal.getByText(/pluxy link http/)).toHaveCount(0);
  const open = await core.mgmt("GET", "/devices");
  expect((open.body as { linking: { open: boolean } }).linking.open).toBe(true);

  await modal.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(modal.getByRole("button", { name: "Let a device link" })).toBeVisible();
  const closed = await core.mgmt("GET", "/devices");
  expect((closed.body as { linking: { open: boolean } }).linking.open).toBe(false);
});

test("Link to a home says in plain words when nothing answers at the address", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const modal = settingsModal(page);
  await modal.getByRole("button", { name: "Link to a home" }).click();
  await modal.getByLabel("Your home's address").fill("http://127.0.0.1:1");
  await modal.getByRole("button", { name: "Ask to link" }).click();
  await expect(modal.getByText("Nothing answered at that address.", { exact: false })).toBeVisible();
  const link = await core.mgmt("GET", "/link");
  expect((link.body as { state: string }).state).toBe("none");
});
