import { randomUUID } from "node:crypto";
import { expect, type Page, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import { accountRow, closeSettings, goTo, openFold, openPanel, pageTitle, signIn, useCore } from "./support";

const core = useCore();

const AMP = "$&abcdefghijk-project-77";
const AT = "@x";
const EMAIL = "alice.smith@example.com";
const EMAIL_ID = "alice_smith_example_com";
const IMPORTED = "bob.jones+work@example.com";
const IMPORTED_ID = "claude-bob.jones-work-example.com";
const IMPORTED_MASKED = "bo***@e***.com";
const TWINS = ["aaaa_example_com", "aabb_example_com"];
const TWIN_MASKED = "a***@e***.com";
const AMP_MASKED = "$&***77";
const AT_MASKED = "***";
const EMAIL_MASKED = "al***@e***.com";
const RAW = ["abcdefghijk", "alice.smith", "alice_smith", "bob.jones", "example.com", AT];

const keyCanary = `privacy-key-${randomUUID()}`;
let trace = "";

async function addAccount(id: string, label: string, priority?: number) {
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    priority,
    extension: "test/local",
    method: "api_key",
    input: { api_key: keyCanary, label },
  });
  expect(started.status).toBe(202);
  await expect
    .poll(async () => {
      const r = await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`);
      return r.body.login.state;
    })
    .toBe("done");
}

test.beforeAll(async () => {
  expect((await core.mgmt("PATCH", "/settings", { logs: { to_file: true } })).status).toBe(200);
  await addAccount("privacy-amp", AMP);
  await addAccount("privacy-at", AT);
  await addAccount(EMAIL_ID, EMAIL);
  expect((await core.mgmt("PATCH", `/accounts/${EMAIL_ID}`, { headers: { "X-User": EMAIL } })).status).toBe(
    200,
  );
  await addAccount(IMPORTED_ID, IMPORTED);
  for (const id of TWINS) await addAccount(id, id.replace("_example_com", "@example.com"), 900);
  const accounts = (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts;
  expect(accounts.find((a) => a.id === "privacy-amp")?.label).toBe(AMP);
  expect(accounts.find((a) => a.id === "privacy-at")?.label).toBe(AT);
  expect(accounts.find((a) => a.id === EMAIL_ID)?.label).toBe(EMAIL);
  const failed = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({
      model: "server-error",
      messages: [{ role: "user", content: `ask ${EMAIL} about ${AMP}` }],
    }),
  });
  expect(failed.status).toBe(500);
  trace = failed.headers.get("X-CPA-TRACE-ID") as string;
  expect(trace).toBeTruthy();
  await failed.text();
});

const hidden = (page: Page) => page.getByRole("button", { name: "Names hidden", exact: true });

async function hideNames(page: Page, on: boolean) {
  await goTo(page, "General");
  const hide = page.getByRole("switch", { name: "Hide names" });
  if (on) await hide.check();
  else await hide.uncheck();
  await closeSettings(page);
}

const names = (page: Page, within = "body") =>
  page
    .locator(within)
    .evaluate((root) =>
      [...root.querySelectorAll("[title], [aria-label]")].flatMap((el) =>
        ["title", "aria-label"].map((a) => el.getAttribute(a) ?? ""),
      ),
    );

const shown = async (page: Page, within = "body") =>
  `${await page.locator(within).innerText()}\n${(await names(page, within)).join("\n")}`;

async function expectMasked(page: Page) {
  const all = await shown(page);
  for (const raw of RAW) expect(all, `"${raw}" is shown while masking`).not.toContain(raw);
}

async function fakeModelAccounts(page: Page) {
  const row = page.locator('[data-part="model-row"]').filter({ hasText: "fake-model" });
  await row.getByRole("button", { name: /^Show \d+ more accounts?$/ }).click();
  return page.getByRole("dialog", { name: "Accounts that serve fake-model" });
}

async function accountRows(page: Page) {
  await goTo(page, "Accounts");
  await expect(page.locator('[data-part="account-row"]').first()).toBeVisible();
}

test("privacy mode masks identities, survives a reload, reaches extension pages and reveals again", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);

  await expect(hidden(page)).toHaveCount(0);
  await goTo(page, "General");
  await expect(page.getByRole("switch", { name: "Hide names" })).not.toBeChecked();
  await accountRows(page);
  await expect(accountRow(page, "privacy-amp")).toContainText(AMP);
  await expect(accountRow(page, "privacy-at")).toContainText(AT);
  await expect(accountRow(page, EMAIL_ID)).toContainText(EMAIL);
  const before = await shown(page);
  for (const raw of RAW.filter((r) => r !== "alice_smith")) expect(before).toContain(raw);
  expect((await names(page)).some((n) => n.includes(EMAIL))).toBe(true);

  await hideNames(page, true);
  await expect(hidden(page)).toHaveAttribute("aria-pressed", "true");
  await expect(hidden(page)).toHaveAttribute("title", "Show names again");
  await accountRows(page);
  await expect(accountRow(page, "privacy-amp")).toContainText(AMP_MASKED);
  await expect(accountRow(page, "privacy-at")).toContainText(AT_MASKED);
  await expect(
    accountRow(page, EMAIL_ID).getByRole("link", { name: EMAIL_MASKED, exact: true }),
  ).toBeVisible();
  await expectMasked(page);
  await page.getByRole("button", { name: "Select", exact: true }).click();
  await expect(page.getByRole("checkbox", { name: `Select ${EMAIL_MASKED}`, exact: true })).toBeVisible();
  await expectMasked(page);
  await page.getByRole("button", { name: "Done", exact: true }).click();
  await accountRow(page, EMAIL_ID).getByRole("link", { name: EMAIL_MASKED, exact: true }).click();
  const beside = page.getByRole("complementary", { name: `Details: ${EMAIL_MASKED}` });
  await expect(beside).toBeVisible();
  await expectMasked(page);
  await beside.getByRole("link", { name: "All settings", exact: true }).click();
  await expect(pageTitle(page)).toHaveText(EMAIL_MASKED);
  await expectMasked(page);
  await page.locator('[data-part="account-more"] summary').click();
  await expect(page.locator('[data-part="account-settings"]')).toContainText(`X-User: ${EMAIL_MASKED}`);
  await expectMasked(page);
  await goTo(page, "Accounts");
  await page.getByPlaceholder("Find an account").fill("alice.smith");
  await expect(page.locator('[data-part="account-row"]')).toHaveCount(1);
  await page.getByPlaceholder("Find an account").fill("");

  await page.goto(`${core.base}/panel/#/logs`);
  const coreLog = page.getByRole("region", { name: "pluxy's log", exact: true });
  await expect(coreLog).toContainText(`account "${EMAIL_MASKED}" ("${EMAIL_MASKED}") added`);
  await page.getByRole("tab", { name: "Request logs", exact: true }).click();
  await page.locator('[data-part="item"]').filter({ hasText: trace }).getByRole("button").click();
  const detail = page.getByRole("complementary", { name: `Details: ${trace}` });
  await expect(detail).toContainText(`ask ${EMAIL_MASKED} about ${AMP_MASKED}`);
  await expectMasked(page);

  await goTo(page, "Order & fallbacks");
  const twinDown = page.getByRole("button", { name: `Move ${TWIN_MASKED} down`, exact: true });
  await expect(twinDown).toHaveCount(2);
  await twinDown.nth(1).focus();
  await page.keyboard.press("Enter");
  await expect
    .poll(async () => {
      const all = (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts;
      return all.filter((a) => TWINS.includes(a.id) && (a.priority ?? 0) < 900).length;
    })
    .toBe(1);
  await expect
    .poll(() =>
      page.evaluate(() => {
        const active = document.activeElement;
        const groups = [...(active?.closest("section")?.querySelectorAll('[data-part="tier"]') ?? [])];
        return {
          tier: groups.indexOf(active?.closest('[data-part="tier"]') as Element),
          name: active?.getAttribute("aria-label"),
        };
      }),
    )
    .toEqual({ tier: 1, name: `Move ${TWIN_MASKED} down` });
  await expectMasked(page);

  await goTo(page, "Models");
  await expect((await fakeModelAccounts(page)).getByText(IMPORTED_MASKED, { exact: true })).toBeVisible();
  await expectMasked(page);
  await page.keyboard.press("Escape");

  await goTo(page, "Alpha usage");
  const frame = page.frameLocator('iframe[title="Alpha usage"]');
  await expect(frame.locator("#state")).toHaveText("connected as test/alpha, page usage");
  await expect(frame.locator("html")).toHaveAttribute("data-privacy", "on");

  await page.reload();
  await expect(hidden(page)).toHaveAttribute("aria-pressed", "true");
  await expect(frame.locator("html")).toHaveAttribute("data-privacy", "on");
  await accountRows(page);
  await expect(accountRow(page, "privacy-amp")).toContainText(AMP_MASKED);
  await expectMasked(page);

  await goTo(page, "Alpha usage");
  await expect(frame.locator("html")).toHaveAttribute("data-privacy", "on");
  await hidden(page).click();
  await expect(hidden(page)).toHaveCount(0);
  await expect(frame.locator("html")).toHaveAttribute("data-privacy", "off");
  await accountRows(page);
  await expect(accountRow(page, "privacy-amp")).toContainText(AMP);
  await expect(accountRow(page, EMAIL_ID)).toContainText(EMAIL);
  await page.reload();
  await expect(hidden(page)).toHaveCount(0);
  await goTo(page, "Models");
  await expect((await fakeModelAccounts(page)).getByText(IMPORTED, { exact: true })).toBeVisible();

  expect(await page.content()).not.toContain(keyCanary);
  expect(await page.content()).not.toContain(core.key);
});

test("the panel's other tabs follow hiding names", async ({ page, context }) => {
  await openPanel(page, core);
  await signIn(page, core);
  const other = await context.newPage();
  await openPanel(other, core);
  await signIn(other, core);
  await expect(hidden(other)).toHaveCount(0);
  await hideNames(page, true);
  await expect(hidden(other)).toHaveAttribute("aria-pressed", "true");
  await goTo(other, "Accounts");
  await expect(other.getByRole("link", { name: EMAIL_MASKED, exact: true })).toBeVisible();
  await hidden(page).click();
  await expect(hidden(other)).toHaveCount(0);
  await expect(other.getByRole("link", { name: EMAIL, exact: true })).toBeVisible();
});

test("Home hides the failed request's names while names are hidden", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Overview");
  const latest = page.getByRole("region", { name: "Latest requests" });
  await expect(latest).toContainText("server-error");
  await hideNames(page, true);
  await goTo(page, "Overview");
  await expect(latest).toBeVisible();
  await expect(latest).toContainText("server-error");
  await expect(hidden(page)).toHaveAttribute("aria-pressed", "true");
  await expectMasked(page);
  await hidden(page).click();
  await expect(hidden(page)).toHaveCount(0);
});

const HOME = '[data-part="main"]';
const HOUR_MS = 3_600_000;
const ON_HOME = {
  unused: "Unused Marlowe",
  unread: "Unread Quillon",
  waiting: "Waiting Harrow",
  lapsed: "Lapsed Tamsin",
  pairOne: "Paired Osric",
  pairTwo: "Paired Linnet",
  removed: "Removed Fenwick",
  key: "Tobias laptop key",
  computer: "Beatrix-MacBook",
  asking: "Cornelius-Desktop",
};
const LINKED_HOME = "Philippa-Homeserver";
const RUNNING = "Running Ottoline";

const pooled = (id: string, label: string, more: Record<string, unknown> = {}) => ({
  id,
  label,
  extension: "test/alpha",
  source: "login",
  state: "active",
  refreshable: false,
  no_quota: "not read",
  ...more,
});

async function serveNamedHome(page: Page, busy: boolean) {
  const now = Date.now();
  const today = new Date(now);
  today.setHours(0, 0, 0, 0);
  const yesterday = new Date(today);
  yesterday.setDate(yesterday.getDate() - 1);
  const at = new Date(now).toISOString();
  const accounts = [
    pooled("h-unused", ON_HOME.unused, {
      no_quota: undefined,
      quota: {
        fetched_at: at,
        quota: {
          limits: [
            {
              id: "weekly",
              window_seconds: 604_800,
              used_percent: 10,
              resets_at: Math.floor((now + 5 * HOUR_MS) / 1000),
            },
          ],
        },
      },
    }),
    pooled("h-unread", ON_HOME.unread, { no_quota: undefined }),
    pooled("h-waiting", ON_HOME.waiting, {
      health: { state: "exhausted", until: new Date(now + HOUR_MS).toISOString() },
    }),
    pooled("h-lapsed", ON_HOME.lapsed, { extension: "test/local", state: "reauth_required" }),
    pooled("h-pair-1", ON_HOME.pairOne, { state: "reauth_required" }),
    pooled("h-pair-2", ON_HOME.pairTwo, { state: "reauth_required" }),
    ...(busy ? [1, 2, 3, 4].map((n) => pooled(`h-running-${n}`, `${RUNNING} ${n}`)) : []),
  ];
  const failure = { model: "named-model", key_id: "k1", label: ON_HOME.key, failed: true, tokens: {} };
  const events = [
    { ...failure, seq: 903, id: "h3", timestamp: at, latency_ms: 5, error_code: "upstream_error" },
    { ...failure, seq: 902, id: "h2", timestamp: at, latency_ms: 5, error_code: "upstream_error" },
    {
      seq: 901,
      id: "h1",
      timestamp: at,
      latency_ms: 5,
      model: "other-model",
      key_id: "k1",
      label: ON_HOME.key,
      provider: "test/alpha",
      account: "h-removed",
      account_name: ON_HOME.removed,
      failed: false,
      tokens: {},
    },
  ];
  const bucket = (start: Date, requests: number) => ({
    start: start.toISOString(),
    requests,
    failure_count: 0,
    total_tokens: 0,
  });
  const series = [bucket(yesterday, 100), bucket(today, 100_000)];
  const change = (path: string, edit: () => Record<string, unknown>) =>
    page.route(`**/v0/management/${path}`, async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const reply = await route.fetch();
      await route.fulfill({ response: reply, json: { ...(await reply.json()), ...edit() } });
    });
  await change("accounts", () => ({ accounts }));
  await change("usage/events*", () => ({ events }));
  await change("usage?*", () => ({
    enabled: true,
    total_requests: 100_000,
    series,
    split: [{ name: "k1", label: ON_HOME.key, series }],
    keys: [{ name: "k1", label: ON_HOME.key, total_requests: 100_000 }],
    devices: [{ name: "d1", label: ON_HOME.computer, total_requests: 100_000 }],
    flows: [
      {
        key: "k1",
        device: "d1",
        provider: "test/alpha",
        requests: 100_000,
        failure_count: 0,
        total_tokens: 0,
      },
    ],
  }));
  await change("devices", () => ({
    devices: [{ id: "d1", name: ON_HOME.computer, match: "a b", linked_at: at, online: true }],
    requests: [{ id: "r1", core_id: "c1", name: ON_HOME.asking, match: "c d", asked_at: at, expires_at: at }],
  }));
  await change("link", () =>
    busy
      ? { state: "none" }
      : { state: "linked", home: { core_id: "c2", name: LINKED_HOME, address: "https://home.test" } },
  );
  await change("requests", () => ({
    requests: busy
      ? [
          {
            id: "run-1",
            started_at: at,
            progress_at: at,
            model: "named-model",
            key_id: "k1",
            provider: "test/alpha",
            account: "h-running-1",
            replying: true,
          },
        ]
      : [],
  }));
  await page.route("**/v0/management/accounts/*/quota*", (route) =>
    route.fulfill({
      status: 502,
      json: { error: { code: "quota_failed", message: `no quota for ${ON_HOME.unread}` } },
    }),
  );
}

for (const { size, busy } of [
  { size: "roomy", busy: false },
  { size: "dense", busy: true },
]) {
  test(`Home hides the names in every part while names are hidden, with ${size} accounts`, async ({
    page,
  }) => {
    const elsewhere = [ON_HOME.computer, ...(busy ? [ON_HOME.unread, ON_HOME.waiting] : [])];
    const people = [
      ...Object.values(ON_HOME).filter((name) => !elsewhere.includes(name)),
      busy ? RUNNING : LINKED_HOME,
    ];
    await serveNamedHome(page, busy);
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Overview");
    const parts = {
      band: page.locator('[data-part="needs-band"]'),
      asks: page.locator('[data-part="link-requests"]'),
      now: page.locator('[data-part="home-now"]'),
      surge: page.locator('[data-part="home-surge"]'),
      unused: page.locator('[data-part="home-unused"]'),
      accounts: page.locator('[data-part="home-quota"]'),
      requests: page.locator('[data-part="home-requests"]'),
    };
    const missed = parts.accounts.locator('[data-part="quota-missed"]');
    const allShown = async () => {
      for (const part of Object.values(parts)) await expect(part).toBeVisible();
      await expect(page.locator(`.hs-board[data-size="${size}"]`)).toBeVisible();
      if (!busy) await expect(missed).toHaveCount(1);
    };
    await allShown();
    await expect(parts.asks).toContainText(ON_HOME.asking);
    await expect(parts.band).toContainText(ON_HOME.key);
    await expect(parts.band).toContainText(ON_HOME.lapsed);
    await expect(parts.band).toContainText(`${ON_HOME.pairOne}, ${ON_HOME.pairTwo}`);
    await expect(parts.surge).toContainText(ON_HOME.key);
    await expect(parts.unused).toContainText(ON_HOME.unused);
    await expect(parts.requests).toContainText(ON_HOME.removed);
    if (busy) await expect(parts.requests).toContainText(`${RUNNING} 1 is replying`);
    else {
      await expect(parts.now).toContainText(LINKED_HOME);
      await expect(missed).toHaveAttribute("title", `no quota for ${ON_HOME.unread}`);
    }
    const open = await shown(page, HOME);
    for (const name of people) expect(open, `"${name}" is on Overview`).toContain(name);

    await hideNames(page, true);
    await goTo(page, "Overview");
    await expect(hidden(page)).toHaveAttribute("aria-pressed", "true");
    await allShown();
    const masked = await shown(page, HOME);
    for (const name of people) expect(masked, `"${name}" is shown while masking`).not.toContain(name);
    await hidden(page).click();
    await expect(hidden(page)).toHaveCount(0);
  });
}

test("with names hidden, Requests and Logs say that a saved file holds the real text", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  const requests = page.getByText("Names are hidden on screen only. The file includes them.");
  const logs = page.getByText("A download has the log as pluxy wrote it.");
  await page.goto(`${core.base}/panel/#/requests`);
  const save = page.getByRole("button", { name: "Save as spreadsheet", exact: true });
  await expect(save).toBeVisible();
  await expect(requests).toHaveCount(0);
  await hideNames(page, true);
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(requests).toHaveCount(0);
  const download = page.waitForEvent("download");
  await save.click();
  await download;
  await expect(requests).toBeVisible();
  await expect(page.getByText("Download requested.", { exact: true })).toBeVisible();
  await page.goto(`${core.base}/panel/#/logs`);
  await expect(logs).toBeVisible();
  await hidden(page).click();
  await expect(logs).toHaveCount(0);
});

test("with names hidden, the config file stays covered until asked for, and a saved history says it has the names", async ({
  page,
}) => {
  await core.mgmt("POST", "/client-keys", { label: "Frau Meyer" });
  const file = page.locator('textarea[data-part="code"]');
  const show = page.getByRole("button", { name: "Show the file", exact: true });
  await openPanel(page, core);
  await signIn(page, core);
  await hideNames(page, true);
  await page.goto(`${core.base}/panel/#/settings/config-file`);
  await expect(show).toBeVisible();
  await expect(file).toHaveCount(0);
  await expect(page.locator('[data-part="history-row"]')).toHaveCount(0);
  expect(await page.locator("body").textContent()).not.toContain("Meyer");
  await show.click();
  await expect(file).toHaveValue(/Frau Meyer/);
  await page.goto(`${core.base}/panel/#/usage`);
  const saved = page.getByText("Names are hidden on screen only. The file includes them.");
  await expect(saved).toHaveCount(0);
  const download = page.waitForEvent("download");
  await openFold(page, "Save or add history");
  await page.getByRole("button", { name: "Save history", exact: true }).click();
  await download;
  await expect(saved).toBeVisible();
  await expect(page.getByText(/^Download requested for pluxy-history-/)).toBeVisible();
});
