import { type Journey, finishSetupLater, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, step, note, expect } = j;
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const form = page.locator(".device-group-edit");
  const check = (name: string) => form.getByRole("checkbox", { name, exact: true });
  const label = "Build helper";
  const existing = (await core.mgmt("GET", "/client-keys")).body.keys.find(
    (k: { label?: string }) => k.label === label,
  );
  const key = existing ?? (await core.mgmt("POST", "/client-keys", { label })).body.key;
  expect(key.id).toBeTruthy();
  await signIn(j);
  await finishSetupLater(page);
  await page.goto(`${core.base}/panel/#/devices`);
  await step("new-group", async () => {
    await button("New group").click();
    await page.getByLabel("Group name").fill("Build servers");
    await check("device-1").check();
    await check("device-2").check();
    await expect(form.getByRole("checkbox").last()).not.toBeChecked();
  });
  await step("no-accounts", async () => {
    await button("Save group").click();
    await expect(button("Build servers · 2")).toBeVisible();
    for (const id of ["device-1", "device-2"]) {
      const r = core.cli("device", "show", id, "--json");
      expect(JSON.parse(r.out).limited_to).toEqual([]);
    }
    note(core.cli("device", "show", "device-1").out);
  });
  await step("lend", async () => {
    await button("Build servers · 2").click();
    await form.getByRole("checkbox").last().check();
    await button("Save group").click();
    await expect(button("Build servers · 2")).toBeVisible();
    for (const id of ["device-1", "device-2"]) {
      expect(JSON.parse(core.cli("device", "show", id, "--json").out).limited_to).toEqual(["chatgpt"]);
    }
  });
  await step("tool-key", async () => {
    await button("Build servers · 2").click();
    await form.getByText("Choose keys", { exact: true }).click({ timeout: 5000 });
    await expect(form).toContainText("No keys from this home");
    await form.getByRole("checkbox", { name: /Build helper/ }).check({ timeout: 5000 });
  });
  await step("key-saved", async () => {
    await button("Save group").click();
    await expect(button("Build servers · 2")).toBeVisible();
    for (const id of ["device-1", "device-2"]) {
      const d = JSON.parse(core.cli("device", "show", id, "--json").out);
      expect(d.client_key_ids).toEqual([key.id]);
    }
  });
  await step("dissolve", async () => {
    await button("Build servers · 2").click();
    await check("device-1").uncheck();
    await check("device-2").uncheck();
    await button("Dissolve group").click();
    await expect(button("New group")).toBeVisible();
    const d = JSON.parse(core.cli("device", "show", "device-1", "--json").out);
    expect(d.group).toBeUndefined();
    expect(d.client_key_ids).toEqual([key.id]);
    expect(d.limited_to).toEqual(["chatgpt"]);
  });
}
