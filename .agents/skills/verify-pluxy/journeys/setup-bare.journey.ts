import { type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await setHeight(page, 1000);
  const screen = (s: string) => page.locator(`[data-part="setup-step"][data-step="${s}"]`);
  const primary = () => page.locator('[data-part="setup-foot"] [data-variant="primary"]');
  const skip = () => page.locator('[data-part="setup-foot"]').getByRole("button", { name: "Skip for now" });

  await step("found", async () => {
    await signIn(j);
    await expect(screen("found")).toBeVisible();
    await expect(page.locator(".setup-looking")).toHaveCount(0, { timeout: 20000 });
  });
  j.note(`found: ${(await screen("found").innerText()).replace(/\s+/g, " ")}`);
  await step("install", async () => {
    await primary().click();
    await expect(screen("install")).toBeVisible();
  });
  const ticked = await page.locator('[data-part="setup-pick"][data-state="ticked"]').evaluateAll((els) => els.map((e) => e.getAttribute("data-pick")));
  j.note(`pre-ticked: ${ticked.join(", ") || "none"}`);
  if (ticked.length === 0) await page.locator('[data-pick="pluxy/openai-compatible"] input').check();
  await step("installed", async () => {
    await primary().click();
    await expect(screen("accounts")).toBeVisible({ timeout: 60000 });
  });
  const pkgs = await core.mgmt("GET", "/packages");
  j.note(`GET /packages: ${pkgs.body.packages.map((p: { id: string; state: string }) => `${p.id} ${p.state}`).join(", ")}`);
  await step("accounts-skipped", async () => {
    await skip().click();
    await expect(screen("tools")).toBeVisible();
  });
  await step("tools-skipped", async () => {
    await skip().click();
    await expect(screen("done")).toBeVisible();
  });
  const setup = await core.mgmt("GET", "/setup");
  j.note(`GET /setup skipped: ${JSON.stringify(setup.body.skipped)}`);
}
