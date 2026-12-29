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
    await expect(guest.getByRole("checkbox", { checked: true })).toHaveCount(0);
    await guest.getByRole("checkbox").first().check();
    if (place === "Devices") {
      await page.setViewportSize({ width: 320, height: 900 });
      const accounts = guest.getByRole("region", { name: "Accounts it may use" });
      expect(await accounts.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
      await page.setViewportSize({ width, height: 900 });
    }
    await choose("Studio");
    await expect(guest).toContainText("including new accounts and API keys");
    await expect(guest).toContainText("including new keys and guest keys");
    await expect(guest.getByRole("checkbox")).toHaveCount(0);
    await choose("No group");
    await expect(guest.getByRole("checkbox").first()).toBeChecked();
    await choose("Studio");
    await save(false);
    await expect(approve).toBeDisabled();
    await expect(guest).toContainText("Choose again before approving");
    await page.route(
      "**/devices/requests/*/decline",
      (route) =>
        route.fulfill({
          status: 503,
          json: { error: { code: "unavailable", message: "this pluxy's devices file cannot be read" } },
        }),
      { times: 1 },
    );
    await guest.getByRole("button", { name: "Decline" }).click();
    await expect(guest).toContainText("this pluxy's devices file cannot be read");
    await expect(approve).toBeDisabled();
    await choose("Studio");
    await expect(guest).toContainText("Gets no accounts");
    await expect(guest).toContainText("No tool keys from home");
    await expect(guest).toContainText("New tool keys stay off");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    if (place === "Devices") await page.getByRole("button", { name: "Studio · 1" }).click();
    await approve.click();
    await expect(page.getByText("Joined Studio.")).toBeVisible();
    if (place === "Devices") {
      const editor = page.locator(".device-group-edit");
      const saveGroup = editor.getByRole("button", { name: "Save group" });
      await expect(saveGroup).toBeDisabled();
      await editor.getByRole("button", { name: "Reload group" }).click();
      await expect(
        editor.getByRole("checkbox", { name: "guest · Not connected yet", exact: true }),
      ).toBeChecked();
      await saveGroup.click();
      await expect(page.getByRole("button", { name: "Studio · 2" })).toBeVisible();
    }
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

test("group choices match the editor even when group names look alike", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 900 });
  await core.mgmt("POST", "/devices/linking", {});
  for (const [name, id] of [
    ["No group", "a5"],
    ["Home", "b5"],
    ["Work", "c5"],
  ] as const) {
    const member = await ask(`computer-${id}`, id);
    expect((await core.mgmt("POST", `/devices/requests/${member.id}/approve`, {})).status).toBe(200);
    const result = await core.mgmt("PUT", "/devices/group", {
      name,
      devices: [id.repeat(16)],
      limited_to: [],
    });
    expect(result.status).toBe(200);
  }
  await ask("newcomer", "d5");
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const group = page.getByRole("combobox", { name: "Computer group" });
  const option = (name: string) => page.getByRole("option", { name, exact: true });
  await group.click();
  await expect(option("No group")).toHaveCount(1);
  await option("Group “No group”").click();
  await expect(group).toHaveText("Group “No group”");
  await page.evaluate(() => localStorage.setItem("pluxy.privacy", "on"));
  await page.reload();
  await group.click();
  for (const name of ["*** (1)", "*** (2)"]) {
    await expect(option(name)).toBeVisible();
    await expect(page.getByRole("button", { name: `${name} · 1`, exact: true })).toBeVisible();
  }
  await option("*** (2)").click();
  await expect(group).toHaveText("*** (2)");
  await page.getByRole("button", { name: "Approve", exact: true }).click();
  await expect(page.getByText("Joined *** (2).")).toBeVisible();
  const { body } = await core.mgmt<{ devices: { id: string; name: string; group: string }[] }>(
    "GET",
    "/devices",
  );
  expect(body.devices.find((d) => d.name === "newcomer")?.group).toBe("Work");
  for (const d of body.devices) await core.mgmt("DELETE", `/devices/${d.id}`);
  await core.mgmt("DELETE", "/devices/linking");
});

test("an expired guest key stays selected but no longer counts as a working key", async ({ page }) => {
  await core.mgmt("POST", "/devices/linking", {});
  const member = await ask("office", "a6");
  await core.mgmt("POST", `/devices/requests/${member.id}/approve`, {});
  const {
    body: { key },
  } = await core.mgmt<{ key: { id: string } }>("POST", "/client-keys", {
    label: "Visitor",
    accounts: ["side-pro"],
  });
  const result = await core.mgmt("PUT", "/devices/group", {
    name: "Studio",
    devices: ["a6".repeat(16)],
    limited_to: null,
    client_key_ids: [key.id],
  });
  expect(result.status).toBe(200);
  expect(
    (await core.mgmt("PATCH", `/client-keys/${key.id}`, { ends_at: new Date(0).toISOString() })).status,
  ).toBe(200);
  await ask("newcomer", "b6");
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  await page.getByRole("button", { name: "Studio · 1" }).click();
  await page.getByRole("combobox", { name: "Computer group" }).click();
  await page.getByRole("option", { name: "Studio", exact: true }).click();
  const request = page.getByRole("article", { name: "Link request from newcomer" });
  await expect(request).toContainText("Expired · Visitor");
  await expect(request).toContainText("No active tool keys from home");
  await expect(page.getByRole("checkbox", { name: /Expired · Visitor/ })).toBeChecked();
  await core.mgmt("DELETE", `/devices/${"a6".repeat(16)}`);
  await core.mgmt("DELETE", "/devices/linking");
  await core.mgmt("DELETE", `/client-keys/${key.id}`);
});
