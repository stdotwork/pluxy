import { type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await setHeight(page, 1000);
  const screen = (s: string) => page.locator(`[data-part="setup-step"][data-step="${s}"]`);
  const skip = () => page.locator('[data-part="setup-foot"]').getByRole("button", { name: "Skip for now" });

  const kinds = page.locator('[data-part="setup-provider"]');

  await step("accounts", async () => {
    await signIn(j);
    await expect(screen("accounts")).toBeVisible();
    await expect(kinds.first()).toBeVisible({ timeout: 20000 });
  });
  j.note(`accounts: ${(await screen("accounts").innerText()).replace(/\s+/g, " ")}`);
  await step("installed", async () => {
    await kinds.first().getByRole("button", { name: "Add", exact: true }).click();
    await expect(kinds.first().locator('[data-part="method"]').first()).toBeVisible({ timeout: 60000 });
  });
  const pkgs = await core.mgmt("GET", "/packages");
  j.note(
    `GET /packages: ${pkgs.body.packages.map((p: { id: string; state: string }) => `${p.id} ${p.state}`).join(", ")}`,
  );
  expect(pkgs.body.packages).toHaveLength(1);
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
