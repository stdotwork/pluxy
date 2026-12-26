import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

async function ask(name: string, id: string): Promise<{ id: string; match: string }> {
  const r = await fetch(`${core.base}/v0/link/requests`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ core_id: id.repeat(16), name, os: "darwin", version: "1.4.0" }),
  });
  expect(r.status).toBe(202);
  return r.json();
}

for (const width of [390, 1280]) {
  test(`a computer that wants to link is answered from Home at ${width}px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Overview");
    await core.mgmt("POST", "/devices/linking", {});
    const { match: words } = await ask("stranger", "c3");
    const stranger = page.getByRole("article", { name: "Link request from stranger" });
    await expect(stranger).toContainText(words);
    await expect(stranger.getByRole("combobox")).toHaveCount(0);
    await stranger.getByRole("button", { name: "Decline" }).click();
    await expect(stranger).toHaveCount(0);

    await ask("laptop", "d4");
    const laptop = page.getByRole("article", { name: "Link request from laptop" });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await laptop.getByRole("button", { name: "Approve" }).click();
    await expect(page.getByText("laptop is linked.")).toBeVisible();
    await expect(laptop).toHaveCount(0);
    await page
      .getByRole("region", { name: "laptop" })
      .locator("..")
      .getByRole("button", { name: "Done" })
      .click();
    await expect(page.getByText("laptop is linked.")).toHaveCount(0);
    const { body } = await core.mgmt<{ devices: { id: string; name: string }[] }>("GET", "/devices");
    expect(body.devices.map((d) => d.name)).toEqual(["laptop"]);
    for (const d of body.devices) await core.mgmt("DELETE", `/devices/${d.id}`);
    await core.mgmt("DELETE", "/devices/linking");
  });
}

for (const [width, place] of [
  [390, "Devices"],
  [1280, "Overview"],
] as const) {
  test(`${place} previews the group and asks again after changes at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await core.mgmt("POST", "/devices/linking", {});
    const member = await ask("office", "a4");
    expect((await core.mgmt("POST", `/devices/requests/${member.id}/approve`, {})).status).toBe(200);
    const save = async (all: boolean) => {
      const result = await core.mgmt("PUT", "/devices/group", {
        name: "Studio",
        devices: ["a4".repeat(16)],
        limited_to: all ? null : [],
        ...(all ? { all_client_keys: true } : { client_key_ids: [] }),
      });
      expect(result.status).toBe(200);
    };
    await save(true);
    await ask("guest", "b4");
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, place);
    const guest = page.getByRole("article", { name: "Link request from guest" });
    const group = guest.getByRole("combobox", { name: "Computer group" });
    const approve = guest.getByRole("button", { name: "Approve" });
    async function choose(name: string) {
      await group.click();
      await page.getByRole("option", { name, exact: true }).click();
    }
    await expect(group).toHaveText("No group");
    await guest.getByText("Only chosen", { exact: true }).click();
    await guest.getByRole("checkbox").first().uncheck();
    await choose("Studio");
    await expect(guest).toContainText("including new accounts and API keys");
    await expect(guest).toContainText("including new keys and guest keys");
    await expect(guest.getByRole("checkbox")).toHaveCount(0);
    await choose("No group");
    await expect(guest.getByRole("checkbox").first()).not.toBeChecked();
    await choose("Studio");
    await save(false);
    await expect(approve).toBeDisabled();
    await expect(guest).toContainText("Choose again before approving");
    await choose("Studio");
    await expect(guest).toContainText("Gets no accounts");
    await expect(guest).toContainText("No tool keys from home");
    await expect(guest).toContainText("New tool keys stay off");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await approve.click();
    await expect(page.getByText("Joined Studio.")).toBeVisible();
    const { body } = await core.mgmt<{ devices: { id: string; name: string }[] }>("GET", "/devices");
    expect(body.devices.find((d) => d.name === "guest")).toMatchObject({
      group: "Studio",
      limited_to: [],
      client_key_ids: [],
    });
    for (const d of body.devices) await core.mgmt("DELETE", `/devices/${d.id}`);
    await core.mgmt("DELETE", "/devices/linking");
  });
}
