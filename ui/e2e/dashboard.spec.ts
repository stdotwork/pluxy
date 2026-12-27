import { expect, type Page, test } from "@playwright/test";
import { goTo, nav, openPanel, openSomethingElse, signIn, useCore } from "./support";

const quota = (page: Page) => page.locator('[data-part="home-quota"]');
const requests = (page: Page) => page.locator('[data-part="home-requests"]');

test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: "wait" });
});

test.describe("a new install", () => {
  const core = useCore({ firstRun: true });

  test("asks which account to use and offers the next step, with no quota or requests", async ({ page }) => {
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(page.getByRole("heading", { level: 1, name: "Overview", exact: true })).toBeVisible();
    await expect(page.getByText("Which AI account should pluxy use?")).toBeVisible();
    await expect(
      page.getByText("Choose a service below to sign in, then connect a coding tool."),
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "Guided setup", exact: true })).toHaveAttribute(
      "href",
      "#/setup",
    );
    const services = page.getByRole("list", { name: "Your AI services" }).getByRole("link");
    await expect(services).toHaveText([/^Claude/, /^More/]);
    await expect(services.first()).toHaveAttribute("href", "#/add-account?provider=pluxy%2Fclaude");
    await expect(services.last()).toHaveAttribute("href", "#/add-account");
    await expect(quota(page)).toHaveCount(0);
    await expect(requests(page)).toHaveCount(0);
    await expect(page.getByText("Address for tools")).toHaveCount(0);
    await expect(page.getByText("0 requests")).toHaveCount(0);
  });

  test("on a phone, linking from empty Overview opens the join field and Back restores sign-in choices", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    const link = page.getByRole("link", { name: "Use accounts from another computer" });
    await expect(link).toBeInViewport();
    await link.click();
    await expect(page.getByLabel("Join code or address")).toBeFocused();
    await page.goBack();
    await expect(link).toBeInViewport();
    await expect(page.getByRole("link", { name: "Claude Sign in" })).toBeInViewport();
  });

  test("a service on Overview opens Add an account on that AI service, installing it first when it is missing", async ({
    page,
  }) => {
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await page.locator('[data-part="home-start"][data-extension="pluxy/claude"]').click();
    await expect(page).toHaveURL(/#\/add-account\?provider=pluxy%2Fclaude$/);
    await expect(page.getByRole("heading", { level: 1, name: "Add an account" })).toBeVisible();
    await expect(page.getByRole("heading", { level: 2, name: "Install Claude?" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Install and continue", exact: true })).toBeVisible();
  });

  test("names the coding tools core found, when it found some", async ({ page }) => {
    await page.route("**/v0/management/usage/events*", async (route) => {
      const reply = await route.fetch();
      await route.fulfill({ response: reply, json: { ...(await reply.json()), events: [] } });
    });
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
    const tools = page.getByRole("list", { name: "Your tools" }).getByRole("link");
    await expect(tools).toHaveText([/^Claude Code/, /^Codex/]);
    await expect(tools.last()).toHaveAttribute("href", "#/tools/codex");
    const computer = page.getByRole("list", { name: "Computers" }).getByText("This computer");
    await expect(computer).toBeVisible();
    await page.setViewportSize({ width: 320, height: 720 });
    await expect(computer).toHaveCount(0);
    await expect(tools).toHaveText([/^Claude Code/, /^Codex/]);
    await expect(page.getByRole("link", { name: "Claude Sign in" })).toBeInViewport();
    await tools.last().press("Enter");
    await expect(page).toHaveURL(/#\/tools\/codex$/);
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

  test("shows what each service has, and every account with its limits", async ({ page }) => {
    await withLimits(page);
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(page.getByRole("heading", { level: 1, name: "Overview", exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Reload config" })).toHaveCount(0);

    const alpha = quota(page).locator('[data-part="home-provider"]').filter({ hasText: "Alpha" });
    await expect(alpha).toContainText("3 ready");
    const accounts = quota(page).locator('[data-part="home-account"]').filter({ hasNotText: "local-1" });
    await expect(accounts).toHaveCount(3);
    await expect(accounts.getByRole("meter", { name: "5-hour: 58% left", exact: true })).toHaveCount(3);
    await expect(quota(page).getByRole("link", { name: "Add an account", exact: true })).toHaveAttribute(
      "href",
      "#/add-account",
    );
    await expect(quota(page).getByRole("link", { name: "All accounts", exact: true })).toHaveAttribute(
      "href",
      "#/accounts",
    );
    await expect(page.locator('[data-part="connection-card"]')).toHaveCount(0);
    await expect(page.getByText("Point a tool at pluxy")).toHaveCount(0);
  });

  test("the latest requests and today's failures open on Requests", async ({ page }) => {
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(requests(page).getByRole("link", { name: "All requests", exact: true })).toHaveAttribute(
      "href",
      "#/requests",
    );
    await expect(requests(page).locator('[data-part="home-request"]').first()).toHaveAttribute(
      "href",
      /^#\/requests\?trace=/,
    );

    const failed = page.locator('[data-part="home-figure"][data-measure="failed"]');
    await expect(failed.locator("strong")).toHaveText("3");
    await failed.click();
    await expect(nav(page).getByRole("link", { name: "Requests", exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(await page.evaluate(() => location.hash)).toMatch(/^#\/requests\?failed=1/);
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
    const band = page.getByRole("region", { name: "Needs you", exact: true });
    await expect(band.locator('[data-part="account-fix"]')).toHaveCount(2);
    const entry = (id: string) =>
      band.getByRole("listitem").filter({ has: page.getByRole("link", { name: id, exact: true }) });
    await expect(
      entry("shut-out").getByRole("button", { name: "Turn back on: shut-out", exact: true }),
    ).toBeVisible();
    const signInAgain = entry("lapsed").getByRole("link", { name: "Sign in again: lapsed", exact: true });
    await expect(signInAgain).toHaveAttribute("href", "#/accounts/lapsed/sign-in");
    await signInAgain.click();
    await expect(page.getByRole("heading", { level: 1, name: "lapsed", exact: true })).toBeVisible();
  });

  test("with core stopped it shows one pane that says so, and Try again reads again", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await expect(quota(page)).toBeVisible();
    const refuse = (route: { abort: (code: string) => Promise<void> }) => route.abort("connectionrefused");
    await page.route("**/v0/management/**", refuse);
    await page.reload();
    await expect(page.getByRole("heading", { name: "Cannot reach pluxy." })).toBeVisible();
    await expect(page.getByText("Check that pluxy is running, then try again.")).toBeVisible();
    await expect(page.locator('[data-part="state-pane"]')).toHaveCount(1);
    await expect(page.getByText("Could not refresh")).toHaveCount(0);
    await expect(page.getByText("0 ready")).toHaveCount(0);

    await page.unroute("**/v0/management/**", refuse);
    await page.getByRole("button", { name: "Try again", exact: true }).click();
    await expect(quota(page)).toBeVisible();
  });

  test("a refresh that fails keeps the quota and says so once", async ({ page }) => {
    await page.clock.install();
    await openPanel(page, core);
    await signIn(page, core);
    await expect(quota(page)).toBeVisible();
    for (const path of ["accounts", "status", "usage", "usage/events"]) {
      await page.route(`**/v0/management/${path}?*`, (route) => route.abort("connectionrefused"));
      await page.route(`**/v0/management/${path}`, (route) => route.abort("connectionrefused"));
    }
    await page.clock.fastForward(61_000);
    await expect(page.getByText("Could not refresh.")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "Try again", exact: true })).toBeVisible();
    await expect(
      quota(page).locator('[data-part="home-provider"]').filter({ hasText: "Alpha" }),
    ).toBeVisible();
    await expect(quota(page)).toBeVisible();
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
    const today = page.locator('[data-part="home-today"]');
    await expect(today).toContainText("pluxy is not keeping a record of requests.");
    await expect(today.getByRole("link", { name: "Turn it on", exact: true })).toHaveAttribute(
      "href",
      "#/settings/logging",
    );
    await expect(page.locator('[data-part="home-request"]')).toHaveCount(0);
    await expect(page.locator('[data-part="home-figure"]')).toHaveCount(0);
    await today.getByRole("link", { name: "Turn it on", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "History & logs" })).toBeVisible();
    await expect(
      page.getByRole("switch", { name: "Keep a record of requests", exact: true }),
    ).toBeInViewport();
  });

  test("with no requests yet it says so and offers to connect an installed tool", async ({ page }) => {
    await page.route("**/v0/management/usage?*", async (route) => {
      const reply = await route.fetch();
      const body = await reply.json();
      await route.fulfill({
        response: reply,
        json: { ...body, total_requests: 0, success_count: 0, failure_count: 0, models: [], series: [] },
      });
    });
    await page.route("**/v0/management/usage/events*", async (route) => {
      const reply = await route.fetch();
      await route.fulfill({ response: reply, json: { ...(await reply.json()), events: [] } });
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
    await expect(requests(page).locator("p").filter({ hasText: "No requests yet." }).first()).toBeVisible();
    await expect(page.getByRole("link", { name: "Connect Claude Code", exact: true })).toHaveAttribute(
      "href",
      "#/tools",
    );
    await expect(page.locator('[data-part="home-request"]')).toHaveCount(0);
  });

  test("it does not repeat the connection card, which is on Tools under Another tool", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await expect(quota(page)).toBeVisible();
    await expect(page.locator('[data-part="connection-card"]')).toHaveCount(0);
    await expect(page.getByText("Point a tool at pluxy")).toHaveCount(0);
    await expect(page.getByText("Base URL", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Copy", exact: true })).toHaveCount(0);
    await nav(page).getByRole("link", { name: "Tools", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Tools" })).toBeVisible();
    await openSomethingElse(page);
    await page.getByRole("link", { name: "Another tool", exact: true }).click();
    await expect(page.locator('[data-part="connection-card"]')).toContainText(`${core.base}/v1`);
  });

  test("in a small window it is one column: the accounts, then the requests", async ({ page }) => {
    await page.setViewportSize({ width: 640, height: 480 });
    await openPanel(page, core);
    await signIn(page, core);
    await expect(quota(page)).toBeVisible();
    const main = page.locator('[data-part="main"]');
    expect(await main.evaluate((m) => m.scrollWidth <= m.clientWidth)).toBe(true);
    const quotaBox = await quota(page).boundingBox();
    const requestsBox = await requests(page).boundingBox();
    expect(quotaBox && requestsBox).toBeTruthy();
    expect((quotaBox?.y ?? 0) + (quotaBox?.height ?? 0) <= (requestsBox?.y ?? 0) + 1).toBe(true);
  });

  test("the loading skeleton is one column in a narrow window", async ({ page }) => {
    await page.setViewportSize({ width: 420, height: 700 });
    await openPanel(page, core);
    await signIn(page, core);
    await expect(quota(page)).toBeVisible();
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
    await expect(quota(page)).toBeVisible();
  });

  test("it reads again every minute, and only while the document is visible", async ({ page }) => {
    const reads: string[] = [];
    page.on("request", (r) => {
      const { pathname, searchParams } = new URL(r.url());
      if (pathname.endsWith("/v0/management/usage") && !searchParams.has("flows")) reads.push(r.url());
    });
    await page.clock.install();
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Overview");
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
