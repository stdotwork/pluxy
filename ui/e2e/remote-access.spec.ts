import { expect, test } from "@playwright/test";
import { goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

test("Access opens pluxy to other computers after a warning, and says when only a restart is left", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Access");
  const modal = settingsModal(page);
  const others = modal.getByRole("region", { name: "Other computers", exact: true });
  const open = others.getByRole("switch", { name: "Open to other computers" });
  await expect(open).not.toBeChecked();
  await open.check();
  await expect(others.getByText(/Until pluxy restarts, it answers at 127\.0\.0\.1:\d+/)).toBeVisible();
  const waiting = await core.mgmt<{ listen_after_restart?: string }>("GET", "/settings");
  expect(waiting.body.listen_after_restart).toMatch(/^0\.0\.0\.0:\d+$/);
  await open.uncheck();
  await expect
    .poll(async () => (await core.mgmt<{ listen_after_restart?: string }>("GET", "/settings")).body)
    .not.toHaveProperty("listen_after_restart");
});

test("Access shows Tailscale and the management key, and Add a computer points to it", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Access");
  const modal = settingsModal(page);
  await expect(modal.getByRole("heading", { name: "Tailscale" })).toBeVisible();
  await expect(modal.getByRole("switch", { name: "Share on your tailnet" })).toBeVisible();
  await expect(modal.getByRole("button", { name: "Replace key", exact: true })).toBeVisible();

  await goTo(page, "Devices");
  await page.getByRole("button", { name: "Add a computer" }).click();
  const dialog = page.getByRole("dialog", { name: "Add a computer" });
  await expect(dialog.getByText(/only listens on this computer/)).toBeVisible();
  await dialog.getByRole("link", { name: "Open to other computers", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(modal.getByRole("heading", { level: 1 })).toHaveText("Access");
});
