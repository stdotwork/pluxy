import { type Journey, finishSetupLater, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await core.mgmt("PATCH", "/settings", { payload: {}, token_count_estimate: true });
  await page.goto(`${core.base}/panel/#/settings/models`);
  await expect(page.getByRole("button", { name: "Add a rule" })).toBeVisible();

  let other: (() => Promise<unknown>) | undefined;
  await page.route("**/settings", async (route) => {
    if (route.request().method() === "PATCH" && other) {
      const run = other;
      other = undefined;
      await run();
    }
    await route.continue();
  });

  other = () => core.mgmt("PATCH", "/settings", { token_count_estimate: false });
  await step("add-with-unrelated-change-between", async () => {
    await page.getByRole("button", { name: "Add a rule" }).click();
    const dialog = page.getByRole("dialog", { name: "Change requests" });
    await dialog.getByLabel("Model pattern").fill("b-*");
    await dialog.getByLabel("Field path").fill("temperature");
    await dialog.getByLabel("Value").fill("0.3");
    await dialog.getByRole("button", { name: "Save" }).click();
    await expect(dialog).toHaveCount(0);
  });
  const afterAdd = await core.mgmt("GET", "/settings");
  j.note(`after add: payload ${JSON.stringify(afterAdd.body.payload)}, token_count_estimate ${afterAdd.body.token_count_estimate}`);
  expect(afterAdd.body.token_count_estimate).toBe(false);
  expect(JSON.stringify(afterAdd.body.payload)).toContain("b-*");

  other = () =>
    core.mgmt("PATCH", "/settings", {
      payload: { default: [{ models: [{ name: "b-*" }], params: { temperature: 0.9 } }] },
    });
  await step("edit-with-same-rule-changed-between", async () => {
    const row = page.locator('[data-part="setting-row"]').filter({ hasText: "b-*" });
    await row.getByRole("button", { name: "Edit" }).click();
    const dialog = page.getByRole("dialog", { name: "Edit rule" });
    await dialog.getByLabel("Value").fill("0.5");
    await dialog.getByRole("button", { name: "Save" }).click();
    await expect(dialog.getByText("This rule was changed elsewhere")).toBeVisible();
  });
  const afterEdit = await core.mgmt("GET", "/settings");
  j.note(`after refused edit: payload ${JSON.stringify(afterEdit.body.payload)}`);
  expect(JSON.stringify(afterEdit.body.payload)).toContain("0.9");
  expect(JSON.stringify(afterEdit.body.payload)).not.toContain("0.5");
  await step("page-shows-newer-value", async () => {
    await page.getByRole("dialog", { name: "Edit rule" }).getByRole("button", { name: "Cancel" }).click();
    await expect(page.locator('[data-part="setting-row"]').filter({ hasText: "b-*" })).toContainText("0.9");
  });
}
