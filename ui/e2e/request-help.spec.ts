import { expect, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

test("an unserved model names the provider when two accounts share a label", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await openPanel(page, core, "/panel/#/requests?failed=1");
  await signIn(page, core);
  const request = page.locator(".activity-request").filter({ hasText: "Model not served" }).first();
  await request.getByRole("button", { expanded: false }).click();
  const detail = page.locator('[data-part="detail"]');
  await expect(detail).toContainText("These accounts serve:");
  for (const [provider, id] of [
    ["Antigravity", "ag-pro"],
    ["ChatGPT (Codex)", "codex-plus"],
  ]) {
    const link = detail.getByRole("link", { name: `Add an alias on Spare · ${provider}`, exact: true });
    await expect.soft(link).toHaveAttribute("href", `#/accounts/${id}?alias=gpt-demo-ultra`);
  }
  await expect(detail.getByRole("link", { name: "Add an alias on Studio", exact: true })).toBeVisible();
  const table = page.locator('[data-part="requests-table"]');
  await expect
    .poll(async () => {
      const end = await table.evaluate((el) => el.getBoundingClientRect().right);
      const start = await detail.evaluate((el) => el.getBoundingClientRect().left);
      return start - end;
    })
    .toBeGreaterThanOrEqual(0);
});

test("a successful request states the provider once and keeps the model readable beside details", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await openPanel(page, core, "/panel/#/requests");
  await signIn(page, core);
  const requests = page.locator('[data-part="request-row"]');
  const spare = requests.filter({ hasText: "gpt-demo-large" }).filter({ hasText: "Spare" }).first();
  await spare.getByRole("button", { expanded: false }).click();
  const detail = page.locator('[data-part="detail"]');
  await expect(detail).toBeVisible();
  await expect.soft(detail.locator(".request-chips .request-account-name")).toHaveText("Spare");
  await expect.soft(detail.locator(".request-story")).not.toContainText("Spare · ChatGPT (Codex)");
  const claude = requests.filter({ hasText: "claude-demo-sonnet" }).first();
  await expect(claude).toBeVisible();
  await expect(claude.locator(".req-tool")).toHaveAttribute("title", "Claude Code");
  await expect
    .poll(() => claude.locator(".req-model-name").evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
    .toBe(true);
});

test("a repeated request opened from its address on a phone takes focus in the pane and hands it back to its row", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core, "/panel/#/requests");
  await signIn(page, core);
  await page.locator('[data-part="request-run"] .req-open').first().click();
  const trace = await page.locator("[data-in-run]").nth(1).getAttribute("data-trace");
  if (!trace) throw new Error("the pool has no traced request");
  await page.goto(`${core.base}/panel/#/requests?trace=${trace}`);
  await page.reload();
  const detail = page.locator('[data-part="detail"]');
  await expect(detail).toBeVisible();
  await expect(detail).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(detail).toHaveCount(0);
  await expect(page.locator(`[data-trace="${trace}"] .req-open`)).toBeFocused();
});

test("the details step through the requests in the order they are listed, opening the rows they reach", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await openPanel(page, core, "/panel/#/requests");
  await signIn(page, core);
  const runs = page.locator('[data-part="request-run"]');
  const inRun = page.locator("[data-in-run]");
  const detail = page.locator('[data-part="detail"]');
  const run = runs.first().getByRole("button");
  await run.click();
  await expect(run).toHaveAttribute("aria-expanded", "true");
  await expect(detail).toHaveCount(0);
  const count = await inRun.count();
  expect(count).toBeGreaterThan(1);
  const last = inRun.nth(count - 1).getByRole("button");
  await last.click();
  await expect(detail).toBeVisible();
  await expect(last).toHaveAttribute("aria-expanded", "true");
  await run.click();
  await expect(run).toHaveAttribute("aria-expanded", "false");
  await expect(inRun).toHaveCount(0);
  await expect(detail).toHaveCount(0);

  await run.click();
  await inRun.first().getByRole("button").click();
  await detail.focus();
  await page.keyboard.press("j");
  await expect(inRun.nth(1).getByRole("button")).toHaveAttribute("aria-expanded", "true");
});

const failedRequest = {
  timestamp: new Date().toISOString(),
  endpoint: "/v1/chat/completions",
  stream: false,
  failed: true,
  status: 503,
  latency_ms: 85,
};

const failedRequests = [
  {
    ...failedRequest,
    seq: 3,
    id: "trace-long",
    model: "claude-demo-sonnet-with-a-deliberately-long-model-name-2026-12-25",
    provider: "demo/claude",
    account: "gone",
    account_name: "Engineering shared subscription for the Melbourne office",
    label: "Continuous integration runner in the Melbourne office",
    error_code: "unavailable",
  },
  {
    ...failedRequest,
    seq: 2,
    id: "trace-unserved",
    model: "nope-model",
    label: "Claude Code",
    error_code: "not_found",
  },
  {
    ...failedRequest,
    seq: 1,
    id: "trace-unlabelled",
    model: "claude-demo-haiku",
    provider: "demo/claude",
    account: "home-max",
    error_code: "quota",
  },
];

for (const width of [320, 390, 560]) {
  test(`failed requests keep their account, reason and time readable at ${width}px wide`, async ({
    page,
  }) => {
    await page.route("**/v0/management/usage/events?*", (route) =>
      route.fulfill({ json: { events: failedRequests, next: 3, more: false, lost: false } }),
    );
    await page.setViewportSize({ width, height: 844 });
    await openPanel(page, core, "/panel/#/requests?failed=1");
    await signIn(page, core);
    const rows = page.locator(".activity-request");
    await expect(rows).toHaveCount(failedRequests.length);
    await expect(rows.locator(".req-reason")).toHaveText([
      "Provider unavailable",
      "Model not served",
      "Limit used up",
    ]);
    const layout = await rows.evaluateAll((items) =>
      items.map((item) => {
        const part = (selector: string) => {
          const el = item.querySelector<HTMLElement>(selector);
          if (!el) throw new Error(`no ${selector}`);
          const { left, right, top, bottom } = el.getBoundingClientRect();
          return { left, right, top, bottom, width: right - left, whole: el.scrollWidth <= el.clientWidth };
        };
        const row = part(".req-row");
        const account = part(".req-account-name, .req-account .req-none");
        const reason = part(".req-reason");
        const time = part(".req-time");
        const model = part(".req-model");
        return {
          accountReadable: account.width > 0 && (account.whole || account.width >= 100),
          reasonWhole: reason.whole,
          reasonOnItsOwnLine: reason.top >= account.bottom,
          timeInside: time.right <= row.right && time.left >= row.left,
          timeClear: time.left >= model.right || model.left >= time.right,
          rowInside: row.right <= innerWidth,
        };
      }),
    );
    expect(layout).toEqual(
      failedRequests.map(() => ({
        accountReadable: true,
        reasonWhole: true,
        reasonOnItsOwnLine: true,
        timeInside: true,
        timeClear: true,
        rowInside: true,
      })),
    );
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
  });
}

for (const width of [700, 860, 1280]) {
  test(`failed requests show their whole reason beside the account at ${width}px wide`, async ({ page }) => {
    await page.route("**/v0/management/usage/events?*", (route) =>
      route.fulfill({ json: { events: failedRequests, next: 3, more: false, lost: false } }),
    );
    await page.setViewportSize({ width, height: 844 });
    await openPanel(page, core, "/panel/#/requests?failed=1");
    await signIn(page, core);
    const reasons = page.locator(".activity-request .req-reason");
    await expect(reasons).toHaveText(["Provider unavailable", "Model not served", "Limit used up"]);
    expect(
      await reasons.evaluateAll((items) =>
        items.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent),
      ),
    ).toEqual([]);
  });
}

for (const width of [320, 390, 1280]) {
  test(`a request's figures show the first token's time in full at ${width}px wide`, async ({ page }) => {
    const event = {
      seq: 1,
      id: "trace-priced",
      timestamp: new Date().toISOString(),
      endpoint: "/v1/responses",
      model: "gpt-demo-large",
      provider: "demo/codex",
      account: "build-api",
      account_kind: "api_key",
      stream: true,
      failed: false,
      status: 200,
      latency_ms: 1717,
      ttft_ms: 1234,
      cost_usd: 0.02,
      tokens: { input_tokens: 12_345, output_tokens: 1234, total_tokens: 13_579 },
    };
    await page.route("**/v0/management/usage/events?*", (route) =>
      route.fulfill({ json: { events: [event], next: event.seq, more: false, lost: false } }),
    );
    await page.setViewportSize({ width, height: 844 });
    await openPanel(page, core, "/panel/#/requests");
    await signIn(page, core);
    await page
      .locator('[data-part="request-row"]')
      .filter({ hasText: "gpt-demo-large", has: page.locator(".req-cost", { hasText: "$" }) })
      .getByRole("button", { expanded: false })
      .click();
    const figures = page.locator(".request-tiles dd");
    await expect(figures.filter({ hasText: "first token 1.2 s" })).toBeVisible();
    await expect(figures.filter({ hasText: "$" })).toBeVisible();
    expect(
      await figures.evaluateAll((items) =>
        items.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent),
      ),
    ).toEqual([]);
    await page.unrouteAll({ behavior: "wait" });
  });
}
