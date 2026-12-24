import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

const NOW = "2026-11-24T15:30:00Z";
const event = {
  seq: 1,
  id: "trace-clock",
  timestamp: "2026-11-24T14:05:09Z",
  endpoint: "/v1/chat/completions",
  stream: false,
  model: "fake-model",
  provider: "test/alpha",
  account: "clock-account",
  failed: false,
  status: 200,
  latency_ms: 12,
  tokens: { total_tokens: 31 },
};

test.beforeAll(async () => {
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id: "clock-account",
    models: ["fake-model"],
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "test-clock-account", label: "clock-account" },
  });
  expect(started.status).toBe(202);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`)).body.login
          .state,
    )
    .toBe("done");
  const reply = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "fake-model", messages: [{ role: "user", content: "hi" }] }),
  });
  expect(reply.status).toBe(200);
  await reply.text();
});

async function refuseLastChange(page: Page) {
  await page.route("**/v0/management/status", async (route) => {
    const reply = await route.fetch();
    const body = await reply.json();
    if (!body.active) return route.fulfill({ response: reply });
    body.active.at = "2026-11-24T14:05:00Z";
    body.desired = { revision: body.active.revision + 1, at: NOW, error: "unknown key log-level" };
    await route.fulfill({ response: reply, json: body });
  });
}

const locales = [
  {
    locale: "en-US",
    request: "2:05:09 PM",
    line: "2:05 PM",
    end: "back to 2:05 PM today.",
    settings: "The settings from 2:05 PM still serve.",
    hourBar: /^\w{3}, \w{3} \d{1,2}, \d{1,2}:00 [AP]M: /,
  },
  {
    locale: "en-GB",
    request: "14:05:09",
    line: "14:05",
    end: "back to 14:05 today.",
    settings: "The settings from 14:05 still serve.",
    hourBar: /^\w{3} \d{1,2} \w{3}, \d\d:00: /,
  },
];

for (const l of locales) {
  test.describe(l.locale, () => {
    test.use({ locale: l.locale, timezoneId: "UTC" });

    test(`Requests and Home show the ${l.locale} clock`, async ({ page }) => {
      await page.clock.install({ time: new Date(NOW) });
      await page.route("**/v0/management/usage/events?*", (route) =>
        route.fulfill({ json: { events: [event], next: 1, more: false, lost: false } }),
      );
      await refuseLastChange(page);
      await openPanel(page, core);
      await signIn(page, core);
      await expect(page.getByText(l.settings, { exact: false })).toBeVisible();

      await goTo(page, "Requests");
      const row = page.locator(`[data-trace="${event.id}"] [data-part="request-row"]`);
      await expect(row.locator("time")).toHaveText(l.request);
      await expect(page.locator(".activity-end")).toContainText(l.end);
    });

    test(`an account's latest requests fit the ${l.locale} clock on one line`, async ({ page }) => {
      await page.clock.install({ time: new Date(NOW) });
      await page.route("**/v0/management/usage/events?*", (route) =>
        route.fulfill({ json: { events: [event], next: 1, more: false, lost: false } }),
      );
      await openPanel(page, core);
      await signIn(page, core);
      await page.goto(`${core.base}/panel/#/accounts/clock-account`);
      const time = page.locator('.account-page [data-part="request-row"] .hr-time');
      await expect(time).toHaveText(l.line);
      const lines = await time.evaluate((el) => {
        const range = document.createRange();
        range.selectNodeContents(el);
        return new Set([...range.getClientRects()].map((r) => Math.round(r.top))).size;
      });
      expect(lines).toBe(1);
    });

    test(`the Usage chart names its hours in the ${l.locale} clock`, async ({ page }) => {
      await openPanel(page, core);
      await signIn(page, core);
      await goTo(page, "Usage");
      await page.getByRole("radio", { name: "24 hours", exact: true }).check();
      const bars = page.locator('[data-part="usage-chart"] svg g[role="img"]');
      await expect.poll(async () => bars.count()).toBeGreaterThanOrEqual(24);
      await expect(bars.last()).toHaveAttribute("aria-label", l.hourBar);
    });
  });
}
