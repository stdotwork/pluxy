import { expect, test } from "@playwright/test";
import { goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

test("Remote access shows how other computers reach pluxy, and Devices points to it", async ({ page }) => {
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
  await modal.getByRole("button", { name: "Let a device link" }).click();
  await expect(modal.getByText(/only listens on this computer/)).toBeVisible();
  await modal
    .getByRole("region", { name: "Linking" })
    .getByRole("link", { name: "Remote access", exact: true })
    .click();
  await expect(modal.getByRole("heading", { level: 1 })).toHaveText("Remote access");
  await core.mgmt("DELETE", "/devices/linking");
});
