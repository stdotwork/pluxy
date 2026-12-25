import { join } from "node:path";
import { type Journey, finishSetupLater, signIn } from "./lib.ts";

const MODEL = process.env.PV_MODEL ?? "fake-model";
const PIN = process.env.PV_ACCOUNT ?? "";

export default async function (j: Journey) {
  const { page, step, expect, core, note, out } = j;
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  const before = await core.mgmt("GET", "/usage/events");
  const eventCount = () => (Array.isArray(before.body?.events) ? before.body.events.length : -1);
  note(`usage events before: ${eventCount()} (status ${before.status})`);

  await page.goto(`${core.base}/panel/#/settings/routing`);
  const preview = page.locator('[data-part="route-preview"]');
  await expect(page.getByRole("heading", { name: "Where would a request go?" })).toBeVisible();
  await preview.getByRole("combobox", { name: "Model" }).fill(MODEL);
  await preview.getByRole("combobox", { name: "Model" }).press("Enter");
  await expect(preview.locator('[data-part="route-result"]')).toBeVisible();

  const shoot = async (label: string, width: number, scheme: "light" | "dark") => {
    await page.setViewportSize({ width, height: 2600 });
    await page.emulateMedia({ colorScheme: scheme });
    await page.waitForTimeout(400);
    await page.locator(".routing-preview").screenshot({ path: join(out, `${label}-${width}-${scheme}.png`) });
    note(`shot ${label}-${width}-${scheme}`);
  };

  await step("preview-any-account", async () => {
    for (const width of [1280, 420]) for (const scheme of ["light", "dark"] as const) await shoot("any", width, scheme);
  });

  if (PIN) {
    await step("preview-pinned", async () => {
      const listed = await core.mgmt("GET", "/accounts");
      const accounts: { id: string; name?: string; label?: string }[] = listed.body?.accounts ?? [];
      const pinned = accounts.find((a) => a.id === PIN);
      await preview.getByRole("combobox", { name: "Account" }).click();
      await page.getByRole("option", { name: pinned?.label || pinned?.name || PIN, exact: true }).click();
      await expect(preview.locator('[data-part="route-result"]')).toBeVisible();
      for (const width of [1280, 420]) for (const scheme of ["light", "dark"] as const) await shoot("pinned", width, scheme);
    });
  }
  const text = await preview.innerText();
  note(`preview text: ${text.replace(/\s+/g, " ").slice(0, 1500)}`);
  const after = await core.mgmt("GET", "/usage/events");
  note(`usage events after: ${Array.isArray(after.body?.events) ? after.body.events.length : -1} (status ${after.status})`);
}
