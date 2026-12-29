import { expect, type Page, test } from "@playwright/test";
import { closeSettings, goTo, openPanel, openSettings, signIn, useCore } from "./support";

const core = useCore({ pool: true });
const WRONG_NAMES = 60;
const ownKey = { id: "", value: "" };
const SHAPES = [
  { name: "a wide window", width: 1280, height: 800, listHides: false },
  { name: "a phone", width: 390, height: 844, listHides: true },
] as const;

async function send(model: string, key = ownKey.value): Promise<number> {
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${key}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
  });
  await r.arrayBuffer();
  return r.status;
}

const main = (page: Page) => page.locator('[data-part="main"]');
const detail = (page: Page) => page.locator('[data-part="detail"]');
const inRun = (page: Page) => page.locator("[data-in-run]");
const rowButtons = (page: Page) => page.locator(".req-open");
const failedOnly = (page: Page) => page.getByRole("radio", { name: "Failed", exact: true });
const providerError = (page: Page) => page.locator('.reason-chip[data-reason="upstream"]');
const hash = (page: Page) => new URL(page.url()).hash;
const top = (page: Page) => main(page).evaluate((el) => Math.round(el.scrollTop));
const steps = (page: Page) => page.evaluate(() => history.length);

async function openRequests(page: Page, query = "") {
  await openPanel(page, core, `/panel/#/requests${query}`);
  await signIn(page, core);
  await expect(rowButtons(page).first()).toBeVisible();
}

const paneStill = (page: Page) =>
  detail(page).evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)).then(() => undefined));

async function openProviderErrorRun(page: Page) {
  const run = page.locator('[data-part="request-run"]').filter({ hasText: "server-error" }).first();
  await run.getByRole("button").click();
  await expect(inRun(page).first()).toBeVisible();
}

test.beforeAll(async () => {
  const set = await core.mgmt("PATCH", "/accounts/work-max", {
    models: ["claude-demo-sonnet", "claude-demo-haiku", "claude-demo-opus", "server-error"],
  });
  expect(set.status).toBe(200);
  const made = await core.mgmt<{ key: { id: string }; value: string }>("POST", "/client-keys", {
    label: "Request history",
  });
  expect(made.status).toBe(201);
  Object.assign(ownKey, { id: made.body.key.id, value: made.body.value });
  expect(await send("server-error", core.clientKey)).toBe(500);
  for (let n = 0; n < 3; n++) expect(await send("server-error")).toBe(500);
  for (let n = 0; n < WRONG_NAMES; n++) expect(await send(`wrong-name-${n}`)).toBe(404);
});

for (const shape of SHAPES) {
  test(`on ${shape.name}, a failed request is still open after a look at its account, and Back closes it onto the same place in the list`, async ({
    page,
  }) => {
    await page.setViewportSize(shape);
    await openRequests(page);
    await failedOnly(page).check({ force: true });
    await expect(rowButtons(page)).toHaveCount(50);
    await page.getByRole("button", { name: "Show older" }).click();
    await openProviderErrorRun(page);
    const listed = await rowButtons(page).count();
    expect(listed).toBeGreaterThan(50);
    const request = inRun(page).nth(1);
    await request.evaluate((el) => el.scrollIntoView({ block: "center" }));
    const at = await top(page);
    expect(at).toBeGreaterThan(500);

    await request.getByRole("button").click();
    await expect(detail(page)).toContainText("server-error");
    const opened = hash(page);
    expect(opened).toMatch(/^#\/requests\?failed=1&trace=[\w-]+&seq=\d+$/);
    await paneStill(page);
    if (!shape.listHides) expect(await top(page)).toBe(at);
    await detail(page).getByRole("link", { name: "Open account", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Work", exact: true })).toBeVisible();

    await page.goBack();
    await expect(detail(page)).toContainText("server-error");
    expect(hash(page)).toBe(opened);
    if (!shape.listHides) await expect(failedOnly(page)).toBeChecked();
    await expect(shape.listHides ? detail(page) : request.getByRole("button")).toBeFocused();
    await expect(rowButtons(page)).toHaveCount(listed);
    if (!shape.listHides) expect(await top(page)).toBe(at);

    await page.goBack();
    await expect(detail(page)).toHaveCount(0);
    expect(hash(page)).toBe("#/requests?failed=1");
    await expect(failedOnly(page)).toBeChecked();
    await expect(rowButtons(page)).toHaveCount(listed);
    await expect(request.getByRole("button")).toBeFocused();
    expect(await top(page)).toBe(at);

    await page.goForward();
    await expect(detail(page)).toContainText("server-error");
    await expect(shape.listHides ? detail(page) : request.getByRole("button")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(detail(page)).toHaveCount(0);
    expect(hash(page)).toBe("#/requests?failed=1");
    await expect(request.getByRole("button")).toBeFocused();
    expect(await top(page)).toBe(at);
  });

  test(`on ${shape.name}, Back from a request's log returns to the request and its filters, with focus on the link that opened the log`, async ({
    page,
  }) => {
    await page.setViewportSize(shape);
    await openRequests(page);
    await failedOnly(page).check({ force: true });
    await providerError(page).click();
    await openProviderErrorRun(page);
    const request = inRun(page).nth(1).getByRole("button");
    await request.click();
    const opened = hash(page);
    const trace = detail(page).locator('.facts a[href^="#/failed-requests/"]');
    const check = detail(page).getByRole("link", { name: "Check for a log" });
    const logText = page.getByRole("region", { name: /^Log of/ });
    for (const link of [trace, check]) {
      await paneStill(page);
      await link.evaluate((el) => el.scrollIntoView({ block: "center" }));
      for (const [activate, leave] of [
        [() => link.click(), () => detail(page).getByRole("button", { name: "Close" }).click()],
        [() => link.press("Enter"), () => page.goBack()],
      ] as const) {
        await activate();
        await expect(logText).toBeVisible();
        await leave();
        await expect(providerError(page)).toHaveAttribute("aria-pressed", "true");
        expect(hash(page)).toBe(opened);
        await expect(detail(page)).toContainText("server-error");
        await expect(link).toBeFocused();
        await expect(link).toBeInViewport();
      }
    }
  });

  test(`on ${shape.name}, stepping through requests adds one step to go back, and a reload keeps the one shown`, async ({
    page,
  }) => {
    await page.setViewportSize(shape);
    await openRequests(page, "?failed=1");
    const before = await steps(page);
    await rowButtons(page).nth(3).focus();
    await page.keyboard.press("Enter");
    await expect(detail(page)).toBeVisible();
    await detail(page).focus();
    const first = hash(page);
    await page.keyboard.press("j");
    await expect.poll(() => hash(page)).not.toBe(first);
    await page.keyboard.press("j");
    const third = await rowButtons(page).nth(5).locator("xpath=ancestor::tbody").getAttribute("data-seq");
    await expect.poll(() => hash(page)).toContain(`seq=${third}`);
    expect(await steps(page)).toBe(before + 1);
    await page.reload();
    await expect(detail(page)).toBeVisible();
    expect(hash(page)).toContain(`seq=${third}`);
    await detail(page)
      .getByRole("button", { name: shape.listHides ? "Back to the list" : "Close details" })
      .click();
    await expect(detail(page)).toHaveCount(0);
    expect(hash(page)).toBe("#/requests?failed=1");
    await expect(page.locator(`[data-seq="${third}"] .req-open`)).toBeFocused();
  });

  test(`on ${shape.name}, a request opened from its address closes onto the list, and Back leaves for the page before`, async ({
    page,
  }) => {
    const events = await core.mgmt<{ events: { id: string; seq: number }[] }>(
      "GET",
      "/usage/events?failed=true&before=0&limit=40",
    );
    const event = events.body.events[30];
    if (!event) throw new Error("the pool has too few failed requests");
    await page.setViewportSize(shape);
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Usage");
    await page.goto(`${core.base}/panel/#/requests?failed=1&trace=${event.id}`);
    await expect(detail(page)).toBeVisible();
    await page.goBack();
    await expect(page.getByRole("heading", { level: 1, name: "Usage", exact: true })).toBeVisible();
    await page.goForward();
    await expect(detail(page)).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(detail(page)).toHaveCount(0);
    expect(hash(page)).toBe("#/requests?failed=1");
    await expect(page.locator(`[data-seq="${event.seq}"] .req-open`)).toBeFocused();
    await page.goBack();
    await expect(page.getByRole("heading", { level: 1, name: "Usage", exact: true })).toBeVisible();
  });
}

test("requests that arrive while an account is open wait above the place the list was left at", async ({
  page,
}) => {
  await openRequests(page, "?failed=1");
  const request = rowButtons(page).nth(30);
  await request.evaluate((el) => el.scrollIntoView({ block: "center" }));
  const seq = await request.locator("xpath=ancestor::tbody").getAttribute("data-seq");
  const same = page.locator(`[data-seq="${seq}"]`);
  const y = async () => Math.round((await same.boundingBox())?.y ?? -1);
  const before = await y();
  await request.click();
  await page.goto(`${core.base}/panel/#/accounts/work-max`);
  await expect(page.getByRole("heading", { level: 1, name: "Work", exact: true })).toBeVisible();
  await send("wrong-while-away-1");
  await send("wrong-while-away-2");
  await page.goBack();
  await expect(detail(page)).toBeVisible();
  await expect(page.locator('[data-part="requests-new"]')).toHaveText("2 new");
  expect(await y()).toBe(before);
});

test("Settings opened from the sidebar leaves the Requests filters as they were", async ({ page }) => {
  await openRequests(page);
  await failedOnly(page).check({ force: true });
  await openSettings(page, "General");
  await closeSettings(page);
  await expect(failedOnly(page)).toBeChecked();
  expect(hash(page)).toBe("#/requests?failed=1");
});

test("changing a filter closes the open request, and Back returns to the list as it was filtered before", async ({
  page,
}) => {
  const ours = `key=${ownKey.id}`;
  await openRequests(page, `?failed=1&${ours}`);
  const listed = await rowButtons(page).count();
  await rowButtons(page).nth(2).click();
  await expect(detail(page)).toBeVisible();
  await providerError(page).click();
  await expect(detail(page)).toHaveCount(0);
  expect(hash(page)).toBe(`#/requests?failed=1&reason=upstream&${ours}`);
  await expect(rowButtons(page)).toHaveCount(1);
  await page.goBack();
  await expect(rowButtons(page)).toHaveCount(listed);
  await expect(detail(page)).toHaveCount(0);
  expect(hash(page)).toBe(`#/requests?failed=1&${ours}`);
});

test("a search keeps the open request, and its address", async ({ page }) => {
  await openRequests(page, "?failed=1");
  await rowButtons(page).nth(2).click();
  await expect(detail(page)).toBeVisible();
  const open = hash(page);
  await page.getByRole("searchbox", { name: "Search requests" }).fill(`wrong-name-${WRONG_NAMES - 1}`);
  await expect(rowButtons(page)).toHaveCount(1);
  await expect(detail(page)).toBeVisible();
  expect(hash(page)).toBe(`${open}&q=wrong-name-${WRONG_NAMES - 1}`);
  await page.getByRole("searchbox", { name: "Search requests" }).fill("");
  expect(hash(page)).toBe(open);
});

const turn = (seq: number, model: string, id?: string) => ({
  seq,
  ...(id ? { id } : {}),
  timestamp: new Date(Date.now() - (100 - seq) * 1000).toISOString(),
  endpoint: "/v1/responses",
  stream: true,
  model,
  failed: true,
  status: 502,
  error_code: "upstream",
  latency_ms: 85,
});

test("turns that share one trace ID, and a request without one, each open and reopen as themselves", async ({
  page,
}) => {
  const events = [turn(3, "turn-new", "shared"), turn(2, "turn-old", "shared"), turn(1, "no-trace")];
  await page.route("**/v0/management/usage/events?*", (route) =>
    route.fulfill({ json: { events, next: 1, more: false, lost: false } }),
  );
  await openRequests(page);
  const all = page.url();
  for (const [seq, model] of [
    [2, "turn-old"],
    [1, "no-trace"],
    [3, "turn-new"],
  ] as const) {
    await page.goto(all);
    await page.locator(`[data-seq="${seq}"] .req-open`).click();
    await expect(detail(page).locator(".req-pane-title")).toHaveText(model);
    await page.reload();
    await expect(detail(page).locator(".req-pane-title")).toHaveText(model);
  }
  await page.goto(`${core.base}/panel/#/requests?trace=shared`);
  await expect(detail(page).locator(".req-pane-title")).toHaveText("turn-new");
});

for (const shape of SHAPES) {
  test(`on ${shape.name}, nearby requests include successes and Back restores the failed search`, async ({
    page,
  }) => {
    await page.setViewportSize(shape);
    expect(await send("claude-demo-sonnet")).toBe(200);
    const model = `nearby-missing-${shape.width}`;
    expect(await send(model)).toBe(404);
    expect(await send("claude-demo-sonnet")).toBe(200);
    await openRequests(page, `?failed=1&q=${model}`);
    const original = rowButtons(page).first();
    await original.click();
    const opened = hash(page);
    const nearby = page.getByRole("button", { name: "Nearby requests" });
    await expect(nearby).toBeVisible();
    await nearby.focus();
    await page.keyboard.press("Enter");
    const marker = page.getByRole("button", { name: /Original/ });
    await expect(marker).toBeFocused();
    expect(hash(page)).toMatch(/device=.+&since=.+&until=/);
    expect(hash(page)).not.toMatch(/failed=|q=/);
    await page.keyboard.press("j");
    await expect(page.locator(".req-open:focus")).toHaveAccessibleName(/Succeeded/);
    await page.keyboard.press("k");
    await expect(marker).toBeFocused();
    await page.keyboard.press("k");
    await page.keyboard.press("Enter");
    await expect(detail(page)).toContainText("Succeeded");
    await expect(detail(page)).toContainText("claude-demo-sonnet");
    if (shape.listHides) {
      await page.reload();
      await expect(detail(page)).toContainText("Succeeded");
      await page.keyboard.press("Escape");
      await expect(marker).toBeVisible();
    }
    await page.getByRole("button", { name: "Back to original request" }).click();
    await expect(detail(page)).toContainText(model);
    expect(hash(page)).toBe(opened);
    await page.keyboard.press("Escape");
    await expect(original).toBeFocused();
    await expect(failedOnly(page)).toBeChecked();
    await expect(page.getByRole("searchbox", { name: "Search requests" })).toHaveValue(model);
  });
}

for (const shape of SHAPES) {
  const submit = shape.listHides ? "click" : "Enter";
  test(`on ${shape.name}, a full trace submitted by ${submit} searches past the loaded requests and Back restores the search`, async ({
    page,
  }) => {
    const reply = await core.mgmt<{ events: { id: string }[] }>(
      "GET",
      "/usage/events?model=server-error&before=0&limit=1",
    );
    const trace = reply.body.events[0]?.id;
    if (!trace) throw new Error("the server error has no trace ID");
    await page.setViewportSize(shape);
    await openRequests(page, shape.listHides ? "?failed=1&model=wrong-name-1" : "?failed=1");
    const search = page.getByRole("searchbox", { name: "Search requests" });
    const find = page.getByRole("button", { name: "Find in all requests" });
    const lookups: string[] = [];
    page.on("request", (r) => {
      const url = new URL(r.url());
      if (url.pathname.endsWith("/usage/events")) lookups.push(url.search);
    });
    await search.fill(trace.slice(0, -1));
    await expect(find).toHaveCount(0);
    await search.fill(` ${trace} `);
    await expect(find).toBeVisible();
    await expect(rowButtons(page)).toHaveCount(0);
    expect(lookups).toEqual([]);
    const backTo = hash(page);
    if (submit === "click") await find.click();
    else await search.press("Enter");
    await expect(detail(page)).toContainText("server-error");
    await expect(rowButtons(page)).toHaveCount(1);
    await expect(failedOnly(page)).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Save as spreadsheet" })).toHaveCount(0);
    expect(lookups).toEqual([`?before=0&limit=100&trace=${trace}`]);
    const log = detail(page).getByRole("link", { name: "Check for a log" });
    await log.click();
    await expect(page.getByRole("region", { name: `Log of ${trace}` })).toBeVisible();
    await page.goBack();
    await expect(log).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(rowButtons(page)).toBeFocused();
    await page.getByRole("button", { name: "Back to search" }).click();
    await expect(search).toBeFocused();
    await expect(failedOnly(page)).toBeChecked();
    expect(hash(page)).toBe(backTo);
  });
}
