import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { finishSetupLater, type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  const store = JSON.parse(readFileSync(`${process.env.PV_RUN}/core.json`, "utf8")).store;
  await setHeight(page, 900);
  const pkg = async (id: string) =>
    (await core.mgmt("GET", "/packages")).body.packages.find((p: { id: string }) => p.id === id);
  const text = async () => (await page.locator("main").innerText()).replace(/\s+/g, " ").slice(0, 900);
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);

  await step("find-quota-pacing", async () => {
    await page.goto(`${core.base}/panel/#/extensions`);
    await page.getByPlaceholder("Find an extension").fill("pacing");
    await expect(page.locator('[data-part="ext-row"][data-package="acme/quota-pacing"]')).toBeVisible();
  });
  await step("open-quota-pacing", async () => {
    await page.locator('[data-part="ext-row"][data-package="acme/quota-pacing"] .ext-row-main').click();
    await expect(page.locator('[data-part="ext-detail"]')).toBeVisible();
  });
  await step("try-quota-pacing", async () => {
    await page.getByRole("button", { name: "Try it" }).click();
    await expect(page.locator('[data-part="ext-callout"]')).toContainText("On trial", { timeout: 20000 });
  });
  note(`after try: ${JSON.stringify(await pkg("acme/quota-pacing"))}`);
  note(`detail: ${await text()}`);
  await step("keep-quota-pacing", async () => {
    await page.getByRole("button", { name: "Keep it" }).click();
    await expect(page.locator('[data-part="ext-callout"]')).toHaveCount(0, { timeout: 20000 });
  });
  note(`after keep: trial=${(await pkg("acme/quota-pacing"))?.trial}`);

  await step("consent-low-quota-ping", async () => {
    await page.goto(`${core.base}/panel/#/extensions/jo/low-quota-ping`);
    await page.getByRole("button", { name: "Install", exact: true }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
  });
  note(`consent: ${(await page.getByRole("dialog").innerText()).replace(/\s+/g, " ")}`);
  note(`installed before consent? ${!!(await pkg("jo/low-quota-ping"))}`);
  await step("install-anyway", async () => {
    await page.getByRole("dialog").getByRole("button", { name: "Install anyway" }).click();
    await expect(page.locator('[data-part="ext-detail"][data-state]')).not.toHaveAttribute(
      "data-state",
      "available",
      { timeout: 20000 },
    );
  });
  note(`after install: ${JSON.stringify(await pkg("jo/low-quota-ping"))}`);

  await step("setting-auto-model", async () => {
    await page.goto(`${core.base}/panel/#/extensions/acme/auto-model`);
    await page.getByRole("button", { name: "Install", exact: true }).click();
    await expect(page.getByRole("form").or(page.locator("form[aria-label]"))).toBeVisible({ timeout: 20000 });
  });
  note(`auto-model: ${await text()}`);
  await step("change-setting", async () => {
    const field = page.getByRole("textbox", { name: "The model for everything else" });
    await field.fill("claude-haiku-5-5");
    await page.getByRole("button", { name: "Save" }).click();
    await expect(page.getByText("Saved.")).toBeVisible();
  });
  note(
    `settings read back: ${JSON.stringify((await core.mgmt("GET", "/extensions/acme/auto-model/config")).body?.values)}`,
  );

  await step("update-sunset", async () => {
    await page.goto(`${core.base}/panel/#/extensions/acme/sunset-themes`);
    await page.getByRole("button", { name: "Update to 1.1.0" }).click();
    await expect(page.locator('[data-part="ext-detail"]')).toContainText("1.1.0", { timeout: 20000 });
  });
  note(`after update: ${JSON.stringify(await pkg("acme/sunset-themes"))}`);
  await step("details-open", async () => {
    await page.locator('[data-part="ext-more"] summary').click();
  });
  await step("rollback", async () => {
    await page.getByRole("button", { name: "Go back to 1.0.0" }).click();
    await expect(page.locator('[data-part="ext-detail"]')).toContainText("1.0.0", { timeout: 20000 });
  });
  await step("remove-count", async () => {
    await page.goto(`${core.base}/panel/#/extensions/jo/count`);
    await page.getByRole("button", { name: "Remove", exact: true }).click();
    await page.getByRole("button", { name: /Yes, remove/ }).click();
    await expect(page).toHaveURL(/#\/extensions$/, { timeout: 20000 });
  });
  note(`count after remove: ${!!(await pkg("jo/count"))}`);

  for (const [kind, label] of [
    ["folder", "Folder"],
    ["git", "Link"],
    ["file", "File"],
  ] as const) {
    await step(`add-${kind}`, async () => {
      await page.goto(`${core.base}/panel/#/extensions`);
      await page.getByRole("button", { name: "Add from a link, folder or file" }).click();
      const d = page.getByRole("dialog");
      await d
        .getByRole("radio", { name: label })
        .or(d.getByRole("tab", { name: label }))
        .or(d.getByRole("button", { name: label, exact: true }))
        .first()
        .click();
      if (kind === "folder") await d.getByRole("textbox", { name: "Folder path" }).fill(store.folder);
      if (kind === "git") await d.getByRole("textbox", { name: "Link to the extension" }).fill(store.git);
      if (kind === "file") await d.locator('input[type="file"]').setInputFiles(store.file);
      await d.getByRole("button", { name: "Install", exact: true }).click();
      await expect(page.getByRole("dialog").getByRole("button", { name: "Install anyway" })).toBeVisible({ timeout: 20000 });
      if (kind === "file") {
        await d.getByText("Check the SHA-256 checksum").click();
        await expect(d.locator("code")).toHaveText(createHash("sha256").update(readFileSync(store.file)).digest("hex"));
      }
    });
    note(`${kind} consent: ${(await page.getByRole("dialog").innerText()).replace(/\s+/g, " ")}`);
    await step(`add-${kind}-confirm`, async () => {
      await page.getByRole("dialog").getByRole("button", { name: "Install anyway" }).click();
      await expect(page.locator('[data-part="ext-detail"]')).toBeVisible({ timeout: 30000 });
    });
    note(`${kind} detail: ${await text()}`);
  }
  await themes(j);
}

export async function themes(j: Journey) {
  const { page, core, expect, step, note } = j;
  await step("try-midnight", async () => {
    await page.goto(`${core.base}/panel/#/extensions/jo/midnight`);
    await page.getByRole("button", { name: "Try it" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Try anyway" }).click();
    await expect(page.getByText("On trial").first()).toBeVisible({ timeout: 20000 });
  });
  await step("pick-midnight", async () => {
    await page.getByRole("link", { name: "Pick it in Appearance" }).click();
    await page.waitForTimeout(1500);
  });
  await step("select-midnight", async () => {
    await page.getByRole("radio", { name: /^Midnight .*From/ }).check();
    await expect
      .poll(async () => (await core.mgmt("GET", "/themes")).body.current, { timeout: 15000 })
      .toBe("jo/midnight/midnight");
  });
  note(`GET /themes: ${JSON.stringify((await core.mgmt("GET", "/themes")).body).slice(0, 800)}`);
}
