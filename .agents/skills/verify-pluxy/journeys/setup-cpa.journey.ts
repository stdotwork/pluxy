import { type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await setHeight(page, 900);
  const screen = (s: string) => page.locator(`[data-part="setup-step"][data-step="${s}"]`);
  const primary = () => page.locator('[data-part="setup-foot"] [data-variant="primary"]');
  const sw = page.locator('[data-part="setup-switch"]');

  await step("found", async () => {
    await signIn(j);
    await expect(screen("found").getByText("CLIProxyAPI")).toBeVisible();
  });
  await step("offer", async () => {
    await primary().click();
    await expect(sw).toHaveAttribute("data-state", "offer");
  });
  const cards = await page.getByRole("radio").allInnerTexts();
  j.note(`cards: ${cards.join(" | ")}`);
  await step("preview", async () => {
    await page.getByRole("radio").last().check();
    await expect(sw).toHaveAttribute("data-state", "preview", { timeout: 20000 });
  });
  await step("copied", async () => {
    await primary().click();
    await expect(sw).toHaveAttribute("data-state", /done/, { timeout: 30000 });
  });
  const accounts = await core.mgmt("GET", "/accounts");
  j.note(`GET /accounts: ${accounts.body.accounts.map((a: { name?: string; id: string; extension?: string }) => `${a.name ?? a.id} (${a.extension})`).join(", ")}`);
  await step("install", async () => {
    await primary().click();
    await expect(screen("install")).toBeVisible();
    await expect(page.locator('[data-pick="pluxy/claude"] input')).toBeChecked();
  });
}
