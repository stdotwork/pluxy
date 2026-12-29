import { expect, type Locator, type Page, test } from "@playwright/test";
import {
  accountPanel,
  accountRow,
  closeSettings,
  goTo,
  openAccount,
  openPanel,
  openSettings,
  pageTitle,
  signIn,
  useCore,
} from "./support";

const core = useCore();

const midday = Date.UTC(2026, 5, 15, 12, 0, 0);

async function addAccount(id: string, method = "api_key") {
  const r = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    extension: "test/alpha",
    method,
    input: method === "api_key" ? { api_key: "ak-Rm5Tq8Wz3Lc6Vj9", label: id } : {},
  });
  expect(r.status).toBe(202);
  if (method === "browser") {
    const sent = await core.mgmt("POST", `/logins/${r.body.login.id}/input`, {
      input: { redirect_url: "http://localhost/callback?code=ok" },
    });
    expect(sent.status).toBe(204);
  }
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${r.body.login.id}`)).body.login.state,
    )
    .toBe("done");
}

async function noSplitWords(part: Locator) {
  const split = await part.evaluate((root) => {
    const words: string[] = [];
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const node = walker.currentNode;
      for (const match of (node.textContent ?? "").matchAll(/\S+/g)) {
        const range = document.createRange();
        range.setStart(node, match.index);
        range.setEnd(node, match.index + match[0].length);
        if (range.getClientRects().length > 1) words.push(match[0]);
      }
    }
    return words;
  });
  expect(split).toEqual([]);
}

const hero = (page: Page) => page.locator('[data-part="account-opening"]');
const callout = (page: Page) => page.locator('[data-part="account-callout"]');
const more = async (page: Page) => {
  await page.locator('[data-part="account-more"] summary').click();
  const part = page.locator('[data-part="account-more"]');
  await expect(part).toHaveJSProperty("open", true);
  return part;
};

test("an account's page: a model cooling down, the models it serves, a test request and Clear cooldown", async ({
  page,
}) => {
  await addAccount("tools-key");
  const request = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "rate-limited", messages: [{ role: "user", content: "Hi" }] }),
  });
  expect(request.status).toBe(429);
  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, "tools-key");
  const header = page.locator('[data-part="page-header"]');
  await expect(header.getByRole("link", { name: "Back to Accounts", exact: true })).toHaveAttribute(
    "href",
    "#/accounts",
  );
  await expect(header.getByRole("heading", { level: 1 })).toHaveText("tools-key");
  await expect(hero(page).getByText("Ready", { exact: true })).toBeVisible();
  await expect(callout(page)).toContainText("rate-limited is paused until");
  await expect(callout(page)).toContainText("Its other models still work.");
  const tools = await more(page);
  const about = tools.locator(".account-about");
  await expect(about).toContainText("an API key");
  await expect(
    page
      .getByRole("region", { name: "How pluxy uses it" })
      .getByRole("link", { name: /^(First among Alpha accounts|Backup \d+)$/ }),
  ).toHaveAttribute("href", "#/routing");
  await expect(about).toContainText(/Known to tools as\s*acc_[0-9a-f]{8}/);
  const models = tools.locator('[data-part="account-models"]');
  for (const id of ["fake-model", "rate-limited", "server-error"]) await expect(models).toContainText(id);
  await noSplitWords(models);
  await expect(tools).toContainText("Uses one request.");
  await tools.getByRole("button", { name: "Send a test request", exact: true }).click();
  const result = tools.locator('[data-part="account-test-result"]');
  await expect(result).toContainText("Succeeded");
  await expect(result).toContainText("v=0.2.0 pid=");
  await expect(result).toContainText(/[0-9]+ ms/);
  await callout(page).getByRole("button", { name: "Try again now: tools-key", exact: true }).click();
  await expect(callout(page)).toHaveCount(0);
  await expect(hero(page).getByText("Ready", { exact: true })).toBeVisible();
  const r = await core.mgmt<{ accounts: { id: string; cooldowns?: unknown[] }[] }>("GET", "/accounts");
  expect(r.body.accounts.find((a) => a.id === "tools-key")?.cooldowns ?? []).toEqual([]);
  await tools.getByRole("combobox", { name: "Test with", exact: true }).click();
  await page.getByRole("option", { name: "server-error", exact: true }).click();
  await tools.getByRole("button", { name: "Send a test request", exact: true }).click();
  await expect(result).toContainText("Provider error");
  await expect(result).toContainText("the test provider failed this request");
});

test("limits show on an account's row and on its page", async ({ page }) => {
  await addAccount("limits-oauth", "browser");
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const row = accountRow(page, "alpha-1");
  await expect(row.locator('[data-part="account-window"]')).toHaveCount(2);
  await expect(row.locator('[data-part="account-window"]').first()).toContainText(/\d+%/);
  await row.getByRole("link", { name: "alpha-1", exact: true }).click();
  await accountPanel(page).getByRole("link", { name: "All settings", exact: true }).click();
  const limits = page.getByRole("region", { name: "Quota" });
  await expect(limits.locator('[data-part="limits"]')).toHaveAttribute("data-state", "read");
  await expect(limits.getByRole("meter").first()).toHaveAttribute("aria-label", /\d+% left/);
  await expect(limits.getByRole("button", { name: "Refresh", exact: true })).toHaveCount(0);

  await openAccount(page, "limits-oauth");
  const oauth = page.getByRole("region", { name: "Quota" });
  await expect(oauth.locator('[data-part="limits"]')).toHaveAttribute("data-state", "read");
  const refresh = page.getByRole("button", { name: "Refresh", exact: true });
  await expect(refresh).toHaveAttribute("title", /last updated .*\d{1,2}:\d\d/);
  const read = page.waitForRequest(
    (r) => r.method() === "GET" && new URL(r.url()).pathname.endsWith("/accounts/limits-oauth/quota"),
  );
  await refresh.click();
  await read;
  await expect(oauth.locator('[data-part="limits"]')).toHaveAttribute("data-state", "read");
});

test("an account from the settings file leads to it; a signed-in one renews and signs in again", async ({
  page,
}) => {
  await addAccount("tools-oauth", "browser");
  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, "alpha-1");
  await expect(hero(page)).toContainText("Set in pluxy's settings file");
  const alpha = await more(page);
  await expect(alpha.getByRole("link", { name: "Open the settings file" })).toHaveAttribute(
    "href",
    "#/settings/config-file?account=alpha-1",
  );
  await expect(alpha.getByRole("button", { name: "Edit settings", exact: true })).toBeEnabled();
  for (const label of ["Rename", "Remove…", "Renew sign-in now", "Sign in again"])
    await expect(page.getByRole("button", { name: label, exact: true })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Turn off", exact: true })).toBeVisible();
  await expect(alpha.locator('[data-part="account-models"]')).toContainText("alpha-model");

  await openAccount(page, "tools-oauth");
  const tools = await more(page);
  await tools.getByRole("button", { name: "Renew sign-in now", exact: true }).click();
  await expect(tools.getByRole("status")).toContainText("Signed in again.");
  await expect(page.getByRole("link", { name: /^Sign in again/ })).toHaveCount(0);
  await page.route("**/v0/management/accounts", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    for (const account of body.accounts) if (account.id === "tools-oauth") account.state = "reauth_required";
    await route.fulfill({ response, json: body });
  });
  await page.reload();
  await expect(hero(page).getByText("Needs sign-in", { exact: true })).toBeVisible();
  await expect(callout(page)).toContainText("Alpha ended its sign-in.");
  await expect(page.getByRole("link", { name: /^Sign in again/ })).toHaveCount(1);
  await expect(page.getByRole("button", { name: /^Sign in again/ })).toHaveCount(0);
  await callout(page).getByRole("link", { name: "Sign in again: Test account", exact: true }).click();
  await expect(page).toHaveURL(/#\/accounts\/tools-oauth\/sign-in$/);
  await expect(pageTitle(page)).toHaveText("Test account");
  const signInPart = page.locator('[data-part="account-sign-in"]');
  await expect(signInPart.getByRole("button", { name: "Start: Test API key", exact: true })).toHaveCount(0);
  await signInPart.getByRole("button", { name: "Start: Test browser", exact: true }).click();
  await signInPart.getByLabel("Address the browser ended on").fill("http://localhost/callback?code=ok");
  await signInPart.getByRole("button", { name: "Continue", exact: true }).click();
  await expect(page.getByRole("main").getByText("Signed in again.", { exact: true })).toBeVisible();
  await expect(page).toHaveURL(/#\/accounts\/tools-oauth$/);
});

test("Open the settings file opens the Settings file tab with the account's ID selected", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, "alpha-2");
  await (await more(page)).getByRole("link", { name: "Open the settings file" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Config file" })).toBeVisible();
  await expect(page).toHaveURL(/#\/settings\/config-file\?account=alpha-2$/);
  const editor = page.getByRole("textbox", { name: "Settings file", exact: true });
  await expect(editor).not.toHaveValue("");
  const value = await editor.inputValue();
  const start = value.indexOf('"alpha-2"') + 1;
  expect(start).toBeGreaterThan(0);
  const cursor = () =>
    editor.evaluate((e: HTMLTextAreaElement) => ({
      start: e.selectionStart,
      end: e.selectionEnd,
    }));
  await expect.poll(cursor).toMatchObject({ start, end: start + "alpha-2".length });
  await expect(editor).toBeFocused();
  const shown = await editor.evaluate((e: HTMLTextAreaElement) => {
    const style = getComputedStyle(e);
    const line = Number.parseFloat(style.lineHeight);
    const before = e.value.slice(0, e.selectionStart);
    const row = before.split("\n").length - 1;
    const ctx = document.createElement("canvas").getContext("2d");
    if (!ctx) throw new Error("no canvas");
    ctx.font = style.font;
    const left = ctx.measureText(before.slice(before.lastIndexOf("\n") + 1)).width;
    const width = ctx.measureText(e.value.slice(e.selectionStart, e.selectionEnd)).width;
    return {
      top: row * line - e.scrollTop,
      bottom: (row + 1) * line - e.scrollTop,
      left: left - e.scrollLeft,
      right: left + width - e.scrollLeft,
      height: e.clientHeight - Number.parseFloat(style.paddingTop) - Number.parseFloat(style.paddingBottom),
      width: e.clientWidth - Number.parseFloat(style.paddingLeft) - Number.parseFloat(style.paddingRight),
    };
  });
  expect(shown.top).toBeGreaterThanOrEqual(0);
  expect(shown.bottom).toBeLessThanOrEqual(shown.height);
  expect(shown.left).toBeGreaterThanOrEqual(0);
  expect(shown.right).toBeLessThanOrEqual(shown.width);
  await expect(page.getByText(/No entry matches/)).toHaveCount(0);
});

test("Open the settings file still opens Source when the file does not hold the account's ID", async ({
  page,
}) => {
  await page.route("**/v0/management/config", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.content = body.content.replaceAll("alpha-2", "renamed");
    await route.fulfill({ response, json: body });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, "alpha-2");
  await (await more(page)).getByRole("link", { name: "Open the settings file" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Config file" })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Settings file", exact: true })).not.toHaveValue("");
  await expect(
    page.getByText("No entry matches this account. Look for it by its AI service's name.", { exact: true }),
  ).toBeVisible();
});

test("an address of an account pluxy does not have says so and leads back", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/accounts/acc_00000000`);
  await expect(page.getByText("This account is not in pluxy.")).toBeVisible();
  await page.getByRole("link", { name: "Back to accounts", exact: true }).click();
  await expect(page).toHaveURL(/#\/accounts$/);
});

test.describe("with the clock fixed at midday", () => {
  test.use({ timezoneId: "UTC" });

  test("the account page shows mark, plan pill, full-width limits with reset times, and fits narrow windows", async ({
    page,
  }) => {
    await page.clock.setFixedTime(midday);
    const now = midday;
    const quota = {
      fetched_at: new Date(now).toISOString(),
      quota: {
        plan: "Ultra",
        plan_tier: "200",
        limits: [
          {
            id: "5h",
            window_seconds: 5 * 3600,
            resets_at: Math.floor((now + 2 * 3600_000) / 1000),
            used_percent: 82,
          },
          {
            id: "wk",
            window_seconds: 7 * 86400,
            resets_at: Math.floor((now + 3 * 86_400_000) / 1000),
            used_percent: 18,
          },
          { id: "credits", label: "API credit", remaining: 42.1, unit: "usd" },
        ],
      },
    };
    await page.route("**/v0/management/accounts", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const reply = await route.fetch();
      const body = (await reply.json()) as { accounts: Record<string, unknown>[] };
      for (const a of body.accounts) if (a.id === "alpha-1") a.quota = quota;
      await route.fulfill({ response: reply, json: body });
    });
    await page.route("**/v0/management/accounts/alpha-1/quota*", (route) => route.fulfill({ json: quota }));
    await openPanel(page, core);
    await signIn(page, core);
    await openAccount(page, "alpha-1");

    const header = hero(page);
    await expect(header.locator('[data-part="provider-mark"]')).toBeVisible();
    const pill = header.locator('[data-part="plan-pill"]');
    const about = "Ultra: a subscription of about US$200 a month";
    await expect(pill.locator('[aria-hidden="true"]')).toHaveText("Ultra");
    await expect(pill.locator(".sr-only")).toHaveText(about);
    await expect(pill).toHaveAttribute("title", about);
    await expect(pill).toHaveAttribute("data-tier", "200");

    const limits = page.getByRole("region", { name: "Quota" });
    await expect(limits.getByRole("meter", { name: "5-hour limit: 18% left", exact: true })).toHaveCount(1);
    await expect(limits.getByRole("meter", { name: "Weekly limit: 82% left", exact: true })).toHaveCount(1);
    await expect(limits.getByRole("meter", { name: "5-hour limit: 18% left", exact: true })).toHaveAttribute(
      "aria-valuetext",
      /Resets in 2h, \d{1,2}:\d\d(?:\s?[AP]M)?/,
    );
    await expect(limits).not.toContainText(/at this pace|runs out (at|in|within) /i);
    await expect(limits).toContainText("$42.10 left");

    for (const width of [1440, 820, 560]) {
      await page.setViewportSize({ width, height: 900 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
    }
  });
});

test("Settings opened over an account's page asks core nothing about an account called after the section", async ({
  page,
}) => {
  await addAccount("behind-settings");
  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, "behind-settings");
  await expect(page.locator('[data-part="page-header"]').getByRole("heading", { level: 1 })).toHaveText(
    "behind-settings",
  );
  const asked: string[] = [];
  page.on("request", (r) => asked.push(new URL(r.url()).pathname + new URL(r.url()).search));
  await openSettings(page, "Config file");
  await page.waitForTimeout(1500);
  expect(asked.filter((url) => /config-file/.test(url))).toEqual([]);
});

test.describe("Account usage in India", () => {
  test.use({ timezoneId: "Asia/Kolkata" });
  test("the computer lists keep the selected row on Back and show only this account's usage", async ({
    page,
  }) => {
    const account = "daily";
    await addAccount(account);
    const seen = new Date(Date.now() - 60_000).toISOString();
    const devices = ["Desk", "Server", "Guest", "Spare", "Laptop", "Studio"].map((name, i) => ({
      id: String(i + 1).repeat(32),
      name,
      online: name !== "Studio",
      last_seen: seen,
      linked_at: seen,
      match: "one-two-three",
    }));
    await page.route("**/v0/management/devices", async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), devices } });
    });
    const first = await page.evaluate(() => {
      const today = new Date();
      today.setDate(today.getDate() - 6);
      return today.setHours(0, 0, 0, 0);
    });
    const events = [6, 6, 6, 0, 0, 1, 2, 7, 6, 6].map((device, i) => ({
      timestamp: i === 0 ? new Date(first).toISOString() : i === 9 ? new Date(first - 1).toISOString() : seen,
      id: `daily-${i}`,
      model: "alpha-model",
      provider: "test/alpha",
      account: i === 8 ? "alpha-2" : account,
      device: device ? String(device).repeat(32) : "",
      device_name: device === 7 ? "Retired" : "Old name",
      status: 200,
      tokens: device === 7 ? {} : { total_tokens: 21 },
    }));
    const added = await core.mgmt("POST", "/usage/import", { events });
    expect(added.body).toMatchObject({ imported: events.length });
    await page.setViewportSize({ width: 320, height: 800 });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    await accountRow(page, account).locator("a.al-name").click();
    const sharing = page.getByRole("region", { name: "Linked computers" });
    const show = sharing.getByRole("button", { name: "Show all 6 computers" });
    await show.press("Enter");
    await expect(sharing.getByRole("link", { name: /Laptop/ })).toBeFocused();
    await page.keyboard.press("Tab");
    const studio = sharing.getByRole("link", { name: /Studio/ });
    await expect(studio).toBeFocused();
    await studio.press("Enter");
    await expect(page.getByLabel("Details: Studio")).toBeVisible();
    await page.goBack();
    await expect(studio).toBeFocused();

    const usage = page.getByRole("region", { name: "Requests by computer" });
    const links = usage.getByRole("link");
    await expect(links).toHaveCount(4);
    await expect(links.first()).toHaveAccessibleName(/Studio.*Offline.*3 requests.*63 tokens/);
    await expect(usage).toContainText(/offline computers/i);
    await expect(links.nth(1)).toHaveAccessibleName(/This computer.*2 requests.*42 tokens/);
    const expand = usage.getByRole("button", { name: /Show all 5/ });
    await expect(expand).toHaveText("Show all 5 computers with requests");
    await expand.press("Enter");
    await expect(links.last()).toBeFocused();
    await expect(usage).toContainText("Retired");
    await expect(usage).toContainText("No longer linked");
    await expect(usage.getByRole("link", { name: /Retired/ })).not.toContainText("0 tokens");
    await expect(usage).not.toContainText("Guest");
    await links.first().click();
    const total = page.locator('.usage-tile[data-metric="requests"] .usage-tile-value');
    await expect(total).toHaveText("3");
    await expect(page.getByRole("button", { name: /Computer is Studio/ })).toBeVisible();
    await expect(page.getByRole("button", { name: /Account is daily/ })).toBeVisible();
    await page.goBack();
    await expect(links).toHaveCount(5);
    await usage.getByRole("link", { name: /Retired/ }).click();
    await expect(total).toHaveText("1");
    await expect(page.getByRole("button", { name: /Computer is Retired/ })).toBeVisible();
    await page.goBack();
    await expect(usage.getByRole("link", { name: /Retired/ })).toBeFocused();
    await accountPanel(page).getByRole("link", { name: "See its usage" }).press("Enter");
    await expect(total).toHaveText("8");
    await page.goBack();
    await expect(links).toHaveCount(5);
    await expect(usage.getByRole("link", { name: /Retired/ })).not.toBeFocused();
    await accountPanel(page).getByRole("link", { name: "All settings" }).click();
    await expect(links.first()).toHaveAccessibleName(/Studio.*3 requests/);
    await expect(links).toHaveCount(4);
    await links.nth(1).click();
    await expect(total).toHaveText("2");
    await expect(page.getByRole("button", { name: /Computer is This computer/ })).toBeVisible();

    const more = events.slice(5, 8).flatMap((event) => [
      { ...event, id: `${event.id}-a` },
      { ...event, id: `${event.id}-b` },
    ]);
    const imported = await core.mgmt("POST", "/usage/import", { events: more });
    expect(imported.body).toMatchObject({ imported: more.length });
    await page.goBack();
    await expect(links).toHaveCount(5);
    await expect(links.last()).toHaveAccessibleName(/This computer.*2 requests/);
    await expect(links.last()).toBeFocused();
    await expect(links.last()).toBeInViewport();
    await goTo(page, "General");
    await page.getByRole("switch", { name: "Hide names" }).check();
    await closeSettings(page);
    await expect(links.first()).toHaveAccessibleName(/\*\*\*.*3 requests/);
    await expect(usage).not.toContainText(/Studio|Retired|Old name/);
  });
});
