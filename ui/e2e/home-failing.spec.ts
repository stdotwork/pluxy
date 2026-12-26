import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const MODEL = "gpt-demo-ultra";
const line = (page: Page) => page.locator('[data-part="home-failing"]');

async function ask(model: string) {
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
  });
  return r.status;
}

const serve = (models: string[]) => core.mgmt("PATCH", "/accounts/codex-pro", { models });

for (const [size, viewport] of [
  ["desktop", { width: 1440, height: 900 }],
  ["phone", { width: 390, height: 844 }],
] as const)
  test(`Home says which tool fails now and why, and stops once it is answered, on a ${size}`, async ({
    page,
  }) => {
    await serve(["gpt-demo-large", "gpt-demo-mini"]);
    await page.setViewportSize(viewport);
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Overview");
    await expect(page.locator('[data-part="home-quota"]')).toBeVisible();
    await expect(line(page)).toHaveCount(0);

    expect(await ask(MODEL)).toBe(404);
    expect(await ask(MODEL)).toBe(404);
    await expect(line(page)).toContainText("Claude Code");
    await expect(line(page)).toContainText(`requests for ${MODEL} failed: model not served`);
    await expect(line(page)).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);

    const why = page.getByRole("link", { name: "See why Claude Code fails" });
    await why.focus();
    await page.keyboard.press("Enter");
    await expect(page.locator('[data-part="detail"]')).toContainText(`No account serves ${MODEL}.`);
    await page.goBack();
    await expect(line(page)).toBeVisible();

    await serve(["gpt-demo-large", "gpt-demo-mini", MODEL]);
    expect(await ask(MODEL)).toBe(200);
    await expect(line(page)).toHaveCount(0);
  });
