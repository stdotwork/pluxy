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

async function askToLink(core: { base: string }, name: string, coreId: string) {
  const r = await fetch(`${core.base}/v0/link/requests`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ core_id: coreId, name, os: "linux", version: "1.4.0" }),
  });
  expect(r.status).toBe(202);
  return (await r.json()) as { id: string; match: string };
}

test("Devices shows the home and its devices as a map, a timeline or cards, and keeps the choice", async ({
  page,
}) => {
  const opened = await core.mgmt("POST", "/devices/linking", {});
  expect(opened.status).toBe(200);
  const linked = await askToLink(core, "studio", "a1".repeat(16));
  const approved = await core.mgmt<{ device: { id: string } }>(
    "POST",
    `/devices/requests/${linked.id}/approve`,
  );
  expect(approved.status).toBe(200);
  const waiting = await askToLink(core, "desk", "b2".repeat(16));

  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const modal = settingsModal(page);
  const devices = modal.getByRole("region", { name: "Devices", exact: true });
  const map = devices.getByRole("group", { name: "Your home and its devices" });
  await expect(devices.getByRole("radio", { name: "Map" })).toBeChecked();

  await map.locator('[data-node="home"]').focus();
  await page.keyboard.press("ArrowDown");
  await expect(map.getByRole("button", { name: /^studio/ })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(map.getByRole("region", { name: "Details: studio" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(map.getByRole("region", { name: "Details: studio" })).toHaveCount(0);
  await expect(map.getByRole("button", { name: /^studio/ })).toBeFocused();

  for (const view of ["Map", "Timeline", "Cards"]) {
    await devices.getByRole("radio", { name: view }).check();
    await expect(map).toHaveAttribute("data-view", view === "Map" ? "graph" : view.toLowerCase());
    const studio = map.getByRole("button", { name: /^studio/ });
    await expect(studio).toContainText("Not connected yet");
    await expect(map.getByRole("button", { name: /^desk/ })).toContainText(waiting.match);
    await studio.click();
    const details = map.getByRole("region", { name: "Details: studio" });
    await expect(details.getByRole("button", { name: "Remove" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(details).toHaveCount(0);
    await expect(modal).toBeVisible();
  }

  await page.reload();
  await expect(settingsModal(page).getByRole("group", { name: "Your home and its devices" })).toHaveAttribute(
    "data-view",
    "cards",
  );

  const reopened = settingsModal(page).getByRole("group", { name: "Your home and its devices" });
  await reopened.getByRole("button", { name: /^studio/ }).click();
  await reopened.getByRole("button", { name: "Remove" }).click();
  await reopened.getByRole("button", { name: "Yes, remove" }).click();
  await expect(reopened.getByRole("button", { name: /^studio/ })).toHaveCount(0);
  const after = await core.mgmt<{ devices: unknown[] }>("GET", "/devices");
  expect(after.body.devices).toEqual([]);

  await core.mgmt("POST", `/devices/requests/${waiting.id}/decline`);
  await core.mgmt("DELETE", "/devices/linking");
});
