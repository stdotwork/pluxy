import { expect, type Page, test } from "@playwright/test";
import { goTo, nav, openPanel, signIn, useCore } from "./support";

const verdict = (page: Page, name: string | RegExp) =>
  page.getByRole("heading", { level: 2, name, exact: typeof name === "string" });

const quota = (page: Page) => page.locator('[data-part="home-quota"]');
const views = (page: Page) => page.getByRole("group", { name: "Show quota" });
const week = (page: Page) => page.locator('[data-part="home-activity"]');

test.describe("a new install", () => {
  const core = useCore({ firstRun: true });

  test("asks which account to use and offers the next step, with no quota or week", async ({ page }) => {
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(page.getByRole("heading", { level: 1, name: "Home", exact: true })).toBeVisible();
    await expect(page.getByText("Which AI account should pluxy use?")).toBeVisible();
    await expect(
      page.getByText(
        "Add the account you pay for, such as Claude, ChatGPT or Gemini. Your coding tools then use it through pluxy, and Home shows what is left.",
      ),
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "Guided setup", exact: true })).toHaveAttribute(
      "href",
      "#/setup",
    );
    const kinds = page.getByRole("list", { name: "pluxy has no accounts yet." });
    await expect(kinds.getByRole("link", { name: "More", exact: true })).toHaveAttribute(
      "href",
      "#/add-account",
    );
    await expect(kinds.getByRole("link")).toHaveText(["Claude", "More"]);
    await expect(kinds.getByRole("link", { name: "Claude", exact: true })).toHaveAttribute(
      "href",
      "#/add-account?provider=pluxy%2Fclaude",
    );
    await expect(quota(page)).toHaveCount(0);
    await expect(week(page)).toHaveCount(0);
    await expect(views(page)).toHaveCount(0);
    await expect(page.locator('[data-part="home-status"]')).toHaveCount(0);
    await expect(page.getByText("Address for tools")).toHaveCount(0);
    await expect(page.getByText("0 requests")).toHaveCount(0);
  });

  test("a service on Home opens Add an account on that AI service, installing it first when it is missing", async ({
    page,
  }) => {
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    const kinds = page.getByRole("list", { name: "pluxy has no accounts yet." });
    await kinds.getByRole("link", { name: "Claude", exact: true }).click();
    await expect(page).toHaveURL(/#\/add-account\?provider=pluxy%2Fclaude$/);
    await expect(page.getByRole("heading", { level: 1, name: "Add an account" })).toBeVisible();
    await expect(page.getByRole("heading", { level: 2, name: "Install Claude?" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Install and continue", exact: true })).toBeVisible();
  });

  test("names the coding tools core found, when it found some", async ({ page }) => {
    await page.route("**/v0/management/setup", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const reply = await route.fetch();
      const body = await reply.json();
      body.found.clients = [
        { id: "claude-code", name: "Claude Code", installed: true, config: "", state: "not-configured" },
        { id: "codex", name: "Codex", installed: true, config: "", state: "not-configured" },
        { id: "grok", name: "Grok Build", installed: false, config: "", state: "unchecked" },
      ];
      await route.fulfill({ response: reply, json: body });
    });
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(
      page.getByText("Found on this computer: Claude Code, Codex. Setup can connect them to pluxy.", {
        exact: true,
      }),
    ).toBeVisible();
  });

  test("the new-install screen fits a small window", async ({ page }) => {
    await page.setViewportSize({ width: 640, height: 480 });
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(page.getByRole("link", { name: "Guided setup", exact: true })).toBeInViewport();
    const main = page.locator('[data-part="main"]');
    expect(await main.evaluate((m) => m.scrollWidth <= m.clientWidth)).toBe(true);
  });
});

test.describe("a core with accounts and requests", () => {
  const core = useCore();

  async function chat(model: string): Promise<number> {
    const r = await fetch(`${core.base}/v1/chat/completions`, {
      method: "POST",
      headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
      body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
    });
    await r.arrayBuffer();
    return r.status;
  }

  test.beforeAll(async () => {
    const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
      id: "dash-a",
      extension: "test/alpha",
      method: "api_key",
      input: { api_key: "test-dash-a" },
    });
    expect(started.status).toBe(202);
    await expect
      .poll(
        async () =>
          (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`)).body
            .login.state,
      )
      .toBe("done");
    for (let i = 0; i < 11; i++) expect(await chat("fake-model")).toBe(200);
    for (let i = 0; i < 3; i++) expect(await chat("server-error")).toBeGreaterThanOrEqual(500);
  });

  test("Home says what is in flight now, by tool and account, and Nothing in flight when it is quiet", async ({
    page,
  }) => {
    let requests: unknown[] = [
      { id: "t1", started_at: new Date().toISOString(), model: "fake-model", account: "dash-a" },
      { id: "t2", started_at: new Date().toISOString(), model: "fake-model" },
    ];
    await page.route("**/v0/management/requests", (route) => route.fulfill({ json: { requests } }));
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    const flight = page.locator('[data-part="home-inflight"]');
    await expect(flight).toContainText("In flight now");
    await expect(flight).toContainText("2 requests being served");
    await expect(flight).toContainText("Test account (1)");
    await expect(flight).toContainText("No account yet (1)");
    requests = [];
    await page.getByRole("button", { name: "Refresh" }).click();
    await expect(flight).toContainText("Nothing in flight");
  });

  async function withLimits(page: Page) {
    await page.route("**/v0/management/accounts", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const reply = await route.fetch();
      const body = (await reply.json()) as { accounts: Record<string, unknown>[] };
      const reset = Math.floor(Date.now() / 1000);
      const accounts = body.accounts.map((a) => ({
        ...a,
        quota: {
          fetched_at: new Date().toISOString(),
          quota: {
            plan: "Pro",
            limits: [
              {
                id: "five_hour",
                label: "5h",
                window_seconds: 18_000,
                used_percent: 42,
                resets_at: reset + 5_400,
              },
              {
                id: "weekly",
                label: "wk",
                window_seconds: 604_800,
                used_percent: 7,
                resets_at: reset + 200_000,
              },
            ],
          },
        },
      }));
      await route.fulfill({ response: reply, json: { ...body, accounts } });
    });
  }

  test("shows the status line, the quota by provider with when it comes back, and the week", async ({
    page,
  }) => {
    await withLimits(page);
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(page.getByRole("heading", { level: 1, name: "Home", exact: true })).toBeVisible();
    const status = page.locator('[data-part="home-status"]');
    await expect(status).toHaveAttribute("data-verdict", "serving");
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
    await expect(status.getByText(/^\d+ serving · last request /)).toBeVisible();
    await expect(page.getByRole("button", { name: "Reload config" })).toHaveCount(0);

    await expect(views(page).getByRole("radio", { name: "By provider", exact: true })).toBeChecked();
    await expect(quota(page)).toHaveAttribute("data-view", "provider");
    const alpha = quota(page).getByRole("region", { name: "Alpha", exact: true });
    await expect(alpha).toContainText(/\d+ of \d+ serving/);
    const fiveHour = alpha.locator('[data-part="window-meter"]').filter({ hasText: "5-hour" });
    await expect(fiveHour).toContainText("58%");
    await expect(fiveHour).toContainText("left");
    const weekly = alpha.locator('[data-part="window-meter"]').filter({ hasText: "Weekly" });
    await expect(weekly).toContainText("93%");
    await expect(quota(page).getByRole("link", { name: "Accounts", exact: true })).toHaveAttribute(
      "href",
      "#/accounts",
    );

    await expect(page.locator('[data-part="connection-card"]')).toHaveCount(0);
    await expect(page.getByText("Point a tool at pluxy")).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Latest requests" })).toHaveCount(0);
    await expect(page.locator('[data-part="days"]')).toHaveCount(0);
    await expect(page.locator('[data-part="request-row"]')).toHaveCount(0);
  });

  test("the quota shows by provider, by account or by time, and the choice stays after a reload", async ({
    page,
  }) => {
    await withLimits(page);
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(quota(page)).toHaveAttribute("data-view", "provider");

    await views(page).getByRole("radio", { name: "By account", exact: true }).check();
    await expect(quota(page)).toHaveAttribute("data-view", "account");
    const card = quota(page)
      .locator('[data-part="home-account"]')
      .filter({ has: page.locator('a[href="#/accounts/dash-a"]') });
    await expect(card).toContainText("5-hour");
    await expect(card).toContainText("58%");
    await expect(card).toContainText("Weekly");
    await expect(card).toContainText("93%");

    await views(page).getByRole("radio", { name: "By time", exact: true }).check();
    await expect(quota(page)).toHaveAttribute("data-view", "time");
    await expect(quota(page).getByText("5-hour limit resets").first()).toBeVisible();
    await expect(quota(page).getByText("Alpha", { exact: true }).first()).toBeVisible();
    await expect(quota(page).getByText("58% left").first()).toBeVisible();

    await page.reload();
    await expect(quota(page)).toHaveAttribute("data-view", "time");
    await expect(views(page).getByRole("radio", { name: "By time", exact: true })).toBeChecked();
    await expect(quota(page).getByText("5-hour limit resets").first()).toBeVisible();

    await views(page).getByRole("radio", { name: "By provider", exact: true }).check();
    await page.reload();
    await expect(quota(page)).toHaveAttribute("data-view", "provider");
  });

  test("the week shows requests, what went through, what each tool and account used, and why requests failed", async ({
    page,
  }) => {
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    const card = week(page);
    await expect(card.getByRole("heading", { level: 2, name: "Last 7 days", exact: true })).toBeVisible();
    await expect(card.locator("dl").locator("div").filter({ hasText: "requests" })).toContainText("14");
    await expect(card.locator("dl").locator("div").filter({ hasText: "went through" })).toContainText(
      "78.5%",
    );
    await expect(card.getByRole("link", { name: "Usage", exact: true })).toHaveAttribute("href", "#/usage");

    const tools = card.getByRole("region", { name: "Requests by tool", exact: true });
    await expect(tools).toContainText(
      "pluxy tells your tools apart when each one is connected from Tools, with a key of its own.",
    );
    await expect(tools.getByRole("link", { name: "Tools", exact: true })).toHaveAttribute("href", "#/tools");

    const accounts = card.getByRole("region", { name: "Requests by account", exact: true });
    await expect(accounts.getByRole("link").first()).toHaveAttribute("href", /^#\/(accounts|requests)/);

    const why = card.getByRole("region", { name: "Why requests failed", exact: true });
    const failure = why.getByRole("link", { name: /server-error/ });
    await expect(failure).toContainText("3×");
    await expect(failure).toContainText("Provider error");
    await expect(failure).toHaveAttribute("href", "#/requests?failed=1&reason=upstream&model=server-error");
    await expect(why.getByRole("link", { name: "All 3 failed requests", exact: true })).toHaveAttribute(
      "href",
      "#/requests?failed=1",
    );
    await failure.click();
    await expect(nav(page).getByRole("link", { name: "Requests", exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(await page.evaluate(() => location.hash)).toMatch(
      /^#\/requests\?(?=.*failed=1)(?=.*model=server-error)/,
    );
  });

  test("an account that needs you shows in the band with its fix", async ({ page }) => {
    await page.route("**/v0/management/accounts", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const reply = await route.fetch();
      const body = (await reply.json()) as { accounts: Record<string, unknown>[] };
      const broken = { source: "login", refreshable: false, extension: "test/alpha" };
      await route.fulfill({
        response: reply,
        json: {
          ...body,
          accounts: [
            ...body.accounts,
            { ...broken, id: "shut-out", state: "active", health: { state: "banned" } },
            { ...broken, id: "lapsed", state: "reauth_required" },
          ],
        },
      });
    });
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(verdict(page, "2 accounts need you.")).toBeVisible();
    const band = page.getByRole("region", { name: "Needs you", exact: true });
    await expect(band.getByRole("listitem")).toHaveCount(2);
    const entry = (id: string) =>
      band.getByRole("listitem").filter({ has: page.getByRole("link", { name: id, exact: true }) });
    await expect(
      entry("shut-out").getByRole("button", { name: "Turn on: shut-out", exact: true }),
    ).toBeVisible();
    const signInAgain = entry("lapsed").getByRole("link", { name: "Sign in again: lapsed", exact: true });
    await expect(signInAgain).toHaveAttribute("href", "#/accounts/lapsed/sign-in");
    await signInAgain.click();
    await expect(page.getByRole("heading", { level: 1, name: "lapsed", exact: true })).toBeVisible();
  });

  test("with core stopped it shows one pane that says so, and Try again reads again", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
    const refuse = (route: { abort: (code: string) => Promise<void> }) => route.abort("connectionrefused");
    await page.route("**/v0/management/**", refuse);
    await page.reload();
    await expect(page.getByRole("heading", { name: "Cannot reach pluxy." })).toBeVisible();
    await expect(page.getByText("Check that pluxy is running, then try again.")).toBeVisible();
    await expect(page.locator('[data-part="state-pane"]')).toHaveCount(1);
    await expect(page.getByText("Could not refresh")).toHaveCount(0);
    await expect(page.getByText("Could not read the last 7 days.")).toHaveCount(0);
    await expect(page.getByText("0 serving")).toHaveCount(0);

    await page.unroute("**/v0/management/**", refuse);
    await page.getByRole("button", { name: "Try again", exact: true }).click();
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
  });

  test("a refresh that fails keeps the quota and says so once", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
    for (const path of ["accounts", "status", "usage", "usage/events"]) {
      await page.route(`**/v0/management/${path}?*`, (route) => route.abort("connectionrefused"));
      await page.route(`**/v0/management/${path}`, (route) => route.abort("connectionrefused"));
    }
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    await expect(page.getByText("Could not refresh.")).toHaveCount(1);
    await expect(quota(page).getByRole("region", { name: "Alpha", exact: true })).toBeVisible();
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
  });

  test("a refused settings change shows its error and a link to the settings file", async ({ page }) => {
    await page.route("**/v0/management/status", async (route) => {
      if (route.request().headers().authorization === undefined) return route.fallback();
      const reply = await route.fetch();
      const body = await reply.json();
      body.desired = {
        revision: body.active.revision + 1,
        at: body.active.at,
        error: "unknown key log-level",
      };
      await route.fulfill({ response: reply, json: body });
    });
    await openPanel(page, core);
    await signIn(page, core);
    await expect(
      page.getByText(
        /^pluxy refused the last change to its settings: unknown key log-level\. The settings from \d{1,2}:\d\d(?:\s?[AP]M)? still serve\./,
      ),
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "Open the settings file", exact: true })).toHaveAttribute(
      "href",
      "#/settings/config-file",
    );
  });

  test("with the record off it says so and links to the setting", async ({ page }) => {
    await page.route("**/v0/management/usage?*", async (route) => {
      const reply = await route.fetch();
      await route.fulfill({ response: reply, json: { ...(await reply.json()), enabled: false } });
    });
    await openPanel(page, core);
    await signIn(page, core);
    await expect(
      page.getByText("pluxy is not keeping a record of requests, so there is nothing to show here."),
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "Turn it on in Settings", exact: true })).toHaveAttribute(
      "href",
      "#/settings/logging",
    );
    await expect(week(page).locator("dl")).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Why requests failed" })).toHaveCount(0);
    await expect(page.locator('[data-part="home-status"]')).not.toContainText("requests in 7 days");
    await page.getByRole("link", { name: "Turn it on in Settings", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Logs & history" })).toBeVisible();
    await expect(
      page.getByRole("switch", { name: "Keep a record of requests", exact: true }),
    ).toBeInViewport();
  });

  test("with no requests in 7 days it says so and names the coding tool state", async ({ page }) => {
    await page.route("**/v0/management/usage?*", async (route) => {
      const reply = await route.fetch();
      const body = await reply.json();
      await route.fulfill({
        response: reply,
        json: { ...body, total_requests: 0, success_count: 0, failure_count: 0, models: [], series: [] },
      });
    });
    await page.route("**/v0/management/setup", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const reply = await route.fetch();
      const body = await reply.json();
      body.found.clients = [
        { id: "claude-code", name: "Claude Code", installed: true, config: "", state: "not-configured" },
      ];
      await route.fulfill({ response: reply, json: body });
    });
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(page.getByText("No requests in the last 7 days.", { exact: false })).toBeVisible();
    await expect(page.getByText("Claude Code is installed but not connected to pluxy.")).toBeVisible();
    await expect(page.getByRole("link", { name: "Connect it", exact: true })).toHaveAttribute(
      "href",
      "#/tools",
    );
    await expect(week(page).locator("dl")).toHaveCount(0);
  });

  test("it does not repeat the connection card, which is on Tools under Another tool", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
    await expect(page.locator('[data-part="connection-card"]')).toHaveCount(0);
    await expect(page.getByText("Point a tool at pluxy")).toHaveCount(0);
    await expect(page.getByText("Base URL", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Copy", exact: true })).toHaveCount(0);
    await week(page)
      .getByRole("region", { name: "Requests by tool", exact: true })
      .getByRole("link", { name: "Tools", exact: true })
      .click();
    await expect(page.getByRole("heading", { level: 1, name: "Tools" })).toBeVisible();
    await page.getByRole("link", { name: "Another tool", exact: true }).click();
    await expect(
      page.getByRole("region", { name: "Address", exact: true }).locator('[data-part="connection-card"]'),
    ).toContainText(`${core.base}/v1`);
  });

  test("in a small window it is one column: the status line, the quota, then the week", async ({ page }) => {
    await page.setViewportSize({ width: 640, height: 480 });
    await openPanel(page, core);
    await signIn(page, core);
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
    const main = page.locator('[data-part="main"]');
    expect(await main.evaluate((m) => m.scrollWidth <= m.clientWidth)).toBe(true);
    const status = await page.locator('[data-part="home-status"]').boundingBox();
    const quotaBox = await quota(page).boundingBox();
    const weekBox = await week(page).boundingBox();
    expect(status && quotaBox && weekBox).toBeTruthy();
    expect((status?.y ?? 0) < (quotaBox?.y ?? 0)).toBe(true);
    expect((quotaBox?.y ?? 0) + (quotaBox?.height ?? 0) <= (weekBox?.y ?? 0) + 1).toBe(true);
  });

  test("the loading skeleton is one column in a narrow window", async ({ page }) => {
    await page.setViewportSize({ width: 420, height: 700 });
    await openPanel(page, core);
    await signIn(page, core);
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
    let release!: () => void;
    const held = new Promise<void>((r) => {
      release = r;
    });
    await page.route("**/v0/management/accounts", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      await held;
      await route.continue();
    });
    await page.reload();
    const skel = page.locator(".home-skeleton");
    await expect(skel).toBeVisible();
    const cards = skel.locator(".skeleton-card");
    await expect(cards).toHaveCount(2);
    const first = await cards.nth(0).boundingBox();
    const second = await cards.nth(1).boundingBox();
    expect(first && second && second.y >= first.y + first.height - 1).toBe(true);
    const main = page.locator('[data-part="main"]');
    expect(await main.evaluate((m) => m.scrollWidth <= m.clientWidth)).toBe(true);
    release();
    await expect(verdict(page, "Everything is serving.")).toBeVisible();
  });

  test("it reads again every minute, and only while the document is visible", async ({ page }) => {
    const reads: string[] = [];
    page.on("request", (r) => {
      if (new URL(r.url()).pathname.endsWith("/v0/management/usage")) reads.push(r.url());
    });
    await page.clock.install();
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Home");
    await expect.poll(() => reads.length).toBe(1);

    await page.clock.fastForward(61_000);
    await expect.poll(() => reads.length).toBe(2);

    const setVisibility = (state: "hidden" | "visible") =>
      page.evaluate((s) => {
        Object.defineProperty(document, "visibilityState", { value: s, configurable: true });
        document.dispatchEvent(new Event("visibilitychange"));
      }, state);
    await setVisibility("hidden");
    await page.clock.fastForward(180_000);
    expect(reads.length).toBe(2);

    await setVisibility("visible");
    await expect.poll(() => reads.length).toBe(3);
  });
});
