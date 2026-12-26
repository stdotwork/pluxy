import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { finishSetupLater, type Journey, openDestination, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  const t3code = join(dirname(process.env.PV_CONFIG ?? ""), "home", ".t3", "userdata");
  mkdirSync(t3code, { recursive: true });
  writeFileSync(join(t3code, "settings.json"), "{}");
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await page.setViewportSize({ width: page.viewportSize()?.width ?? 1440, height: 900 });
  await step("tools", () => openDestination(j, "Tools"));
  const outside = page.locator('[data-part="outside-tools"]');
  await step("outside-tools", async () => {
    await page.locator('[data-part="tools-more"] > details > summary').click();
    await outside.scrollIntoViewIfNeeded();
    await expect(outside.getByRole("heading", { name: "Show quota in another app" })).toBeVisible();
    if (!(await outside.locator("details").evaluate((el: HTMLDetailsElement) => el.open)))
      await outside.locator("summary").click();
    await expect(outside.locator('[data-part="quota-url"]')).toContainText("/v0/quota");
  });
  const row = outside.locator('[data-tool="t3code"]');
  j.note(`T3 Code row before: ${(await row.innerText()).replace(/\s+/g, " ")}`);
  await step("connect-t3code", async () => {
    await row.getByRole("button", { name: "Connect", exact: true }).click();
    await expect(row.getByText("Shows pluxy's quota", { exact: true })).toBeVisible();
    await expect(row.getByText(/picks up the change by itself/)).toBeVisible();
  });
  j.note(`T3 Code row after: ${(await row.innerText()).replace(/\s+/g, " ")}`);
  await step("new-quota-key", async () => {
    await outside.getByRole("button", { name: "New quota key" }).click();
    await outside.getByLabel("Name").fill(`T3 Code on my laptop ${Date.now()}`);
    await outside.getByRole("button", { name: "Make key" }).click();
    await expect(outside.locator('[data-part="key-value"]')).toContainText("pq-");
  });
  const value = (await outside.locator('[data-part="key-value"]').first().innerText()).trim();
  const url = (await outside.locator('[data-part="quota-url"]').innerText()).trim();
  const r = await fetch(url, { headers: { Authorization: `Bearer ${value}` } });
  j.note(`GET ${url} with the new quota key: ${r.status} ${(await r.text()).slice(0, 300)}`);
  expect(r.status).toBe(200);
  const usage = await fetch(`${url}?usage=today`, { headers: { Authorization: `Bearer ${value}` } });
  expect((await usage.json()).today.requests).toBeGreaterThanOrEqual(0);
  const keys = await core.mgmt("GET", "/quota-keys");
  j.note(`quota keys: ${JSON.stringify(keys.body)}`);
  await step("outside-tools-done", async () => {
    await outside.scrollIntoViewIfNeeded();
  });
}
