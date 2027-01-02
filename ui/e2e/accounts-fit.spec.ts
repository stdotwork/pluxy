import { expect, type Locator, type Page, test } from "@playwright/test";
import type { QuotaReply } from "../kit/api/quota";
import {
  accountPanel,
  accountRow,
  goTo,
  openAccount,
  openPanel,
  signIn,
  signInLink,
  useCore,
} from "./support";

const core = useCore({ pool: true });

test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: "wait" });
});

const LONG_NAME = "Production workspace of the Brisbane office for a customer with a long name";
const LONG_PLAN = "ChatGPT Business Enterprise Annual Commitment";

const box = async (at: Locator) => {
  const found = await at.boundingBox();
  if (!found) throw new Error(`${at} is not on the page`);
  return found;
};
const overflow = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
const isCut = (at: Locator) => at.evaluate((el) => el.scrollWidth > el.clientWidth);

for (const width of [1440, 1280, 1024, 768, 600, 390, 320])
  test(`search, Sort and Select fill their rows on Accounts at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    const list = await box(page.locator(".al-sections"));
    const filter = await box(page.locator('[data-part="account-facts"]'));
    const find = await box(page.getByRole("searchbox", { name: "Find an account" }));
    const sort = await box(page.getByRole("combobox", { name: "Sort", exact: true }));
    const select = await box(page.getByRole("button", { name: "Select", exact: true }));
    const header = page.getByRole("banner");
    const add = await box(header.getByRole("link", { name: "Add an account" }));
    const live = await box(header.getByText("Live", { exact: true }));
    expect(add.x + add.width).toBeLessThanOrEqual(live.x);
    expect(select.x + select.width).toBeCloseTo(list.x + list.width, 0);
    expect(select.y).toBe(sort.y);
    const first = find.y === sort.y ? find : sort;
    if (first.y >= filter.y + filter.height) expect(first.x).toBeCloseTo(list.x, 0);
    if (find.y < sort.y) expect(find.width).toBeCloseTo(list.width, 0);
    expect(await overflow(page)).toBe(0);
  });

test("the quota sort stays readable next to Test shown on a small phone", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 800 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await page.getByRole("searchbox", { name: "Find an account" }).fill("Claude");
  const sort = page.getByRole("combobox", { name: "Sort", exact: true });
  await sort.click();
  await page.getByRole("option", { name: "Oldest quota first" }).click();
  await expect(page.getByRole("button", { name: "Test shown" })).toBeVisible();
  expect(await isCut(sort.locator(".b-select-value"))).toBe(false);
});

for (const list of ["table", "cards"] as const)
  test(`a long plan is cut short before it hides the account's name or state, in ${list}`, async ({
    page,
  }) => {
    await page.route("**/v0/management/accounts", async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as {
        accounts: { id: string; label?: string; name?: string; quota?: { quota?: { plan?: string } } }[];
      };
      for (const a of body.accounts) {
        if (a.id === "home-max") a.label = a.name = LONG_NAME;
        if (["home-max", "work-max"].includes(a.id) && a.quota?.quota) a.quota.quota.plan = LONG_PLAN;
      }
      await route.fulfill({ response, json: body });
    });
    await page.route("**/v0/management/accounts/{home-max,work-max}/quota*", async (route) => {
      const response = await route.fetch();
      const body: QuotaReply = await response.json();
      body.quota.plan = LONG_PLAN;
      await route.fulfill({ response, json: body });
    });
    await core.mgmt("PATCH", "/appearance", { layout: { list } });
    try {
      await openPanel(page, core);
      await signIn(page, core);
      await goTo(page, "Accounts");
      const rows = page.locator('[data-part="account-row"], [data-part="account-card"]');
      for (const width of [1440, 1024, 768, 390, 320]) {
        await page.setViewportSize({ width, height: 844 });
        for (const name of [LONG_NAME, "Work"]) {
          const link = page.getByRole("link", { name, exact: true });
          const row = rows.filter({ has: link });
          const pill = row.locator('[data-part="plan-pill"]');
          await expect(pill).toHaveAttribute("title", LONG_PLAN);
          const pillAt = await box(pill);
          const state = await box(row.locator('[data-part="account-status"]'));
          expect(await isCut(pill.locator(".b-plan-name"))).toBe(true);
          expect(await isCut(link)).toBe(name === LONG_NAME);
          expect((await box(link)).width).toBeGreaterThan(name === LONG_NAME ? 60 : 20);
          expect(pillAt.x + pillAt.width <= state.x || pillAt.y + pillAt.height <= state.y).toBe(true);
        }
        const plain = page.getByRole("link", { name: "Studio", exact: true });
        const plainPill = rows.filter({ has: plain }).locator('[data-part="plan-pill"] .b-plan-name');
        expect(await isCut(plainPill)).toBe(false);
        expect(await overflow(page)).toBe(0);
      }
    } finally {
      await core.mgmt("PATCH", "/appearance", { layout: { list: "table" } });
    }
  });

for (const plan of ["", LONG_PLAN])
  test(`an account from your home keeps its name readable${plan ? " beside a long plan" : ""}`, async ({
    page,
  }) => {
    await page.route("**/v0/management/accounts", async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as {
        accounts: { source?: string; quota?: { quota?: { plan?: string } } }[];
      };
      for (const a of body.accounts) {
        a.source = "home";
        if (plan && a.quota?.quota?.plan) a.quota.quota.plan = plan;
      }
      await route.fulfill({ response, json: body });
    });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    const rows = page.locator('[data-part="account-row"]');
    await expect(rows).toHaveCount(14);
    const row = rows.filter({ has: page.getByText("Work", { exact: true }) });
    const name = row.getByText("Work", { exact: true });
    const heights = () =>
      rows.evaluateAll((all) => all.map((r) => Math.round(r.getBoundingClientRect().height)));
    for (const width of [1440, 1100, 768, 390]) {
      await page.setViewportSize({ width, height: 844 });
      const idle = await heights();
      for (const picking of [false, true]) {
        if (picking) await page.getByRole("button", { name: "Select", exact: true }).click();
        expect(await isCut(name)).toBe(false);
        const chip = await box(row.getByText("From your home", { exact: true }));
        const state = await box(row.locator('[data-part="account-status"]'));
        if (width === 390) expect(chip.y + chip.height).toBeLessThanOrEqual(state.y);
        else expect(chip.x + chip.width <= state.x || chip.y >= state.y + state.height).toBe(true);
      }
      expect(await heights()).toEqual(idle);
      await page.getByRole("button", { name: "Done", exact: true }).click();
    }
  });

test("a long name in Home's needs list ends in dots on a phone", async ({ page }) => {
  await page.route("**/v0/management/accounts", async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as { accounts: { id: string; label?: string; name?: string }[] };
    for (const a of body.accounts) if (a.id === "codex-old") a.label = a.name = LONG_NAME;
    await route.fulfill({ response, json: body });
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Overview");
  const band = page.locator('[data-part="needs-band"]');
  const name = band.getByRole("link", { name: LONG_NAME, exact: true });
  expect(await isCut(name)).toBe(true);
  const text = await box(name);
  const frame = await box(band);
  expect(text.x + text.width).toBeLessThan(frame.x + frame.width);
});

test.describe("account actions on a phone", () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test("one tap checks only this account’s quota and keeps the search", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    const search = page.getByRole("searchbox", { name: "Find an account" });
    await search.fill("Main");
    const refresh = page.getByRole("button", { name: "Check quota for Main", exact: true });
    await expect(refresh).toBeVisible();
    const more = page.getByRole("button", { name: "More for Main" });
    for (const action of [refresh, more]) {
      const { width, height } = await box(action);
      expect(Math.min(width, height)).toBeGreaterThanOrEqual(44);
    }
    const reads: string[] = [];
    page.on("request", (r) => {
      const path = new URL(r.url()).pathname;
      if (path.endsWith("/quota") || path.endsWith("/test")) reads.push(path);
    });
    const quota = page.waitForResponse("**/v0/management/accounts/codex-pro/quota");
    await refresh.tap();
    expect((await quota).ok()).toBe(true);
    await expect(page.getByText("Quota checked for Main", { exact: true })).toBeVisible();
    expect(reads).toEqual(["/v0/management/accounts/codex-pro/quota"]);
    await expect(search).toHaveValue("Main");
    await expect(page.getByRole("link", { name: "Main", exact: true })).toBeVisible();
    await more.tap();
    const turnOff = page.getByRole("menuitem", { name: "Turn off", exact: true });
    await expect(turnOff).toBeInViewport({ ratio: 1 });
    await expect.poll(async () => (await box(turnOff)).height).toBeGreaterThanOrEqual(44);
  });
});

async function missMain(page: Page) {
  await goTo(page, "Accounts");
  const row = page.locator('[data-part="account-row"]').filter({ hasText: "Main" });
  const meter = row.getByRole("meter").first();
  await expect(meter).toHaveAttribute("aria-valuenow", "88");
  await page.route(
    "**/accounts/codex-pro/quota",
    (route) =>
      route.fulfill({
        status: 502,
        json: { error: { code: "unavailable", message: "Provider unavailable" } },
      }),
    { times: 1 },
  );
  const check = row.getByRole("button", { name: "Check quota for Main" });
  await check.click();
  const warning = row.locator('[data-part="quota-missed"]');
  await expect(warning).toContainText("Not refreshed, read");
  return { warning, meter, check };
}

test("a failed quota check marks the last reading in Accounts and Overview until a retry succeeds", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  const { warning, meter, check } = await missMain(page);
  const missed = await warning.innerText();
  await page.reload();
  await expect(warning).toHaveText(missed);
  await expect(meter).toHaveAttribute("aria-valuenow", "88");
  await goTo(page, "Overview");
  const tile = page.locator('[data-part="home-account"]').filter({ hasText: "Main" });
  await expect(tile).toContainText("Not refreshed, read");
  await expect(tile).toContainText("60% left");
  await expect(tile).toContainText("Weekly resets");
  await goTo(page, "Accounts");
  await page.getByRole("combobox", { name: "Sort" }).click();
  await page.getByRole("option", { name: "Oldest quota first" }).click();
  await expect(page.locator('[data-part="account-row"]').first()).toContainText("Main");
  await check.click();
  await expect(warning).toHaveCount(0);
  await expect(meter).toHaveAttribute("aria-valuenow", "88");
});

for (const tab of ["open", "away"])
  test(`a new remembered sign-in clears the quota warning in a tab that was ${tab}`, async ({
    page,
    context,
  }) => {
    await openPanel(page, core);
    await page.getByLabel("Remember on this device").check();
    await signIn(page, core);
    const { warning, meter } = await missMain(page);
    await page.reload();
    await expect(warning).toBeVisible();
    if (tab === "away") await page.goto("about:blank");
    const other = await context.newPage();
    await openPanel(other, core);
    await goTo(other, "General");
    await other.getByRole("button", { name: "Sign out", exact: true }).click();
    await other.getByRole("button", { name: "Yes, sign out", exact: true }).click();
    await other.getByLabel("Remember on this device").check();
    await signIn(other, core);
    if (tab === "away") await openPanel(page, core, "/panel/#/accounts");
    await expect(meter).toHaveAttribute("aria-valuenow", "88");
    await expect(warning).toHaveCount(0);
  });

test("a fresh sign-in link forgets the previous quota warning", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  const { warning, meter } = await missMain(page);
  await page.goto("about:blank");
  await page.goto(await signInLink(core));
  await goTo(page, "Accounts");
  await expect(meter).toHaveAttribute("aria-valuenow", "88");
  await expect(warning).toHaveCount(0);
});

test("a remembered sign-in leaves another tab's own quota warning alone", async ({ page, context }) => {
  await openPanel(page, core);
  await signIn(page, core);
  const { warning } = await missMain(page);
  const other = await context.newPage();
  await openPanel(other, core);
  await other.getByLabel("Remember on this device").check();
  await signIn(other, core);
  await expect(warning).toBeVisible();
  await page.reload();
  await expect(warning).toBeVisible();
});

async function missHome(page: Page, check: "manual" | "automatic") {
  const now = Math.floor(Date.now() / 1000);
  const homeQuota = await core.mgmt<QuotaReply>("GET", "/accounts/home-max/quota");
  expect(homeQuota.status).toBe(200);
  expect((await core.mgmt("GET", "/accounts/work-max/quota")).status).toBe(200);
  await page.route("**/v0/management/accounts", async (route) => {
    const response = await route.fetch();
    const list: { accounts: { id: string; quota?: QuotaReply }[] } = await response.json();
    for (const a of list.accounts) {
      if (!a.quota || (a.id !== "home-max" && a.id !== "work-max")) continue;
      a.quota.estimated_depletion = check === "automatic" ? { weekly: now + 600 } : { five_hour: now + 600 };
      if (check === "automatic" && a.id === "home-max" && a.quota.fetched_at === homeQuota.body.fetched_at) {
        a.quota.fetched_at = new Date((now - 600) * 1000).toISOString();
        for (const limit of a.quota.quota.limits) if (limit.id === "five_hour") limit.resets_at = now - 240;
      }
    }
    await route.fulfill({ response, json: list });
  });
  await openPanel(page, core, "/panel/#/usage");
  await signIn(page, core);
  const pace = page.locator('[data-part="usage-pace"]');
  const home = pace.getByRole("link", { name: /Home/ });
  const work = pace.getByRole("link", { name: /Work/ });
  await expect(home).toBeVisible();
  await page.route(
    check === "automatic" ? "**/accounts/home-max/quota?max_age=120s" : "**/accounts/home-max/quota",
    (route) => route.fulfill({ status: 502, json: { error: { code: "unavailable", message: "Offline" } } }),
    { times: 1 },
  );
  await home.click();
  const detail = accountPanel(page);
  if (check === "manual") {
    await expect(detail).toContainText("Estimate");
    await detail.getByRole("button", { name: "Check quota for Home" }).click();
    await expect(detail).toContainText("Not refreshed, read");
  } else {
    await expect(detail).toContainText("Couldn't read its quota.");
    await expect(detail.getByRole("meter")).toHaveCount(0);
  }
  await expect(detail).not.toContainText("Estimate");
  await page.goBack();
  await expect(work).toBeVisible();
  await expect(home).toHaveCount(0);
  return { home, work };
}

test("Usage labels a retained forecast when the account list fails to refresh", async ({ page }) => {
  const { home, work } = await missHome(page, "manual");
  const card = page.locator('[data-part="usage-pace"]');
  await page.route("**/v0/management/accounts", (route) => route.fulfill({ status: 502 }), { times: 1 });
  await page
    .getByRole("button", { name: /^Refresh\b/ })
    .first()
    .click();
  await expect(card).toContainText("These estimates use earlier readings.");
  await expect(work).toBeVisible();
  await expect(home).toHaveCount(0);
  await page.getByRole("button", { name: "Try again", exact: true }).click();
  await expect(card).not.toContainText("These estimates use earlier readings.");
  await expect(work).toBeVisible();
  await expect(home).toHaveCount(0);
});

for (const check of ["manual", "automatic"] as const)
  test(`Usage excludes a failed ${check} check through Back and reload until a new reading`, async ({
    page,
  }) => {
    const { home, work } = await missHome(page, check);
    await page.reload();
    await expect(work).toBeVisible();
    await expect(home).toHaveCount(0);
    const { status } = await core.mgmt("GET", "/accounts/home-max/quota");
    expect(status).toBe(200);
    await page.reload();
    await expect(home).toBeVisible();
  });

for (const end of ["sign out", "session expiry"])
  test(`${end} after reloading Requests forgets the failed quota check`, async ({ page }) => {
    const { home } = await missHome(page, "manual");
    await goTo(page, "Requests");
    const markers = () =>
      page.evaluate(() => Object.keys(sessionStorage).filter((key) => key.startsWith("pluxy.quota.")));
    expect(await markers()).toHaveLength(1);
    await page.evaluate(() => sessionStorage.setItem("pluxy.other", "keep"));
    if (end === "session expiry")
      await page.route("**/v0/management/status", (route) =>
        route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "Not signed in" } } }),
      );
    await page.reload();
    if (end === "sign out") {
      await goTo(page, "General");
      await page.getByRole("button", { name: "Sign out", exact: true }).click();
      await page.getByRole("button", { name: "Yes, sign out", exact: true }).click();
    }
    await expect(page.getByLabel("Management key")).toBeVisible();
    await page.unroute("**/v0/management/status");
    expect(await markers()).toHaveLength(0);
    expect(await page.evaluate(() => sessionStorage.getItem("pluxy.other"))).toBe("keep");
    await signIn(page, core);
    await goTo(page, "Usage");
    await expect(home).toBeVisible();
  });

async function holdMain(page: Page, result: "cached" | "new" | "failed") {
  const { body } = await core.mgmt<QuotaReply>("GET", "/accounts/codex-pro/quota");
  const old = new Date(Date.now() - (result === "cached" ? 31 : 5) * 60_000).toISOString();
  await page.route("**/v0/management/accounts", async (route) => {
    const response = await route.fetch();
    const list: { accounts: { id: string; quota?: QuotaReply }[] } = await response.json();
    for (const a of list.accounts) if (a.id === "codex-pro") a.quota = { ...body, fetched_at: old };
    await route.fulfill({ response, json: list });
  });
  const held = Promise.withResolvers<void>();
  const reads: string[] = [];
  await page.route(/\/accounts\/codex-pro\/quota(\?|$)/, async (route) => {
    reads.push(new URL(route.request().url()).search);
    await held.promise;
    if (result === "failed")
      return route.fulfill({ status: 502, json: { error: { code: "unavailable", message: "Offline" } } });
    const reply = structuredClone(body);
    if (result === "cached") reply.fetched_at = old;
    else for (const limit of reply.quota.limits) limit.used_percent = 67;
    await route.fulfill({ json: reply });
  });
  return { reads, old, release: held.resolve };
}

test("checking during an automatic quota read reports the saved time without another request", async ({
  page,
}) => {
  const check = await holdMain(page, "cached");
  try {
    await openPanel(page, core, "/panel/#/accounts");
    await signIn(page, core);
    const row = accountRow(page, "codex-pro");
    await expect.poll(() => check.reads).toEqual(["?max_age=120s"]);
    await row.getByRole("button", { name: "Check quota for Main" }).click();
    check.release();
    await expect(page.getByText("Showing saved quota for Main", { exact: true })).toBeVisible();
    await expect(row.locator("time.al-read")).toHaveAttribute("datetime", check.old);
    await expect(page.getByText("Quota checked for Main", { exact: true })).toHaveCount(0);
    expect(check.reads).toEqual(["?max_age=120s"]);
  } finally {
    check.release();
  }
});

test("Overview follows a check started on the account page even while the old quota is fresh", async ({
  page,
}) => {
  const check = await holdMain(page, "new");
  try {
    await openPanel(page, core);
    await signIn(page, core);
    await openAccount(page, "codex-pro");
    await page.getByRole("button", { name: "Check quota for Main" }).click();
    await goTo(page, "Overview");
    const tile = page.locator('[data-part="home-account"]').filter({ hasText: "Main" });
    await expect(tile).toContainText("60% left");
    await expect(tile).toContainText("Reading quota…");
    check.release();
    await expect(tile).toContainText("33% left");
    await expect(tile).not.toContainText("Reading quota…");
    await expect(page.getByText("Quota checked for Main", { exact: true })).toBeVisible();
    expect(check.reads).toEqual([""]);
  } finally {
    check.release();
  }
});

test("a pending check follows its account through the panel and search, including a failure", async ({
  page,
}) => {
  const check = await holdMain(page, "failed");
  try {
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    const row = accountRow(page, "codex-pro");
    await row.getByRole("link", { name: "Main" }).click();
    await accountPanel(page).getByRole("button", { name: "Check quota for Main" }).click();
    const busy = row.getByRole("button", { name: "Checking quota for Main" });
    await expect(busy).toHaveAttribute("aria-busy", "true");
    await busy.click();
    await accountPanel(page).getByRole("button", { name: "Close details" }).click();
    const find = page.getByRole("searchbox", { name: "Find an account" });
    await find.fill("Work");
    await expect(row).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Check quota for Work" })).toBeVisible();
    check.release();
    await expect(page.getByText("Could not check quota for Main", { exact: true })).toBeVisible();
    await expect(page.locator('[data-part="quota-missed"]')).toHaveCount(0);
    await find.fill("Main");
    await expect(row).toContainText("Not refreshed, read");
    await expect(row.getByRole("meter").first()).toHaveAttribute("aria-valuenow", "88");
    await expect(busy).toHaveCount(0);
    expect(check.reads).toEqual([""]);
  } finally {
    check.release();
  }
});
