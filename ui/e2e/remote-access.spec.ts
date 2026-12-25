import { expect, test } from "@playwright/test";
import { goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

test("Network shows and copies the listening address, then opens Remote access", async ({
  page,
  context,
}) => {
  const network = await core.mgmt<{ methods: { id: string; detail?: { listen?: string } }[] }>(
    "GET",
    "/network",
  );
  const listen = network.body.methods.find((m) => m.id === "local")?.detail?.listen ?? "";
  expect(listen).not.toBe("");

  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Network");
  const modal = settingsModal(page);
  const listener = modal.getByRole("region", { name: "Listening address" });
  await expect(listener.getByText(listen, { exact: true })).toBeVisible();
  await listener.getByRole("button", { name: `Copy ${listen}`, exact: true }).click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(listen);

  const reach = modal.getByRole("region", { name: "Reach from other computers" });
  await expect(reach.getByText("This computer only", { exact: true })).toBeVisible();
  await expect(reach.getByText("Tailscale", { exact: true })).toBeVisible();
  await reach.getByRole("link", { name: "Manage remote access" }).click();
  await expect(modal.getByRole("heading", { level: 1 })).toHaveText("Remote access");
});

test("Remote access shows how other computers reach pluxy, and Add a computer opens it to the home network", async ({
  page,
}) => {
  const network = await core.mgmt<{ methods: { id: string; detail?: { listen?: string } }[] }>(
    "GET",
    "/network",
  );
  const listen = network.body.methods.find((m) => m.id === "local")?.detail?.listen ?? "";
  expect(listen).not.toBe("");

  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Remote access");
  const modal = settingsModal(page);
  await expect(modal.getByText(`pluxy listens on ${listen} over http.`)).toBeVisible();
  await expect(modal.getByRole("heading", { name: "Local network" })).toBeVisible();
  await expect(modal.getByRole("heading", { name: "Tailscale" })).toBeVisible();
  await expect(modal.getByRole("switch", { name: "Share on your tailnet" })).toBeVisible();

  await goTo(page, "Devices");
  await page.getByRole("button", { name: "Add a computer" }).click();
  const dialog = page.getByRole("dialog", { name: "Add a computer" });
  await dialog.getByRole("button", { name: "Use the home network" }).click();
  await expect(dialog.getByText(/pluxy link pxj_/)).toBeVisible();
  const moved = await core.mgmt<{ listen: string; listen_after_restart?: string }>("GET", "/settings");
  expect(moved.body.listen).toMatch(/^0\.0\.0\.0:\d+$/);
  expect(moved.body.listen_after_restart).toBeUndefined();
  await core.mgmt("PATCH", "/settings", { listen });
});
