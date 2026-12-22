import { expect, type Page, test } from "@playwright/test";
import { goTo, nav, openPanel, signIn, useCore } from "./support";

const quota = (page: Page) => page.locator('[data-part="home-quota"]');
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

  test("shows the quota by provider with when it comes back, and the week", async ({ page }) => {
    await withLimits(page);
    await openPanel(page, core, "/panel/#/home");
    await signIn(page, core);
    await expect(page.getByRole("heading", { level: 1, name: "Home", exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Reload config" })).toHaveCount(0);

    const alpha = quota(page).locator('[data-part="home-provider"]').filter({ hasText: "Alpha" }).first();
    await expect(alpha).toContainText("3 accounts");
    await expect(alpha.getByRole("meter", { name: "5-hour: 58% left", exact: true })).toBeVisible();
    await expect(alpha.getByRole("meter", { name: "Weekly: 93% left", exact: true })).toBeVisible();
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

  test("the week shows requests, what went through, the requests by tool, and why requests failed", async ({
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

    const tools = card.getByRole("region", { name: "By tool", exact: true });
    await expect(tools.getByRole("link").first()).toHaveAttribute("href", /^#\/requests\?key=/);

    const why = card.getByRole("region", { name: "Failed", exact: true });
    const failure = why.getByRole("link", { name: /server-error/ });
    await expect(failure.locator(".ha-row-name")).toHaveText("Provider error · server-error");
    await expect(failure.locator(".ha-row-count")).toHaveText("3");
    await expect(failure).toHaveAttribute("href", "#/requests?failed=1&reason=upstream&model=server-error");
    const all = why.getByRole("link", { name: /^All failed requests/ });
    await expect(all.locator(".ha-row-count")).toHaveText("3");
    await expect(all).toHaveAttribute("href", "#/requests?failed=1");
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
    await expect(quota(page)).toBeVisible();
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
      quota(page).locator('[data-part="home-provider"]').filter({ hasText: "Alpha" }).first(),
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
    await expect(
      week(page).locator("p").filter({ hasText: "pluxy is not keeping a record of requests." }).first(),
    ).toBeVisible();
    await expect(week(page).getByRole("link", { name: "Turn it on", exact: true })).toHaveAttribute(
      "href",
      "#/settings/logging",
    );
    await expect(week(page).locator("dl")).toHaveCount(0);
    await expect(week(page).getByRole("region", { name: "Failed", exact: true })).toHaveCount(0);
    await week(page).getByRole("link", { name: "Turn it on", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Logs & history" })).toBeVisible();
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
    await expect(week(page).locator("p").filter({ hasText: "No requests yet." }).first()).toBeVisible();
    await expect(page.getByRole("link", { name: "Connect Claude Code", exact: true })).toHaveAttribute(
      "href",
      "#/tools",
    );
    await expect(week(page).locator("dl")).toHaveCount(0);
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
    await page.getByRole("link", { name: "Another tool", exact: true }).click();
    await expect(page.locator('[data-part="connection-card"]')).toContainText(`${core.base}/v1`);
  });

  test("in a small window it is one column: the quota, then the week", async ({ page }) => {
    await page.setViewportSize({ width: 640, height: 480 });
    await openPanel(page, core);
    await signIn(page, core);
    await expect(quota(page)).toBeVisible();
    const main = page.locator('[data-part="main"]');
    expect(await main.evaluate((m) => m.scrollWidth <= m.clientWidth)).toBe(true);
    const quotaBox = await quota(page).boundingBox();
    const weekBox = await week(page).boundingBox();
    expect(quotaBox && weekBox).toBeTruthy();
    expect((quotaBox?.y ?? 0) + (quotaBox?.height ?? 0) <= (weekBox?.y ?? 0) + 1).toBe(true);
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
