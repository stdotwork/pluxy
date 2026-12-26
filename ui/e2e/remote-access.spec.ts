import { expect, test } from "@playwright/test";
import { goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

test("Access opens pluxy to other computers at once, and closes it again", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Access");
  const modal = settingsModal(page);
  const others = modal.getByRole("region", { name: "Other computers", exact: true });
  const open = others.getByRole("switch", { name: "Open to other computers" });
  await expect(open).not.toBeChecked();
  await open.check();
  const listen = () =>
    core.mgmt<{ listen: string }>("GET", "/settings").then(
      (r) => r.body.listen,
      () => "switching",
    );
  await expect.poll(listen).toMatch(/^0\.0\.0\.0:\d+$/);
  await open.uncheck();
  await expect.poll(listen).toMatch(/^127\.0\.0\.1:\d+$/);
});

test("Access shows Tailscale and the management key, and Add a computer opens pluxy to your local network", async ({
  page,
}) => {
  const { listen } = (await core.mgmt<{ listen: string }>("GET", "/settings")).body;
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Access");
  const modal = settingsModal(page);
  await expect(modal.getByRole("heading", { name: "Tailscale" })).toBeVisible();
  await expect(modal.getByRole("switch", { name: "Share on your tailnet" })).toBeVisible();
  await expect(modal.getByRole("button", { name: "Replace key", exact: true })).toBeVisible();

  await goTo(page, "Devices");
  await page.getByRole("button", { name: "Add a computer" }).click();
  const dialog = page.getByRole("complementary", { name: "Add a computer" });
  await dialog.getByRole("button", { name: "Use your local network" }).click();
  await expect(dialog.getByText(/pluxy link pxj_/)).toBeVisible();
  const moved = await core.mgmt<{ listen: string; listen_after_restart?: string }>("GET", "/settings");
  expect(moved.body.listen).toMatch(/^0\.0\.0\.0:\d+$/);
  expect(moved.body.listen_after_restart).toBeUndefined();
  await core.mgmt("PATCH", "/settings", { listen });
});
