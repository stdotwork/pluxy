import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const send = async (model: string) => {
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
  });
  expect(r.status).toBe(200);
};
const rows = (page: Page) =>
  page.locator('[data-page="requests"] :is([data-part="request-row"], [data-part="request-run"])');
const models = (page: Page) =>
  rows(page).evaluateAll((all) =>
    all.map((row) => row.querySelector(".req-model")?.textContent?.replace(/×.*/, "")),
  );
const newer = (page: Page) => page.locator('[data-part="requests-new"]').getByRole("button");

const open = async (page: Page) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await expect(rows(page).first()).toBeVisible();
};

test("a request shows at the top as it finishes, without Refresh", async ({ page }) => {
  await open(page);
  await send("gpt-demo-mini");
  await expect(rows(page).first()).toContainText("gpt-demo-mini");
  await send("claude-demo-haiku");
  await expect(rows(page).first()).toContainText("claude-demo-haiku");
  for (let n = 0; n < 4; n++) await send("gpt-demo-mini");
  await expect(rows(page).first()).toContainText(/gpt-demo-mini×\d+/);
});

test("a request that does not match the filter stays out of the list", async ({ page }) => {
  await open(page);
  await page.goto(`${core.base}/panel/#/requests?model=gpt-demo-mini`);
  await expect(rows(page).filter({ hasText: "claude-demo-sonnet" })).toHaveCount(0);
  const times = () => rows(page).first().locator("time").getAttribute("datetime");
  const top = await times();
  await send("claude-demo-sonnet");
  await send("gpt-demo-mini");
  await expect.poll(times).not.toBe(top);
  await expect(rows(page).filter({ hasText: "claude-demo-sonnet" })).toHaveCount(0);
});

for (const [name, width] of [
  ["a wide window", 1280],
  ["a phone", 390],
] as const)
  test(`on ${name}, new requests wait while the list is scrolled, and one press shows them`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 });
    await open(page);
    const listed = await models(page);
    const read = rows(page).nth(20);
    await read.evaluate((e) => e.scrollIntoView({ block: "center" }));
    const at = async () => Math.round((await read.boundingBox())?.y ?? -1);
    const before = await at();
    await send("gpt-demo-mini");
    await send("claude-demo-haiku");
    await expect(newer(page)).toHaveText("2 new");
    expect(await models(page)).toEqual(listed);
    expect(await at()).toBe(before);
    await newer(page).click();
    await expect(newer(page)).toHaveCount(0);
    await expect(rows(page).first()).toContainText("claude-demo-haiku");
    await expect(rows(page).nth(1)).toContainText("gpt-demo-mini");
    await expect(rows(page).first()).toBeInViewport();
  });

test("a request that finishes just as the list is scrolled waits too", async ({ page }) => {
  await page.addInitScript(() => {
    const Real = window.IntersectionObserver;
    window.IntersectionObserver = class extends Real {
      constructor(seen: IntersectionObserverCallback, options?: IntersectionObserverInit) {
        super((entries, self) => setTimeout(() => seen(entries, self), 2_000), options);
      }
    };
  });
  await open(page);
  const read = rows(page).nth(20);
  await read.evaluate((e) => e.scrollIntoView({ block: "center" }));
  const at = async () => Math.round((await read.boundingBox())?.y ?? -1);
  const before = await at();
  const listed = await models(page);
  await send("gpt-demo-mini");
  await expect(newer(page)).toHaveText("1 new");
  expect(await models(page)).toEqual(listed);
  expect(await at()).toBe(before);
});

test("a search that hides the list and brings it back leaves new requests showing at once", async ({
  page,
}) => {
  await open(page);
  const find = page.getByLabel("Search requests");
  await find.fill("nothing-like-this");
  await expect(rows(page)).toHaveCount(0);
  await find.fill("");
  await expect(rows(page).first()).toBeVisible();
  const first = rows(page).first();
  const listed = await first.textContent();
  const model = listed?.includes("gpt-demo-mini") ? "claude-demo-haiku" : "gpt-demo-mini";
  await send(model);
  await expect(first).toContainText(model);
  await expect(newer(page)).toHaveCount(0);
});

test("a running request says what it waits on whatever the filters, and Cancel ends it", async ({ page }) => {
  let running: unknown[] = [
    {
      id: "run-1",
      started_at: new Date(Date.now() - 45_000).toISOString(),
      progress_at: new Date(Date.now() - 40_000).toISOString(),
      provider: "pluxy/claude",
      model: "claude-demo-sonnet",
    },
  ];
  const cancelled: string[] = [];
  await page.route("**/v0/management/requests", (route) => route.fulfill({ json: { requests: running } }));
  await page.route("**/v0/management/requests/*/cancel", (route) => {
    cancelled.push(route.request().url());
    running = [];
    return route.fulfill({ json: { request: { id: "run-1" } } });
  });
  await open(page);
  const row = page.locator('[data-part="request-running"]');
  await expect(row).toContainText("claude-demo-sonnet");
  await expect(row).toContainText(/Nothing from Claude for \d+ s/);
  await expect(row).toHaveAttribute("data-slow", "");
  await page.getByRole("radio", { name: "Failed", exact: true }).check({ force: true });
  await expect(row).toHaveCount(1);
  await row.getByRole("button", { name: "Cancel the request for claude-demo-sonnet" }).click();
  await expect(row).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "Running now" })).toHaveCount(0);
  expect(cancelled).toHaveLength(1);
});

test("a day picked on the chart opens into its hours, and Any time leads back", async ({ page }) => {
  await open(page);
  const chart = page.locator('[data-part="requests-chart"]');
  await expect(chart.locator(".ch-column").first()).toBeVisible();
  const days = await chart.locator(".ch-column").count();
  expect(days).toBeLessThan(30);
  await chart.getByRole("link", { name: /^Today/ }).focus();
  await page.keyboard.press("Enter");
  await expect(chart.locator(".ch-column")).toHaveCount(24);
  await expect(page).toHaveURL(/since=/);
  await expect(rows(page).first()).toBeVisible();
  await page.getByRole("radio", { name: "Any time", exact: true }).check({ force: true });
  await expect(chart.locator(".ch-column")).toHaveCount(days);
});

test("the chart counts a burst of requests even while search narrows the list", async ({ page }) => {
  await open(page);
  const chart = page.getByRole("region", { name: "Requests over time" });
  const today = chart.getByRole("link", { name: /^Today/ });
  const before = await today.getAttribute("aria-label");
  const count = Number(before?.match(/^Today: ([\d,]+)/)?.[1]?.replaceAll(",", ""));
  expect(count).toBeGreaterThan(0);
  const search = page.getByLabel("Search requests");
  await search.fill("no-match-for-this-trace");
  await expect(rows(page)).toHaveCount(0);
  await send("gpt-demo-mini");
  await send("claude-demo-haiku");
  await expect(today).toHaveAccessibleName(new RegExp(`^Today: ${(count + 2).toLocaleString()}\\.`));
  await expect(chart).toContainText("before text search");
  await search.clear();
  await expect(chart).not.toContainText("before text search");
  await expect(rows(page).first()).toContainText("claude-demo-haiku");
});
