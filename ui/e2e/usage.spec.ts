import { readFile } from "node:fs/promises";
import { expect, type Page, test } from "@playwright/test";
import { goTo, nav, openFold, openPanel, signIn, useCore } from "./support";

const core = useCore();

async function ask(model: string, key = core.clientKey) {
  const response = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${key}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
  });
  await response.text();
  const trace = response.headers.get("X-CPA-TRACE-ID");
  if (!trace) throw new Error("core sent no trace ID");
  return { status: response.status, trace };
}

async function addAccount(id: string, priority: number, settings?: Record<string, unknown>) {
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    models: ["fake-model", "server-error"],
    priority,
    settings,
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: `test-${id}`, label: id },
  });
  expect(started.status).toBe(202);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`)).body.login
          .state,
    )
    .toBe("done");
}

const trace: Record<string, string> = {};
const rows = (page: Page) => page.locator('[data-page="requests"] [data-part="request-row"]');
const row = (page: Page, id: string) => page.locator(`[data-trace="${id}"] [data-part="request-row"]`);
const pane = (page: Page) => page.locator('[data-part="detail"]');
const filterMenu = (page: Page) => page.getByRole("dialog", { name: "Filter requests" });
const kindOption = (page: Page, kind: string) =>
  filterMenu(page).getByRole("option", { name: new RegExp(`^${kind}`) });
const valueOption = (page: Page, value: string) =>
  filterMenu(page).getByRole("option", { name: new RegExp(`^${value}\\b`) });
const choose = async (page: Page, kind: string, option: string) => {
  const button = page.getByRole("button", { name: kind, exact: true });
  await button.click();
  await expect(filterMenu(page).getByRole("combobox", { name: kind, exact: true })).toBeFocused();
  await valueOption(page, option).click();
  await expect(filterMenu(page)).toHaveCount(0);
  await expect(button).toBeFocused();
};

test.beforeAll(async () => {
  await addAccount("usage-account", 1);
  trace.ok = (await ask("fake-model")).trace;
  const failed = await ask("server-error");
  expect(failed.status).toBe(500);
  trace.failed = failed.trace;
  await addAccount("usage-second", 5);
  const made = await core.mgmt<{ value: string }>("POST", "/client-keys", { label: "Claude Code" });
  expect(made.status).toBe(201);
  trace.named = (await ask("fake-model", made.body.value)).trace;
});

test("Usage opens just the failures in an account's row and keeps the filtered view on Back", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  const url = `${core.base}/panel/#/usage?range=30d&by=account&provider=test%2Falpha`;
  await page.goto(url);
  const table = page.locator('[data-part="usage-breakdown"]');
  const failed = table.getByRole("link", { name: /Failed requests for usage-account/ });
  await expect(failed).toContainText("50%");
  await expect(table.getByRole("link", { name: /Failed requests for usage-second/ })).toHaveCount(0);
  const all = table.getByRole("link", { name: "Requests of usage-account" });
  const query = new URLSearchParams((await all.getAttribute("href"))?.split("?")[1]);
  expect(query.has("since")).toBe(true);
  expect(query.get("provider")).toBe("test/alpha");
  expect(query.has("failed")).toBe(false);
  await all.focus();
  await page.keyboard.press("Tab");
  await expect(failed).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(rows(page)).toHaveCount(1);
  await expect(row(page, trace.failed ?? "")).toBeVisible();
  const filters = new URLSearchParams(new URL(page.url()).hash.split("?")[1]);
  expect(Object.fromEntries(filters)).toEqual({ ...Object.fromEntries(query), failed: "1" });
  await page.reload();
  await expect(row(page, trace.failed ?? "")).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(url);
  await expect(failed).toContainText("50%");
});

test("Requests opens newest first; Failed, an account and a key filter it, and the address carries them", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(page.getByRole("heading", { level: 1, name: "Requests", exact: true })).toBeVisible();
  await expect(rows(page)).toHaveCount(3);
  await expect(rows(page).first()).toContainText("usage-second");
  await expect(rows(page).first()).toContainText("Claude Code");
  await expect(page.getByRole("heading", { level: 2, name: "Today" })).toBeVisible();
  await expect(nav(page).getByRole("link", { name: "Requests" })).toHaveAttribute("aria-current", "page");

  await page.getByRole("radio", { name: "Failed", exact: true }).check();
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText("server-error");
  expect(new URL(page.url()).hash).toBe("#/requests?failed=1");

  await choose(page, "Account", "usage-second");
  await expect(page.getByRole("button", { name: /^Account is usage-second/ })).toBeVisible();
  await expect(page.getByText("No requests match.")).toBeVisible();
  await page.getByRole("button", { name: "Clear filters", exact: true }).click();
  await expect(rows(page)).toHaveCount(3);
  expect(new URL(page.url()).hash).toBe("#/requests");

  await choose(page, "Account", "usage-second");
  await expect(rows(page)).toHaveCount(1);
  await choose(page, "Tool or key", "Claude Code");
  await expect(rows(page)).toHaveCount(1);
  const hash = new URL(page.url()).hash;
  expect(hash).toMatch(/^#\/requests\?account=usage-second&key=/);

  await page.reload();
  await expect(rows(page)).toHaveCount(1);
  await expect(page.getByRole("button", { name: /^Account is usage-second/ })).toBeVisible();
  await expect(page.getByRole("button", { name: /^Tool or key is Claude Code/ })).toBeVisible();
  await page.getByRole("button", { name: "Account", exact: true }).click();
  await expect(valueOption(page, "usage-second")).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Escape");
  await expect(filterMenu(page)).toHaveCount(0);
  await page.getByRole("button", { name: /^Tool or key is Claude Code/ }).click();
  await expect(page.getByRole("button", { name: /^Tool or key is Claude Code/ })).toHaveCount(0);
  expect(new URL(page.url()).hash).toBe("#/requests?account=usage-second");
});

for (const width of [320, 375, 640]) {
  test(`Requests filters fit and work by keyboard at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 640 });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Requests");
    await expect(rows(page)).toHaveCount(3);

    const filter = page.getByRole("button", { name: "Filter", exact: true });
    await page.getByRole("radio", { name: "Any time", exact: true }).press("Tab");
    await expect(filter).toBeFocused();
    await page.keyboard.press("Enter");
    const menu = filterMenu(page);
    await expect(menu).toBeInViewport({ ratio: 1 });
    await expect(menu.getByRole("combobox", { name: "Filter by", exact: true })).toBeFocused();
    expect(await page.getByRole("main").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);

    await page.keyboard.type("Acc");
    await expect(kindOption(page, "Account")).toHaveAttribute("data-active", "");
    await page.keyboard.press("Enter");
    const account = menu.getByRole("combobox", { name: "Account", exact: true });
    await expect(account).toBeFocused();
    await expect(account).toHaveValue("");
    await expect(menu).toBeInViewport({ ratio: 1 });
    await page.keyboard.press("End");
    await expect(valueOption(page, "usage-second")).toHaveAttribute("data-active", "");
    await page.keyboard.press("Enter");
    await expect(menu).toHaveCount(0);
    await expect(filter).toBeFocused();
    await expect(page.getByRole("button", { name: /^Account is usage-second/ })).toBeVisible();
    await expect(rows(page)).toHaveCount(1);
    await expect(rows(page).first()).toContainText("usage-second");

    await page.keyboard.press("Enter");
    await expect(menu.getByRole("combobox", { name: "Filter by", exact: true })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(menu).toHaveCount(0);
    await expect(filter).toBeFocused();
  });
}

test("a row opens in the side pane to why it went where it did, and its trace links to its log", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests`);
  const failed = row(page, trace.failed ?? "");
  await expect(failed).toContainText("Provider error");
  await failed.getByRole("button", { expanded: false }).click();
  await expect(pane(page)).toContainText("Tried usage-account: provider error. No account answered.");
  const account = pane(page).getByRole("link", { name: "Open account" });
  await expect(account).toHaveAttribute("href", "#/accounts/usage-account");
  await expect(account).toHaveAttribute("title", "Open usage-account");
  await expect(pane(page).getByRole("link", { name: trace.failed })).toHaveAttribute(
    "href",
    `#/failed-requests/${trace.failed}`,
  );
  const named = row(page, trace.named ?? "");
  await named.getByRole("button", { expanded: false }).click();
  await expect(pane(page)).toContainText("usage-second comes first in its provider's account order.");
  await expect(pane(page).getByRole("link", { name: "Order & fallbacks" })).toHaveAttribute(
    "href",
    "#/routing",
  );
  const ok = row(page, trace.ok ?? "");
  await ok.getByRole("button", { expanded: false }).click();
  await expect(failed.getByRole("button", { expanded: true })).toHaveCount(0);
  await expect(pane(page)).toHaveCount(1);
  await expect(pane(page)).toContainText("usage-account is the only account that serves fake-model.");
  await expect(pane(page).getByRole("link", { name: trace.ok })).toHaveCount(0);
  await expect(pane(page).getByText(trace.ok ?? "", { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(pane(page)).toHaveCount(0);
  await expect(ok.getByRole("button", { expanded: false })).toBeFocused();
  try {
    await core.mgmt("PATCH", "/settings", { logs: { request_log: true } });
    await row(page, trace.ok ?? "")
      .getByRole("button", { expanded: false })
      .click();
    await expect(pane(page).getByRole("link", { name: trace.ok })).toHaveAttribute(
      "href",
      `#/failed-requests/${trace.ok}`,
    );
  } finally {
    await core.mgmt("PATCH", "/settings", { logs: { request_log: false } });
  }
});

test("the end of the list says how far back pluxy keeps requests", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(rows(page)).toHaveCount(3);
  await expect(
    page.getByText(/^That is every request pluxy keeps, back to \d{1,2}:\d\d(?:\s?[AP]M)? today\./),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Show older" })).toHaveCount(0);
});

test("Requests opens one request from an address, and says when it is no longer kept", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests?trace=${trace.ok}`);
  const line = row(page, trace.ok ?? "").getByRole("button", { expanded: true });
  await expect(line).toBeVisible();
  await expect(line).toBeFocused();
  await expect(page.getByText("Request not found in recent history on this computer.")).toHaveCount(0);
  await page.goto(`${core.base}/panel/#/requests?trace=no-such-request`);
  await expect(page.getByText("Request not found in recent history on this computer.")).toBeVisible();
  await expect(rows(page)).toHaveCount(3);
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(page.getByRole("heading", { level: 1, name: "Requests", exact: true })).toBeVisible();
  await expect(rows(page)).toHaveCount(3);
});

test("a request that fell back says how many accounts failed, and its row what each attempt came to", async ({
  page,
}) => {
  await addAccount("tries-first", 90, { exhausted_until: Math.floor(Date.now() / 1000) + 3600 });
  await addAccount("tries-second", 80);
  const answered = await ask("fake-model");
  expect(answered.status).toBe(200);
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests`);
  const request = row(page, answered.trace);
  await expect(request).toContainText("tries-second");
  await expect(request.locator(".req-detour")).toHaveText("2nd try");
  await expect(request.locator(".req-detour")).toHaveAttribute("title", "after 1 other");
  await request.getByRole("button", { expanded: false }).click();
  await expect(pane(page)).toContainText(/Tried tries-first: .+\. Then tries-second answered in /);
  await expect(pane(page)).toContainText(
    "tries-second is a backup in its provider's account order: no account above it could take the request then.",
  );
  const retry = request.locator(".req-detour");
  await expect(retry).toBeInViewport({ ratio: 1 });
  expect(await retry.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  const attempts = pane(page).locator(".request-attempts li");
  await expect(attempts).toHaveCount(2);
  await expect(attempts.nth(0)).toContainText("tries-first");
  await expect(attempts.nth(1)).toContainText("tries-second");
  await expect(attempts.nth(1)).toContainText("Succeeded");
});

const bars = (page: Page) => page.locator('[data-part="usage-panel"] .ch-column');
const usageTotal = (page: Page) => page.locator('.usage-tile[data-metric="requests"] .usage-tile-value');

test("Usage adds the requests up by range; a name filters, and its requests are one link away", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
  await expect(page.locator(".usage-figures")).toContainText(/\d+ requests · \d+(\.\d)?% succeeded/);
  await expect(bars(page)).toHaveCount(7);
  await page.getByRole("radio", { name: "30 days", exact: true }).check();
  await expect(bars(page)).toHaveCount(30);
  await page.getByRole("radio", { name: "90 days", exact: true }).check();
  await expect(bars(page)).toHaveCount(90);
  await page.getByRole("radio", { name: "Day", exact: true }).check();
  await expect.poll(() => bars(page).count()).toBeGreaterThanOrEqual(23);
  await page.getByRole("radio", { name: "7 days", exact: true }).check();
  await expect(bars(page)).toHaveCount(7);

  const panel = page.locator('[data-part="usage-panel"]');
  await panel.getByRole("button", { name: "Show the numbers" }).click();
  const numbers = panel.locator('[data-part="chart-numbers"]');
  await expect(numbers.getByRole("columnheader", { name: "Day" })).toBeVisible();
  await panel.getByRole("button", { name: "Hide the numbers" }).click();
  await expect(numbers).toHaveCount(0);

  await page.getByRole("radio", { name: "Account", exact: true }).check();
  await expect(page.getByRole("heading", { name: "Requests by account" })).toBeVisible();
  await page
    .locator('[data-part="usage-breakdown"]')
    .getByRole("button", { name: "usage-second", exact: true })
    .click();
  await expect(page.getByRole("button", { name: /^Account is usage-second/ })).toBeVisible();
  await expect(usageTotal(page)).toHaveText("1");
  await expect(page.getByRole("radio", { name: "Tool", exact: true })).toBeChecked();
  await page.getByRole("link", { name: "See these requests" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Requests", exact: true })).toBeVisible();
  await expect(rows(page)).toHaveCount(1);
  await expect(page.getByRole("button", { name: /^Account is usage-second/ })).toBeVisible();
  await expect(page.getByRole("button", { name: /^When is / })).toBeVisible();
  await page.goto(`${core.base}/panel/#/usage?account=nobody`);
  await expect(page.locator('[data-part="usage-panel"]')).toHaveCount(0);
  await page.getByRole("button", { name: /^Account is nobody/ }).click();
  await expect(page.locator(".usage-figures")).toContainText("requests");
});

test("Usage keeps price fields together on desktop and chart dates apart on a phone", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
  const prices = await openFold(page, "Model prices");
  const rates = prices.getByRole("spinbutton");
  await expect(rates).toHaveCount(0);
  await prices.getByRole("button", { name: "Add a price" }).click();
  await expect(prices.getByLabel("Model", { exact: true })).toBeFocused();
  await expect(rates).toHaveCount(6);
  await page.evaluate(() => document.fonts.ready);
  const rows = await rates.evaluateAll((fields) => fields.map((field) => field.getBoundingClientRect().y));
  expect.soft(rows.every((y) => rows.filter((other) => other === y).length > 1)).toBe(true);

  await page.setViewportSize({ width: 390, height: 844 });
  await expect(prices.getByRole("button", { name: "Save price" })).toBeVisible();
  expect(await prices.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  await expect(bars(page)).toHaveCount(7);
  await expect(bars(page).last()).toContainText("Today");
  await expect
    .poll(() =>
      bars(page)
        .locator("text")
        .evaluateAll((labels) => {
          let prev = -Infinity;
          let gap = Infinity;
          for (const label of labels) {
            const { left, right } = label.getBoundingClientRect();
            gap = Math.min(gap, left - prev);
            prev = right;
          }
          return labels.length < 2 ? 0 : gap;
        }),
    )
    .toBeGreaterThanOrEqual(5);
});

test("the Usage tiles choose what the chart shows, and the address keeps it", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/usage`);
  const tiles = page.locator('[data-part="usage-tiles"]');
  await expect(tiles.getByRole("radio")).toHaveCount(5);
  await expect(tiles.getByRole("radio", { name: /^Requests/ })).toBeChecked();
  await expect(bars(page).last()).toHaveAttribute("aria-label", /^Today: \d+\. /);
  await tiles.getByRole("radio", { name: /^Covered by plans/ }).check();
  await expect(page.getByRole("heading", { name: "Covered by plans by tool" })).toBeVisible();
  await tiles.getByRole("radio", { name: /^Tokens/ }).check();
  await expect(page.getByRole("heading", { name: "Tokens by tool" })).toBeVisible();
  await tiles.getByRole("radio", { name: /^Tokens/ }).focus();
  await page.keyboard.press("ArrowUp");
  await expect(tiles.getByRole("radio", { name: /^Requests/ })).toBeChecked();
  await tiles.getByRole("radio", { name: /^Failed/ }).check();
  expect(new URL(page.url()).hash).toBe("#/usage?show=failed");
  await page.reload();
  await expect(tiles.getByRole("radio", { name: /^Failed/ })).toBeChecked();
});

test("with the record turned off, both tabs say so and link to the switch", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  try {
    await core.mgmt("PATCH", "/settings", {
      usage: { enabled: false },
    });
    await page.goto(`${core.base}/panel/#/requests`);
    const pane = page.locator('[data-part="state-pane"]');
    await expect(pane).toContainText("pluxy is not keeping a record of requests.");
    await expect(pane.getByRole("link", { name: "Turn it on in Config" })).toHaveAttribute(
      "href",
      "#/settings/logging",
    );
    const save = page.getByRole("button", { name: "Save as spreadsheet", exact: true });
    await expect(save).toBeDisabled();
    await expect(save.locator("xpath=..")).toHaveAttribute(
      "title",
      "pluxy is not keeping a record of requests.",
    );
    await page.goto(`${core.base}/panel/#/usage`);
    await expect(pane).toContainText("pluxy is not keeping a record of requests.");
  } finally {
    await core.mgmt("PATCH", "/settings", { usage: { enabled: true } });
  }
});

test("Save as spreadsheet writes the header row and the requests, newest first", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(rows(page).first()).toBeVisible();
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Save as spreadsheet", exact: true }).click();
  const file = await download;
  expect(file.suggestedFilename()).toMatch(/^pluxy-requests-\d{4}-\d\d-\d\d\.csv$/);
  const lines = (await readFile(await file.path(), "utf8")).trim().split(/\r?\n/);
  expect(lines[0]).toBe(
    "Time,Model,Provider,Account,Account name,Client key,Failed,Status,Latency,Tokens,Trace ID,First token,Cost (USD),Subscription at API prices (USD)",
  );
  const ids = lines.slice(1).map((l) => l.split(",").at(-4));
  expect(ids).toContain(trace.ok);
  expect(ids.indexOf(trace.named)).toBeLessThan(ids.indexOf(trace.failed));
  expect(ids.indexOf(trace.failed)).toBeLessThan(ids.indexOf(trace.ok));
});

test("a load that failed says so, and a save that could not read says that, not the same thing", async ({
  page,
}) => {
  const fail = (route: import("@playwright/test").Route) =>
    route.fulfill({ status: 500, json: { error: { code: "internal", message: "core could not read it" } } });
  await openPanel(page, core);
  await signIn(page, core);
  await page.route("**/v0/management/usage/events?*", fail);
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(
    page.getByRole("heading", { name: "Could not read the requests.", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("Not saved")).toHaveCount(0);
  await expect(page.getByText("Could not read the requests to save.")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Try again", exact: true })).toBeVisible();
  await page.unroute("**/v0/management/usage/events?*");
  await page.getByRole("button", { name: "Try again", exact: true }).click();
  await expect(rows(page).first()).toBeVisible();
  await page.route("**/v0/management/usage/events?*", fail);
  await page.getByRole("button", { name: "Save as spreadsheet", exact: true }).click();
  await expect(page.getByText("Could not read the requests to save. Try again.")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Could not read the requests.", exact: true })).toHaveCount(
    0,
  );
  await expect(rows(page).first()).toBeVisible();
});

test("the Open-account button stays one short line beside a long account name, which its tooltip names in full", async ({
  page,
}) => {
  const long = "alpha-shared-research-workspace-account-with-a-deliberately-very-long-name-0123456789";
  await page.route("**/v0/management/usage/events?*", (route) =>
    route.fulfill({
      json: {
        events: [
          {
            seq: 1,
            id: "trace-long",
            timestamp: new Date().toISOString(),
            endpoint: "/v1/chat/completions",
            stream: false,
            model: "fake-model",
            provider: "test/alpha",
            account: long,
            failed: true,
            status: 500,
            error_code: "upstream",
            latency_ms: 120,
            tried: [{ account: long, provider: "test/alpha", result: "upstream" }],
          },
        ],
        next: 1,
        more: false,
        lost: false,
      },
    }),
  );
  await page.setViewportSize({ width: 1440, height: 900 });
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests`);
  await rows(page).first().getByRole("button", { expanded: false }).click();
  const detail = pane(page);
  const open = detail.getByRole("link", { name: "Open account", exact: true });
  await expect(open).toBeVisible();
  await expect(open).toHaveAttribute("title", `Open ${long}`);
  await expect(detail.locator('[data-part="request-story"]')).toContainText(long);
  const check = await open.evaluate((btn) => {
    const span = btn.querySelector<HTMLElement>(".b-button-text");
    const box = btn.getBoundingClientRect();
    const paneBox = btn.closest('[data-part="detail"]')?.getBoundingClientRect();
    const control = Number.parseFloat(
      getComputedStyle(document.documentElement).getPropertyValue("--px-size-control"),
    );
    const range = document.createRange();
    if (span) range.selectNodeContents(span);
    return {
      overflows: span ? span.scrollWidth > span.clientWidth + 1 : true,
      lines: span ? new Set([...range.getClientRects()].map((r) => Math.round(r.top))).size : 0,
      fitsPane: paneBox ? box.right <= paneBox.right + 1 : false,
      height: box.height,
      control,
    };
  });
  expect(check.overflows).toBe(false);
  expect(check.lines).toBe(1);
  expect(check.fitsPane).toBe(true);
  expect(check.height).toBeGreaterThanOrEqual(check.control - 0.5);
});

test("the Usage chart keeps one bar in the tab order after switching to a shorter range", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/usage`);
  const tabbable = page.locator('[data-part="usage-panel"] .ch-column[tabindex="0"]');
  await page.getByRole("radio", { name: "30 days", exact: true }).check();
  await expect(bars(page)).toHaveCount(30);
  await expect(tabbable).toHaveCount(1);
  await tabbable.focus();
  await page.keyboard.press("End");
  await expect(bars(page).last()).toBeFocused();
  await expect(bars(page).last()).toHaveAttribute("tabindex", "0");
  expect(
    await bars(page)
      .last()
      .evaluate((el) => (el as SVGElement).tabIndex),
  ).toBe(0);

  await page.getByRole("radio", { name: "7 days", exact: true }).check();
  await expect(bars(page)).toHaveCount(7);
  await expect(tabbable).toHaveCount(1);
  await expect(bars(page).last()).toHaveAttribute("tabindex", "0");
  expect(
    await bars(page)
      .last()
      .evaluate((el) => (el as SVGElement).tabIndex),
  ).toBe(0);
  await page.getByRole("radio", { name: "Tool", exact: true }).focus();
  await page.keyboard.press("Tab");
  await expect(bars(page).last()).toBeFocused();
  await page.keyboard.press("ArrowLeft");
  await expect(bars(page).nth(5)).toBeFocused();
});

test("the tool and model stay readable beside a failure on a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  const request = row(page, trace.named ?? "");
  await expect(request).toContainText("Claude Code");
  await expect(row(page, trace.failed ?? "")).toBeVisible();
  const wrap = page.locator(".table-wrap").filter({ has: request });
  await expect.poll(() => wrap.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
  await expect
    .poll(() =>
      request
        .locator(".req-source, .req-model-name")
        .evaluateAll((els) => els.map((el) => el.scrollWidth <= el.clientWidth + 1)),
    )
    .toEqual([true, true]);
  const failed = row(page, trace.failed ?? "");
  await failed.getByRole("button", { expanded: false }).click();
  const detail = pane(page);
  await expect(detail).toBeVisible();
  const close = detail.getByRole("button", { name: "Back to the list" });
  for (const width of [390, 360, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await expect(close).toBeInViewport({ ratio: 1 });
    await expect
      .poll(() => detail.evaluate((el) => el.getBoundingClientRect().right))
      .toBeLessThanOrEqual(width);
  }
  await close.click();
  await expect(detail).toHaveCount(0);
});

test("a narrow Requests list keeps the detour visible and shrinks the account name", async ({ page }) => {
  const long = "alpha-shared-research-workspace-account-with-a-deliberately-very-long-name-0123456789";
  await page.route("**/v0/management/usage/events?*", (route) =>
    route.fulfill({
      json: {
        events: [
          {
            seq: 1,
            id: "trace-backup",
            timestamp: new Date().toISOString(),
            endpoint: "/v1/chat/completions",
            stream: false,
            model: "fake-model",
            provider: "test/alpha",
            account: long,
            why: "backup",
            failed: false,
            status: 200,
            latency_ms: 85,
          },
        ],
        next: 1,
        more: false,
        lost: false,
      },
    }),
  );
  await page.setViewportSize({ width: 550, height: 800 });
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests`);
  const listWidth = await page.locator(".activity-list").evaluate((el) => el.getBoundingClientRect().width);
  expect(listWidth).toBeLessThanOrEqual(520);
  const chip = rows(page).first().locator(".req-detour");
  await expect(chip).toBeVisible();
  await expect(chip).toHaveText("via backup");
  const layout = await rows(page)
    .first()
    .evaluate((tr) => {
      const name = tr.querySelector<HTMLElement>(".req-account-name");
      const chipEl = tr.querySelector<HTMLElement>(".req-detour");
      return {
        nameShrunk: name ? name.scrollWidth > name.clientWidth : false,
        chipFits: chipEl ? chipEl.scrollWidth <= chipEl.clientWidth + 1 : false,
      };
    });
  expect(layout.nameShrunk).toBe(true);
  expect(layout.chipFits).toBe(true);
});

test("Requests can be searched by what a row shows, and the address carries the search", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(row(page, trace.named ?? "")).toBeVisible();
  const all = await rows(page).count();
  expect(all).toBeGreaterThanOrEqual(3);
  const search = page.getByRole("searchbox", { name: "Search requests" });
  await search.fill("server-error");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText("server-error");
  expect(new URL(page.url()).hash).toBe("#/requests?q=server-error");
  await search.fill("claude code");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText("usage-second");
  await search.fill(trace.ok ?? "");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText("usage-account");
  await search.fill("no-such-thing");
  await expect(rows(page)).toHaveCount(0);
  await expect(page.getByRole("main")).toContainText("No loaded request matches “no-such-thing”.");
  await page
    .locator('[data-part="empty"]')
    .getByRole("button", { name: "Clear search", exact: true })
    .click();
  await expect(rows(page)).toHaveCount(all);
  expect(new URL(page.url()).hash).toBe("#/requests");
  await page.goto(`${core.base}/panel/#/requests?q=usage-second`);
  await expect(rows(page)).toHaveCount(1);
  await expect(search).toHaveValue("usage-second");
});

test("Guest access opens only that visit and Usage distinguishes guests with the same name", async ({
  page,
}) => {
  const visits = [];
  for (const count of [1, 2]) {
    const made = await core.mgmt<{ key: { id: string }; value: string }>("POST", "/client-keys", {
      label: "Priya",
      accounts: ["usage-second"],
      ends_at: new Date(Date.now() + 3600000).toISOString(),
    });
    expect(made.status).toBe(201);
    for (let i = 0; i < count; i++) expect((await ask("fake-model", made.body.value)).status).toBe(200);
    visits.push({ id: made.body.key.id, count });
  }
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
  const table = page.locator('[data-part="usage-breakdown"]');
  const names = table.getByRole("button", { name: /Priya/ });
  await expect(names).toHaveCount(2);
  await expect.poll(async () => new Set(await names.allTextContents()).size).toBe(2);

  await goTo(page, "Devices");
  await page.getByRole("button", { name: "Guest access" }).click();
  const dialog = page.getByRole("dialog", { name: "Guest access" });
  for (const { id, count } of visits) {
    const link = dialog.locator(`a[href$="key=${id}"]`);
    await expect(link).toHaveAccessibleName(new RegExp(`See usage for Priya .*${id.slice(0, 6)}`));
    await link.press("Enter");
    await expect(page.locator('[data-part="usage-chip"]')).toContainText(id.slice(0, 6));
    expect(new URL(page.url()).hash).toContain("range=30d");
    await expect(usageTotal(page)).toHaveText(String(count));
    if (count === 1) {
      const ended = await core.mgmt("PATCH", `/client-keys/${id}`, { ends_at: new Date(0).toISOString() });
      expect(ended.status).toBe(200);
    }
    await page.goBack();
    await expect(link).toBeFocused();
    if (count === 1) {
      const history = dialog
        .locator("details")
        .filter({ has: page.getByText("Ended visits", { exact: false }) });
      await expect(history).toContainText("Priya");
      await expect(history).not.toContainText("1970");
      await expect(history.getByRole("button", { name: "End access" })).toHaveCount(0);
      await expect(dialog.getByRole("button", { name: "End access" })).toHaveCount(1);
      await link.press("Enter");
      await expect(usageTotal(page)).toHaveText("1");
      await page.goBack();
      await expect(link).toBeFocused();
    }
  }
});
