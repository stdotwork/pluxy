import { expect, type Page, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

interface PoolAccount {
  id: string;
  settings?: Record<string, unknown>;
}

async function setting(changes: Record<string, Record<string, unknown>>) {
  const { accounts } = (await core.mgmt<{ accounts: PoolAccount[] }>("GET", "/accounts")).body;
  for (const [id, change] of Object.entries(changes)) {
    const settings = { ...accounts.find((a) => a.id === id)?.settings, ...change };
    expect((await core.mgmt("PATCH", `/accounts/${id}`, { settings })).status).toBe(200);
  }
}

async function askUntilNoneIsTried(model: string) {
  await expect
    .poll(async () => {
      const r = await fetch(`${core.base}/v1/chat/completions`, {
        method: "POST",
        headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
        body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
      });
      expect(r.ok).toBe(false);
      const events = (
        await core.mgmt<{ events: { tried?: unknown[] }[] }>(
          "GET",
          "/usage/events?before=9007199254740991&limit=1",
        )
      ).body.events;
      return events[0]?.tried?.length ?? 0;
    })
    .toBe(0);
}

async function openNewest(page: Page, model: string) {
  await page.goto(`${core.base}/panel/#/requests?failed=1&model=${model}`);
  await page.locator('[data-part="request-row"] .req-open').first().click();
  const detail = page.locator('[data-part="detail"]');
  await expect(detail).toBeVisible();
  return detail;
}

test("a request whose accounts all need sign-in says so and leads to signing in", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const refused = { auth_refused_model: "gpt-demo-large" };
  await setting({ "codex-plus": refused, "codex-pro": refused });
  await askUntilNoneIsTried("gpt-demo-large");
  await openPanel(page, core, "/panel/#/requests");
  await signIn(page, core);
  const detail = await openNewest(page, "gpt-demo-large");
  await expect(detail.locator(".req-pane-status strong")).toHaveText("Needs sign-in");
  await expect(detail).toContainText("pluxy skips the log when it tries no accounts");
  const again = detail.getByRole("link", { name: /^Sign in again: / });
  await expect(again).toBeInViewport();
  await again.focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/accounts\/codex-[a-z]+\/sign-in$/);
});

test("a request with every limit used up says which account is back first", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const now = Math.floor(Date.now() / 1000);
  await setting({ "home-max": { exhausted_until: now + 5400 }, "work-max": { exhausted_until: now + 3600 } });
  await askUntilNoneIsTried("claude-demo-sonnet");
  await openPanel(page, core, "/panel/#/requests");
  await signIn(page, core);
  const detail = await openNewest(page, "claude-demo-sonnet");
  await expect(detail.locator(".req-pane-status strong")).toHaveText("Limit used up");
  await expect(detail).toContainText(/No account could take it\. Work is back first, (at|tomorrow) /);
  await expect(detail.locator(".request-left-out li").first()).toContainText(
    /Work: limit used up, back (at|tomorrow)/,
  );
  await expect(detail).toContainText("pluxy skips the log when it tries no accounts");
  await expect(detail.getByRole("link", { name: "Check for a log" })).toBeVisible();
});
