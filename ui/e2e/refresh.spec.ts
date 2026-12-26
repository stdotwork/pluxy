import { expect, type Page, test } from "@playwright/test";
import { accountRow, goTo, mainLink, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

const refresh = (page: Page) => page.getByRole("button", { name: "Refresh", exact: true });
const said = (page: Page) => page.locator('[data-part="page-refresh"]:not([inert] *) [role="status"]');
const newest = (page: Page) => page.locator("[data-seq]").first();
const notice = (page: Page) => page.locator('[data-part="refresh-notice"]:not([inert] *)');
const requestRows = (page: Page) => page.locator(".req-row");

async function openNewest(page: Page) {
  const top = requestRows(page).first();
  await expect(top).toBeVisible();
  if ((await top.getAttribute("data-part")) === "request-run") await top.locator(".req-open").click();
  await newest(page).locator(".req-open").click();
}

async function chat() {
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "fake-model", messages: [{ role: "user", content: "hi" }] }),
  });
  expect(r.status).toBe(200);
  await r.arrayBuffer();
}

const VIEWS = [
  { name: "a wide window", size: { width: 1280, height: 800 }, least: 28 },
  { name: "a phone", size: { width: 390, height: 844 }, least: 44 },
];

for (const { name, size, least } of VIEWS) {
  test(`Refresh is in one place on every page of ${name}`, async ({ page }) => {
    await page.setViewportSize(size);
    await openPanel(page, core);
    await signIn(page, core);
    const places = new Set<string>();
    for (const where of ["Overview", "Accounts", "Devices", "Usage", "Requests", "Tools", "Extensions"]) {
      await goTo(page, where);
      await expect(refresh(page)).toHaveCount(1);
      await expect(refresh(page)).toBeInViewport({ ratio: 1 });
      const box = await refresh(page).boundingBox();
      expect(Math.min(box?.width ?? 0, box?.height ?? 0)).toBeGreaterThanOrEqual(least);
      places.add(`${box?.x},${box?.y}`);
    }
    expect([...places]).toHaveLength(1);
    for (const where of ["Order & fallbacks", "Models", "Logs", "About", "Config file"]) {
      await goTo(page, where);
      await expect(refresh(page)).toHaveCount(1);
      await expect(refresh(page)).toBeInViewport({ ratio: 1 });
    }
    await goTo(page, "Appearance");
    await expect(settingsModal(page)).toBeVisible();
    await expect(refresh(page)).toHaveCount(0);
  });
}

const nextFrameDrawn = (page: Page) =>
  page.evaluate(
    () => new Promise((drawn) => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(drawn)))),
  );

test("Refresh on Requests shows the new request and keeps the open one open", async ({ page }) => {
  await chat();
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  const before = await newest(page).getAttribute("data-seq");
  await newest(page).locator(".req-open").click();
  await expect(page.locator('[data-part="detail"]')).toBeVisible();
  await chat();
  await expect(async () => {
    await refresh(page).click();
    await expect(newest(page)).not.toHaveAttribute("data-seq", before ?? "", { timeout: 1000 });
  }).toPass();
  await expect(page.locator('[data-part="detail"]')).toBeVisible();
  await expect(refresh(page)).toBeFocused();
  await expect(said(page)).toHaveText("Page refreshed");
});

test("R refreshes the page shown, not while typing, and not as part of G then R", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await expect(
    requestRows(page).or(page.locator('[data-part="state-pane"]:not([data-kind="loading"])')).first(),
  ).toBeVisible();
  let reads = 0;
  await page.route(/\/v0\/management\/usage\/events/, (route) => {
    reads++;
    return route.continue();
  });
  const find = page.getByLabel("Search requests");
  await find.fill("");
  await find.press("r");
  await expect(find).toHaveValue("r");
  expect(reads).toBe(0);
  await find.blur();
  await page.keyboard.press("r");
  await expect(said(page)).toHaveText("Page refreshed");
  expect(reads).toBe(1);
  await expect(find).toHaveValue("r");
  await goTo(page, "Overview");
  await page.keyboard.press("g");
  await page.keyboard.press("r");
  await expect(page).toHaveURL(/#\/requests/);
  await goTo(page, "About");
  const status = page.waitForRequest((r) => new URL(r.url()).pathname === "/v0/management/status");
  await page.keyboard.press("r");
  await status;
});

test("G then D opens Devices, also when the extensions' pages arrive between the two", async ({ page }) => {
  let arrive = () => {};
  const held = new Promise<void>((resolve) => {
    arrive = resolve;
  });
  await page.route(/\/v0\/management\/ui$/, async (route) => {
    const response = await route.fetch();
    await held;
    await route.fulfill({ response });
  });
  const asked = page.waitForRequest(/\/v0\/management\/ui$/);
  await openPanel(page, core);
  await signIn(page, core);
  await asked;
  const fromExtension = page.getByRole("link", { name: "Alpha usage", exact: true });
  await expect(fromExtension).toHaveCount(0);
  await page.keyboard.press("g");
  arrive();
  await fromExtension.waitFor();
  await nextFrameDrawn(page);
  await page.keyboard.press("d");
  await expect(page).toHaveURL(/#\/devices$/);
});

test("opening and closing Settings with the mouse drops a waiting G", async ({ page }) => {
  await page.addInitScript(() => {
    performance.now = () => 0;
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
  await page.keyboard.press("g");
  await (await mainLink(page, "Settings")).click();
  await expect(settingsModal(page)).toBeVisible();
  await settingsModal(page).getByRole("button", { name: "Close settings", exact: true }).click();
  await expect(settingsModal(page)).toHaveCount(0);
  await nextFrameDrawn(page);
  expect(await page.evaluate(() => document.activeElement?.matches("input, textarea, select"))).toBe(false);
  await page.keyboard.press("d");
  expect(await page.evaluate(() => location.hash)).toBe("#/usage");
  await page.keyboard.press("g");
  await page.keyboard.press("d");
  await expect(page).toHaveURL(/#\/devices$/);
});

test("a Refresh that fails says so in the header and leaves the page as it was", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const rows = page.locator('[data-part="account-row"]');
  await expect(rows.first()).toBeVisible();
  const shown = await rows.count();
  const refuse = /\/v0\/management\/(?!events)/;
  await page.route(refuse, (route) =>
    route.fulfill({ status: 500, json: { error: { code: "internal", message: "down" } } }),
  );
  await refresh(page).click();
  await expect(notice(page)).toContainText(/^Could not refresh .*accounts/);
  await expect(notice(page)).toBeInViewport({ ratio: 1 });
  await expect(said(page)).toHaveText(/^Could not refresh .*accounts/);
  await expect(page.getByText("Could not refresh. Showing")).toHaveCount(0);
  await expect(rows).toHaveCount(shown);
  await page.unroute(refuse);
  await notice(page).getByRole("button", { name: "Try again" }).click();
  await expect(said(page)).toHaveText("Page refreshed");
  await expect(notice(page)).toHaveCount(0);
  await expect(refresh(page)).toBeFocused();
});

test("Requests says it is live, also when nothing happens for a while", async ({ page }) => {
  await chat();
  await page.clock.install();
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await expect(requestRows(page).first()).toBeVisible();
  const state = page.locator('[data-part="refresh-state"]');
  await expect(state).toHaveText("Live");
  await page.clock.runFor(5 * 60_000);
  await expect(state).toHaveText("Live");
});

test("Refresh reads every account, also those the search hides, in a list longer than a page reads by itself", async ({
  page,
}) => {
  const count = 40;
  let used = 10;
  let broken: string | undefined;
  const asked = new Set<string>();
  await page.route(/\/v0\/management\/accounts$/, async (route) => {
    const reply = await route.fetch();
    const { accounts } = await reply.json();
    const { quota: _, no_quota: __, ...one } = accounts[0];
    const many = Array.from({ length: count }, (_, i) => ({ ...one, id: `many-${i}`, label: `Many ${i}` }));
    await route.fulfill({ response: reply, json: { accounts: many } });
  });
  await page.route(/\/accounts\/many-\d+\/quota/, (route) => {
    const id = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    asked.add(id);
    if (id === broken)
      return route.fulfill({ status: 500, json: { error: { code: "internal", message: "down" } } });
    const limits = [{ id: "five", window_seconds: 18_000, used_percent: used }];
    return route.fulfill({ json: { quota: { limits }, fetched_at: new Date().toISOString() } });
  });
  const left = (id: number) =>
    accountRow(page, `many-${id}`).locator(
      '[data-part="meter"] [aria-label], [data-part="meter"][aria-label]',
    );
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const rows = page.locator('[data-part="account-row"]');
  await expect(rows).toHaveCount(count);
  await expect(left(0).first()).toHaveAttribute("aria-label", /90% left/);
  const search = page.getByRole("searchbox", { name: "Find an account" });
  await search.fill("Many 39");
  await expect(rows).toHaveCount(1);

  asked.clear();
  used = 60;
  await refresh(page).click();
  await expect(said(page)).toHaveText("Page refreshed");
  expect(asked.size).toBe(count);
  await expect(search).toHaveValue("Many 39");
  await expect(rows).toHaveCount(1);
  await expect(left(39).first()).toHaveAttribute("aria-label", /40% left/);

  broken = "many-30";
  used = 70;
  await refresh(page).click();
  await expect(notice(page)).toContainText("Could not refresh quota for Many 30.");
  await search.fill("");
  await expect(rows).toHaveCount(count);
  await expect(left(0).first()).toHaveAttribute("aria-label", /30% left/);
  await expect(left(30).first()).toHaveAttribute("aria-label", /40% left/);

  broken = undefined;
  await search.blur();
  await page.keyboard.press("r");
  await expect(said(page)).toHaveText("Page refreshed");
  await expect(left(30).first()).toHaveAttribute("aria-label", /30% left/);
});

test("Cancel keeps the edits in the config file, however Refresh was asked for", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Config file");
  const editor = page.getByRole("textbox", { name: "Settings file", exact: true });
  await expect(editor).not.toHaveValue("");
  const original = await editor.inputValue();
  const edited = `${original}\n\n`;
  await editor.fill(edited);
  let reads = 0;
  await page.route(/\/v0\/management\/config$/, (route) => {
    reads++;
    return route.continue();
  });
  const question = page.getByRole("dialog", {
    name: "Discard your edits and refresh the file?",
    exact: true,
  });
  const ways = [
    () => refresh(page).click(),
    async () => {
      await refresh(page).focus();
      await page.keyboard.press("r");
    },
    async () => {
      await refresh(page).focus();
      await page.keyboard.press("Enter");
    },
    async () => {
      await page.keyboard.press("ControlOrMeta+k");
      await page.getByRole("combobox", { name: "Search pluxy" }).fill("refresh this page");
      await page.keyboard.press("Enter");
    },
  ];
  for (const ask of ways) {
    await ask();
    await expect(question).toBeVisible();
    await question.getByRole("button", { name: "Cancel", exact: true }).click();
    await expect(question).toHaveCount(0);
    await expect(editor).toHaveValue(edited);
  }
  await refresh(page).click();
  await expect(question).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(question).toHaveCount(0);
  await expect(editor).toHaveValue(edited);
  expect(reads).toBe(0);
  await refresh(page).click();
  await question.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(editor).toHaveValue(original);
  await expect(said(page)).toHaveText("Page refreshed");
  expect(reads).toBe(1);
});

test("the open request and the list survive a Refresh that fails, and the next one clears the warning", async ({
  page,
}) => {
  await chat();
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await openNewest(page);
  const detail = page.locator('[data-part="detail"]');
  await expect(detail).toBeVisible();
  const words = await detail.textContent();
  const events = /\/v0\/management\/usage\/events/;
  await page.route(events, (route) =>
    route.fulfill({ status: 500, json: { error: { code: "internal", message: "down" } } }),
  );
  await refresh(page).click();
  await expect(notice(page)).toContainText("Could not refresh requests");
  await expect(detail).toBeVisible();
  expect(await detail.textContent()).toBe(words);
  await page.unroute(events);
  await refresh(page).click();
  await expect(said(page)).toHaveText("Page refreshed");
  await expect(notice(page)).toHaveCount(0);
  await expect(detail).toBeVisible();
});

test("without events, the requests are read again by themselves after a Refresh that failed", async ({
  page,
}) => {
  await chat();
  await page.clock.install();
  await page.route(/\/v0\/management\/events/, (route) => route.abort());
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await expect(requestRows(page).first()).toBeVisible();
  const events = /\/v0\/management\/usage\/events/;
  await page.route(events, (route) =>
    route.fulfill({ status: 500, json: { error: { code: "internal", message: "down" } } }),
  );
  await refresh(page).click();
  const warning = page.getByText("Could not refresh");
  await expect(notice(page)).toBeVisible();
  await page.unroute(events);
  await page.clock.runFor(20_000);
  await expect(warning).toHaveCount(0);
});
