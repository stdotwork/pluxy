import { type Journey, finishSetupLater, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, step, note, expect } = j;
  await signIn(j);
  await finishSetupLater(page);
  await page.goto(core.base + "/panel/#/devices");
  const guest = page.getByRole("button", { name: "Guest access", exact: true });
  const dialog = page.getByRole("dialog", { name: "Guest access" });
  const create = dialog.getByRole("button", { name: "Create guest key" });
  await step("choose", async () => {
    await expect(page.getByRole("heading", { name: "Devices", exact: true })).toBeVisible();
    await page.getByText("Guest access", { exact: true }).first().waitFor({ state: "attached" });
    await guest.click({ timeout: 5000 });
    await dialog.getByLabel("Guest name").fill("Sam");
    await expect(create).toBeDisabled();
    await dialog.getByRole("checkbox", { name: /local-1/ }).check({ timeout: 5000 });
    await expect(create).toBeEnabled();
  });
  let key = "";
  const request = async (model: string) => {
    const reply = await fetch(core.base + "/v1/chat/completions", {
      method: "POST",
      headers: { Authorization: "Bearer " + key, "Content-Type": "application/json" },
      body: JSON.stringify({ model, messages: [{ role: "user", content: "hello" }] }),
    });
    note(model + " " + reply.status);
    return reply.status;
  };
  await step("only-chosen", async () => {
    await create.click();
    const value = dialog.locator('[data-part="key-value"]');
    await expect(value).toBeVisible();
    key = await value.innerText();
    expect(await request("fake-model")).toBe(200);
    expect(await request("alpha-model")).toBe(404);
  });
  await step("ended", async () => {
    await dialog.getByRole("button", { name: "End access" }).click();
    await expect(dialog).toContainText("Running requests can finish");
    await expect(dialog).toContainText("Offline linked computers");
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
    expect(await request("fake-model")).toBe(200);
    await dialog.getByRole("button", { name: "End access" }).click();
    await dialog.getByRole("button", { name: "Yes, end access" }).click();
    await expect(dialog).toContainText("Access ended");
    expect(await request("fake-model")).toBe(401);
  });
}
