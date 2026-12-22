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
const rows = (page: Page) => page.locator('[data-page="requests"] [data-part="request-row"]');
const seqs = (page: Page) =>
  page.locator("[data-seq]").evaluateAll((all) => all.map((e) => Number(e.getAttribute("data-seq"))));
const newer = (page: Page) => page.locator('[data-part="requests-new"]').getByRole("button");

const open = async (page: Page) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await expect(rows(page).first()).toBeVisible();
};

test("a request shows at the top as it finishes, and the page has no Refresh button", async ({ page }) => {
  await open(page);
  await expect(page.getByRole("button", { name: "Refresh", exact: true })).toHaveCount(0);
  const [top = 0] = await seqs(page);
  await send("gpt-demo-mini");
  await expect.poll(async () => (await seqs(page))[0]).toBe(top + 1);
  await expect(rows(page).first()).toContainText("gpt-demo-mini");
});

test("a request that does not match the filter stays out of the list", async ({ page }) => {
  await open(page);
  await page.goto(`${core.base}/panel/#/requests?model=gpt-demo-mini`);
  await expect(rows(page).filter({ hasText: "claude-demo-sonnet" })).toHaveCount(0);
  const [top = 0] = await seqs(page);
  await send("claude-demo-sonnet");
  await send("gpt-demo-mini");
  await expect.poll(async () => (await seqs(page))[0]).toBeGreaterThan(top);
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
    const [top = 0] = await seqs(page);
    const read = page.locator("[data-seq]").nth(30);
    await read.evaluate((e) => e.scrollIntoView({ block: "center" }));
    const at = async () => Math.round((await read.boundingBox())?.y ?? -1);
    const before = await at();
    await send("gpt-demo-mini");
    await send("claude-demo-haiku");
    await expect(newer(page)).toHaveText("2 new");
    expect((await seqs(page))[0]).toBe(top);
    expect(await at()).toBe(before);
    await newer(page).click();
    await expect(newer(page)).toHaveCount(0);
    await expect.poll(async () => (await seqs(page))[0]).toBe(top + 2);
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
  const read = page.locator("[data-seq]").nth(30);
  await read.evaluate((e) => e.scrollIntoView({ block: "center" }));
  const at = async () => Math.round((await read.boundingBox())?.y ?? -1);
  const before = await at();
  const [top = 0] = await seqs(page);
  await send("gpt-demo-mini");
  await expect(newer(page)).toHaveText("1 new");
  expect((await seqs(page))[0]).toBe(top);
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
  const [top = 0] = await seqs(page);
  await send("gpt-demo-mini");
  await expect.poll(async () => (await seqs(page))[0]).toBe(top + 1);
  await expect(newer(page)).toHaveCount(0);
});

test("a running request is listed until it finishes", async ({ page }) => {
  let running: unknown[] = [
    { id: "run-1", started_at: new Date(Date.now() - 5_000).toISOString(), model: "claude-demo-sonnet" },
  ];
  await page.route("**/v0/management/requests", (route) => route.fulfill({ json: { requests: running } }));
  await open(page);
  const row = page.locator('[data-part="request-running"]');
  await expect(row).toContainText("claude-demo-sonnet");
  await expect(row).toContainText(/\d+ s/);
  await page.getByRole("radio", { name: "Failed", exact: true }).check({ force: true });
  await expect(row).toHaveCount(0);
  running = [];
  await page.getByRole("radio", { name: "All", exact: true }).check({ force: true });
  await expect(rows(page).first()).toBeVisible();
  await expect(row).toHaveCount(0);
});
