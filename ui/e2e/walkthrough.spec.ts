import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

test("on a phone the folder with the sign-ins fits under its explanation", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.route("**/v0/management/devices", async (route) => {
    const reply = await route.fetch();
    const accounts = [{ id: "local-1", extension: "test/local", lent: true }];
    await route.fulfill({ response: reply, json: { ...(await reply.json()), accounts } });
  });
  await page.route(/\/v0\/management\/accounts(\?.*)?$/, async (route) => {
    const reply = await route.fetch();
    const body = await reply.json();
    const accounts = body.accounts.map((a: object) => ({ ...a, source: "login" }));
    await route.fulfill({ response: reply, json: { ...body, accounts } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/devices`);
  await page.getByText("Move, back up or restore", { exact: true }).click();
  const words = page.getByText("Keep a copy of the sign-ins", { exact: true });
  await expect(words).toBeVisible();
  const box = await words.locator("..").boundingBox();
  expect(box?.width).toBeGreaterThan(200);
});

test("the search menu hides names and shows them again", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  const run = async (name: string) => {
    await page.keyboard.press("Control+k");
    await page.getByRole("combobox").fill(name);
    await page.getByRole("option", { name, exact: true }).first().click();
  };
  const hidden = page.locator('[data-part="privacy-toggle"]');
  await expect(hidden).toHaveCount(0);
  await run("Hide names");
  await expect(hidden).toBeVisible();
  await run("Show names");
  await expect(hidden).toHaveCount(0);
});

test("the Slow filter shows no chart, since the chart cannot count only slow requests", async ({ page }) => {
  const sent = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "fake-model", messages: [{ role: "user", content: "hi" }] }),
  });
  expect(sent.status).toBe(200);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  const chart = page.locator('[data-part="requests-chart"]');
  await expect(chart).toBeVisible();
  await page.getByText("Slow", { exact: true }).click();
  await expect(page.getByText(/^Waited 20 seconds or longer/)).toBeVisible();
  await expect(chart).toHaveCount(0);
});
