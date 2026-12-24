import { expect, type Page, test } from "@playwright/test";
import { goTo, openAccount, openPanel, pageTitle, signIn, useCore } from "./support";

const core = useCore();

const account = (n: number) => ({
  id: `many-${String(n).padStart(2, "0")}`,
  source: "login",
  refreshable: false,
  extension: "test/alpha",
  kind: "api_key",
  state: "active",
  active_requests: n,
});

const errorLogsAre = (page: Page, count: number) =>
  page.route("**/v0/management/request-error-logs", (route) =>
    route.fulfill({
      json: {
        files: Array.from({ length: count }, (_, i) => ({
          name: `error-${String(i + 1).padStart(2, "0")}.log`,
          size: [7, 123][i % 2],
          modified: "2026-04-15T10:05:38Z",
        })),
      },
    }),
  );

const accountsAre = (page: Page, accounts: unknown[]) =>
  page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({ json: { accounts } });
  });

const event = (n: number) => ({
  seq: n,
  id: `trace-${n}`,
  timestamp: "2026-04-15T10:05:38Z",
  endpoint: "/v1/chat/completions",
  stream: false,
  model: "fake-model",
  provider: "test/alpha",
  account: "usage-account",
  failed: false,
  status: 200,
  latency_ms: 10 + n,
  tokens: { total_tokens: 1000 * n },
});

const NAV_LAYOUTS: [string, string][] = [
  ["sidebar", "sidebar"],
  ["rail", "rail"],
  ["top", "top"],
];

for (const [navLayout, shownFrame] of NAV_LAYOUTS) {
  test(`a long table keeps its header in view under the ${navLayout} navigation`, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 600 });
    await errorLogsAre(page, 25);
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Appearance");
    await page
      .getByRole("radiogroup", { name: "Navigation" })
      .getByRole("radio", { name: navLayout, exact: false })
      .check();
    await expect(page.locator('[data-part="shell"]')).toHaveAttribute("data-frame", shownFrame);
    await goTo(page, "Logs");
    await page.getByRole("tab", { name: "Failed requests", exact: true }).click();
    const rows = page.locator('[data-part="list"] tbody tr');
    await expect(rows).toHaveCount(25);
    const header = page.locator('[data-part="list"] thead th').first();

    await rows.last().evaluate((row) => row.scrollIntoView({ block: "end" }));
    await expect(rows.last()).toBeInViewport();
    await expect(header).toBeInViewport({ ratio: 1 });
    const onTop = await header.evaluate((th) => {
      const box = th.getBoundingClientRect();
      const at = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2);
      return th.contains(at);
    });
    expect(onTop).toBe(true);
    const frame = await page.locator(".table-wrap").boundingBox();
    const head = await header.boundingBox();
    const last = await rows.last().boundingBox();
    expect(Math.abs((head?.y ?? 0) - (frame?.y ?? -100))).toBeLessThanOrEqual(1);
    expect(last?.y ?? 0).toBeGreaterThan((head?.y ?? 0) + (head?.height ?? 0) - 1);
  });
}

test("numbers line up: digits of one width, and a numeric column set against the end edge; a page title keeps proportional figures", async ({
  page,
}) => {
  await errorLogsAre(page, 2);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Logs");
  await page.getByRole("tab", { name: "Failed requests", exact: true }).click();
  const table = page.locator('[data-part="list"]');
  await expect(table.getByRole("columnheader", { name: "Size", exact: true })).toBeVisible();
  const column = await table.locator("thead th").allTextContents();
  const requests = column.indexOf("Size");
  expect(requests).toBeGreaterThan(0);
  const style = (el: Element) => {
    const s = getComputedStyle(el);
    return [s.textAlign, s.fontVariantNumeric];
  };
  expect(await table.locator("thead th").nth(requests).evaluate(style)).toEqual(["end", "tabular-nums"]);
  const cell = table.locator("tbody tr").first().locator("th, td").nth(requests);
  await expect(cell).toContainText("7");
  expect(await cell.evaluate(style)).toEqual(["end", "tabular-nums"]);
  expect((await table.locator("thead th").nth(0).evaluate(style))[0]).toBe("start");
  expect((await pageTitle(page).evaluate(style))[1]).toBe("normal");
});

async function openOwnAccount(page: Page, id: string) {
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    extension: "test/local",
    method: "api_key",
    input: { api_key: `key-${id}`, label: id },
  });
  expect(started.status).toBe(202);
  await expect
    .poll(async () => {
      const r = await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`);
      return r.body.login.state;
    })
    .toBe("done");
  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, id);
  return page.getByRole("main");
}

const turnOff = (page: Page) =>
  page.locator('[data-part="header-actions"]').getByRole("button", { name: "Turn off", exact: true });

const watchBusyMarks = (page: Page) =>
  page.evaluate(() => {
    const w = window as unknown as { busyMarks: number };
    w.busyMarks = 0;
    const look = () => {
      for (const spinner of document.querySelectorAll(".b-button-spinner"))
        if (Number.parseFloat(getComputedStyle(spinner).opacity) > 0) w.busyMarks++;
      requestAnimationFrame(look);
    };
    requestAnimationFrame(look);
  });
const busyMarks = (page: Page) => page.evaluate(() => (window as unknown as { busyMarks: number }).busyMarks);

test("a working button keeps its label and width, shows a mark after a moment and takes one press", async ({
  page,
}) => {
  const detail = await openOwnAccount(page, "busy-1");
  let changes = 0;
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/v0/management/accounts/busy-1", async (route) => {
    if (route.request().method() !== "PATCH") return route.fallback();
    changes++;
    await held;
    await route.fallback();
  });
  const button = turnOff(page);
  const before = await button.boundingBox();
  const initialMark = await button.evaluateHandle((element) => {
    const initial = { opacity: "", delay: 0 };
    const observer = new MutationObserver(() => {
      const mark = element.querySelector(".b-button-spinner");
      if (!mark) return;
      observer.disconnect();
      initial.opacity = getComputedStyle(mark).opacity;
      const show = mark
        .getAnimations()
        .find((a) => a instanceof CSSAnimation && a.animationName === "b-show");
      initial.delay = show?.effect?.getTiming().delay ?? 0;
    });
    observer.observe(element, { childList: true, subtree: true });
    return initial;
  });
  await button.click();
  await expect(button).toHaveAttribute("aria-busy", "true");
  await expect(button).toHaveText("Turn off");
  const mark = button.locator(".b-button-spinner");
  await expect(mark).toHaveCount(1);
  const { opacity, delay } = await initialMark.jsonValue();
  expect(opacity).toBe("0");
  expect(delay).toBeGreaterThan(0);
  await expect
    .poll(() => mark.evaluate((m) => Number.parseFloat(getComputedStyle(m).opacity)))
    .toBeGreaterThan(0);
  expect(await mark.evaluate((m) => getComputedStyle(m).animationName)).toContain("b-spin");
  const working = await button.boundingBox();
  expect(working?.width).toBeCloseTo(before?.width ?? -1, 2);
  expect(working?.height).toBeCloseTo(before?.height ?? -1, 2);
  await button.dispatchEvent("click");
  expect(changes).toBe(1);

  release();
  const turnOn = detail.getByRole("button", { name: "Turn on: busy-1", exact: true });
  await expect(turnOn).toBeVisible();
  await expect(turnOn).not.toHaveAttribute("aria-busy", "true");
  expect(changes).toBe(1);
});

test("a button whose action answers at once never shows the mark", async ({ page }) => {
  await openOwnAccount(page, "busy-2");
  await page.route("**/v0/management/accounts/busy-2", async (route) => {
    if (route.request().method() !== "PATCH") return route.fallback();
    await route.fulfill({
      json: { account: { id: "busy-2", source: "login", state: "active", refreshable: false } },
    });
  });
  await watchBusyMarks(page);
  const changed = page.waitForResponse((r) => r.request().method() === "PATCH");
  await turnOff(page).click();
  await changed;
  await expect(turnOff(page)).not.toHaveAttribute("aria-busy", "true");
  await page.waitForTimeout(400);
  expect(await busyMarks(page)).toBe(0);
});

test("with reduced motion the busy mark stands still", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  const detail = await openOwnAccount(page, "busy-3");
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/v0/management/accounts/busy-3", async (route) => {
    if (route.request().method() !== "PATCH") return route.fallback();
    await held;
    await route.fallback();
  });
  const button = turnOff(page);
  await button.click();
  const mark = button.locator(".b-button-spinner");
  await expect
    .poll(() => mark.evaluate((m) => Number.parseFloat(getComputedStyle(m).opacity)))
    .toBeGreaterThan(0);
  expect(await mark.evaluate((m) => getComputedStyle(m).animationName)).toBe("b-show");
  release();
  await expect(detail.getByRole("button", { name: "Turn on: busy-3", exact: true })).toBeVisible();
});

test("Accounts: an empty list leads to Add an account, a search with no match can be cleared", async ({
  page,
}) => {
  await accountsAre(page, []);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const main = page.getByRole("main");
  const pane = main.locator('[data-part="empty"]');
  await expect(pane).toContainText("Which accounts do you pay for?");
  await expect(pane).toContainText(
    "Add a subscription or an API key. pluxy pools your accounts and moves on when one runs out.",
  );
  await pane.getByRole("link", { name: "Add an account", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Add an account" })).toBeVisible();

  await page.unroute("**/v0/management/accounts");
  await accountsAre(
    page,
    Array.from({ length: 7 }, (_, i) => account(i + 1)),
  );
  await goTo(page, "Accounts");
  const rows = page.locator('[data-part="account-row"]');
  await expect(rows).toHaveCount(7);
  const search = page.getByPlaceholder("Find an account");
  await search.fill("nothing-like-this");
  const empty = main.locator('[data-part="empty"]');
  await expect(empty).toContainText('No account matches "nothing-like-this".');
  await empty.getByRole("button", { name: "Clear search", exact: true }).click();
  await expect(rows).toHaveCount(7);
  await expect(search).toHaveValue("");
  await expect(empty).toHaveCount(0);
});

test("a list that failed to load shows the failure, not an empty state", async ({ page }) => {
  const fail = (route: import("@playwright/test").Route) =>
    route.request().method() === "GET"
      ? route.fulfill({
          status: 500,
          json: { error: { code: "internal", message: "core could not read it" } },
        })
      : route.fallback();
  await page.route("**/v0/management/accounts", fail);
  await page.route("**/v0/management/usage/events?*", fail);
  await page.route("**/v0/management/packages", fail);
  await openPanel(page, core);
  await signIn(page, core);
  const main = page.getByRole("main");
  for (const name of ["Accounts", "Requests", "Extensions"]) {
    await goTo(page, name);
    await expect(page).toHaveTitle(new RegExp(`^${name} · `));
    await expect(main.getByRole("alert").filter({ hasText: "core could not read it" }).first()).toBeVisible();
    await expect(main.locator('[data-part="empty"]')).toHaveCount(0);
  }
});

test("Requests: no request leads to a tool, filters with no match can be cleared, a trace ID copies", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.route("**/v0/management/usage/events?*", (route) => {
    const filtered = new URL(route.request().url()).searchParams.get("model");
    const events = filtered === null ? [event(2), { ...event(1), model: "other-model" }] : [];
    return route.fulfill({ json: { events, next: 1, more: false, lost: false } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  const rows = page.locator('[data-page="requests"] [data-part="request-row"]');
  await expect(rows).toHaveCount(2);

  const row = rows.filter({ hasText: "fake-model" }).first();
  await row.getByRole("button", { expanded: false }).click();
  const trace = page.locator('[data-part="detail"] [data-part="trace-id"]');
  await expect(trace).toContainText("trace-2");
  await trace.getByRole("button", { name: "Copy trace ID trace-2", exact: true }).click();
  await expect(trace.getByRole("button")).toHaveText("Copied");
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("trace-2");
  await expect(row.getByRole("button", { expanded: true })).toBeVisible();

  await page.goto(`${core.base}/panel/#/requests?model=no-such-model`);
  const empty = page.getByRole("main").locator('[data-part="empty"]');
  await expect(empty).toHaveAttribute("data-variant", "filter");
  await expect(empty).toContainText("No requests match.");
  await empty.getByRole("button", { name: "Clear filters", exact: true }).click();
  await expect(rows).toHaveCount(2);
  expect(new URL(page.url()).hash).toBe("#/requests");

  await page.unroute("**/v0/management/usage/events?*");
  await page.route("**/v0/management/usage/events?*", (route) =>
    route.fulfill({ json: { events: [], next: 0, more: false, lost: false } }),
  );
  await page.route("**/v0/management/usage?*", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        total_requests: 0,
        series: [],
        models: [],
        providers: [],
        accounts: [],
        keys: [],
      },
    }),
  );
  await goTo(page, "Home");
  await goTo(page, "Requests");
  const none = page.locator('[data-part="state-pane"]');
  await expect(none).toContainText("No recent requests.");
  await none.getByRole("link", { name: "Connect a tool", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Tools" })).toBeVisible();
});

test("Logs: a search with no match can be cleared", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Logs");
  const log = page.getByRole("region", { name: "pluxy's log", exact: true });
  const lines = log.locator('[data-part="log-line"]');
  await expect(lines.first()).toBeVisible();
  await page.getByLabel("Find in log").fill("nothing-like-this");
  const show = page.getByRole("group", { name: "Show", exact: true });
  await show.getByRole("radio", { name: "Warnings", exact: true }).check();
  const empty = log.locator('[data-part="empty"]');
  await expect(empty).toHaveAttribute("data-variant", "filter");
  await empty.getByRole("button", { name: "Clear filters", exact: true }).click();
  await expect(lines.first()).toBeVisible();
  await expect(page.getByLabel("Find in log")).toHaveValue("");
  await expect(show.getByRole("radio", { name: "All", exact: true })).toBeChecked();
});

test("Extensions: with none installed, it says so and the list on offer is still there", async ({ page }) => {
  await page.route("**/v0/management/packages", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({ json: { packages: [] } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Extensions");
  const empty = page.getByRole("main").locator('[data-part="empty"]');
  await expect(empty).toContainText("Nothing installed yet");
  await expect(empty).toContainText("Pick one below, or add one from a link or a file.");
  await expect(page.getByRole("tab", { name: /^Installed 0$/ })).toBeVisible();
  await page.getByRole("tab", { name: /^Add more/ }).click();
  const offers = page.getByRole("region", { name: /^Add more/ });
  await expect(offers.getByRole("button", { name: /^Install / }).first()).toBeVisible();
});
