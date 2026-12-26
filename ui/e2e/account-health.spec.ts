import { expect, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import { accountPanel, accountRow, goTo, openAccount, openPanel, signIn, useCore } from "./support";

const core = useCore();

async function addAccount(id: string) {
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
}

const refuseThreeTimes = async (id: string) => {
  for (let i = 0; i < 3; i++) {
    const refused = await fetch(`${core.base}/v1/chat/completions`, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${core.clientKey}`,
        "Content-Type": "application/json",
        "X-Pluxy-Account": id,
      },
      body: JSON.stringify({ model: "account-closed", messages: [{ role: "user", content: "hi" }] }),
    });
    expect(refused.status).toBe(403);
    await refused.text();
  }
};

const health = async (id: string) =>
  (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts.find((a) => a.id === id)
    ?.health?.state;

test("an account its provider closed shows Closed with its reason, and Turn back on brings it back", async ({
  page,
}) => {
  await addAccount("shut-out-1");
  await refuseThreeTimes("shut-out-1");
  expect(await health("shut-out-1")).toBe("banned");

  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const row = accountRow(page, "shut-out-1");
  await expect(row).toHaveAttribute("data-status", "closed");
  await expect(row).toHaveAttribute("data-group", "needs");
  await expect(row.locator('[data-part="state-chip"]')).toHaveText("Closed by provider");
  await expect(row).toContainText("Local closed or suspended it. It was refused 3 times in a row.");
  const needsFact = page.locator('[data-part="account-fact"][data-show="needs"]');
  await expect(needsFact).toContainText("Needs you");
  await expect(needsFact.locator(".accounts-fact-n")).toHaveText("1");
  const turnOn = row.getByRole("button", { name: "Turn back on: shut-out-1", exact: true });
  await expect(turnOn).toHaveAttribute("data-variant", "secondary");
  await turnOn.click();
  await expect(accountRow(page, "shut-out-1")).toHaveAttribute("data-status", "serving");
  await expect(accountRow(page, "shut-out-1")).toHaveAttribute("data-group", "serving");
  expect(await health("shut-out-1")).toBe("ok");

  await refuseThreeTimes("shut-out-1");
  await goTo(page, "Overview");
  const homeNeeds = page.getByRole("region", { name: "Needs you", exact: true });
  const entry = homeNeeds
    .getByRole("listitem")
    .filter({ has: page.getByRole("link", { name: "shut-out-1", exact: true }) });
  await expect(entry).toBeVisible();
  await expect(entry.getByRole("button", { name: "Turn back on: shut-out-1", exact: true })).toBeVisible();
});

test("a closed account set in the settings file can be turned on from its row, its page and Select", async ({
  page,
}) => {
  const enabled: unknown[] = [];
  page.on("request", (r) => {
    if (r.method() === "PATCH" && r.url().endsWith("/v0/management/accounts/local-1"))
      enabled.push(r.postDataJSON());
  });
  let banned = true;
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET" || !banned) return route.fallback();
    const reply = await route.fetch();
    const body = (await reply.json()) as { accounts: Account[] };
    const accounts = body.accounts.map((a) =>
      a.id === "local-1" ? { ...a, health: { state: "banned", why: "the provider closed this account" } } : a,
    );
    await route.fulfill({ response: reply, json: { ...body, accounts } });
  });
  page.on("response", (r) => {
    if (r.request().method() === "PATCH" && r.url().endsWith("/v0/management/accounts/local-1") && r.ok())
      banned = false;
  });
  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, "local-1");
  const main = page.getByRole("main");
  await expect(main).toContainText("Local closed or suspended it.");
  await expect(main).toContainText("Set in pluxy's settings file");
  await expect(main.getByRole("button", { name: /^(Turn off|Rename|Edit settings|Remove…)$/ })).toHaveCount(
    0,
  );
  await expect(main.locator('[data-part="account-opening"]')).toContainText("Closed");
  await main.getByRole("button", { name: "Turn back on: local-1", exact: true }).click();
  await expect(main.locator('[data-part="account-opening"]')).toContainText("Serving");
  await expect(main.locator('[data-part="account-callout"]')).toHaveCount(0);
  expect(enabled).toEqual([{ disabled: false }]);

  banned = true;
  await goTo(page, "Accounts");
  await expect(accountRow(page, "local-1")).toHaveAttribute("data-status", "closed");
  await page.getByRole("button", { name: "Select", exact: true }).click();
  await page.getByRole("checkbox", { name: "Select local-1", exact: true }).check();
  await page.getByRole("toolbar").getByRole("button", { name: "Turn on", exact: true }).click();
  await expect(page.getByRole("toolbar")).toContainText("1 selected");
  await page.getByRole("button", { name: "Done", exact: true }).click();
  await expect(accountRow(page, "local-1")).toHaveAttribute("data-status", "serving");
  expect(enabled).toEqual([{ disabled: false }, { disabled: false }]);
});

test("an account whose saved sign-in cannot be read says what to do and offers only its removal", async ({
  page,
}) => {
  const why = "/home/a/pluxy/state/accounts/lost-1.json: unexpected end of JSON input";
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const reply = await route.fetch();
    const body = (await reply.json()) as { accounts: Account[] };
    const broken = {
      id: "lost-1",
      public_id: "acc_00000001",
      source: "login",
      health: { state: "broken", why },
    };
    await route.fulfill({ response: reply, json: { ...body, accounts: [...body.accounts, broken] } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const row = accountRow(page, "lost-1");
  await expect(row).toHaveAttribute("data-status", "unreadable");
  await expect(row).toHaveAttribute("data-group", "needs");
  await expect(row.locator('[data-part="state-chip"]')).toHaveText("Cannot be read");
  await row.getByRole("link", { name: "See what to do: lost-1" }).click();
  const main = page.getByRole("main");
  await expect(main).toContainText("pluxy can't read its saved sign-in. Remove it and add it again.");
  await expect(main).toContainText(
    "Remove it and add it again. If you have a copy of its file, put it back and restart pluxy instead.",
  );
  await main.getByText("Details", { exact: true }).click();
  await expect(main).toContainText(why);
  await expect(main.getByRole("button", { name: "Remove…", exact: true })).toBeVisible();
  await expect(main.getByRole("button", { name: /^(Turn on|Turn off|Rename|Edit settings)$/ })).toHaveCount(
    0,
  );
  await expect(main.getByRole("region", { name: "Quota" })).toHaveCount(0);
});

test("All accounts fits a narrow window without scrolling sideways", async ({ page }) => {
  await page.setViewportSize({ width: 640, height: 480 });
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/accounts`);
  await expect(page.locator('[data-part="account-row"]').first()).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
  await page.getByRole("link", { name: "local-1", exact: true }).click();
  const settings = accountPanel(page).getByRole("link", { name: "All settings", exact: true });
  await expect(settings).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
  await settings.click();
  await expect(page.getByRole("region", { name: "How pluxy uses it" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
});

test("a paused model is named whole on its account's row and card, on a phone too, and healthy accounts say nothing", async ({
  page,
}) => {
  await addAccount("one-paused");
  const limited = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${core.clientKey}`,
      "Content-Type": "application/json",
      "X-Pluxy-Account": "one-paused",
    },
    body: JSON.stringify({ model: "rate-limited", messages: [{ role: "user", content: "hi" }] }),
  });
  expect(limited.status).toBe(429);
  await limited.text();

  const reason = page.getByText(/^rate-limited is paused until .+\. Its other models still work\.$/);
  const saysItWhole = async () => {
    await expect(reason).toHaveCount(1);
    await expect(reason).toBeVisible();
    expect(await reason.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
  };

  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await expect(accountRow(page, "one-paused")).toHaveAttribute("data-status", "serving");
  await expect(accountRow(page, "one-paused").getByText(/is paused until/)).toHaveCount(1);
  await expect(accountRow(page, "local-1").locator(".al-sentence")).toHaveCount(0);
  for (const width of [1280, 800, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await saysItWhole();
  }

  await core.mgmt("PATCH", "/appearance", { layout: { list: "cards" } });
  try {
    await page.reload();
    await expect(page.locator('[data-part="account-card"]').first()).toBeVisible();
    for (const width of [390, 1280]) {
      await page.setViewportSize({ width, height: 844 });
      await saysItWhole();
    }
  } finally {
    await core.mgmt("PATCH", "/appearance", { layout: { list: "table" } });
  }
});
