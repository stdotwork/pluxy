import { expect, type Locator, type Page, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import type { Chain } from "../kit/api/chains";
import type { RoutePlan } from "../kit/api/route";
import type { CoreSettings } from "../kit/api/settings";
import { measureContrast } from "./contrast";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

async function seed(id: string, priority: number) {
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    priority,
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "routing-test-key", label: id },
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
const account = async (id: string) =>
  (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts.find((a) => a.id === id);
const priority = async (id: string) => (await account(id))?.priority ?? 0;
const chains = async () => (await core.mgmt<{ chains: Chain[] }>("GET", "/chains")).body.chains;
const settings = async () => (await core.mgmt<CoreSettings>("GET", "/settings")).body;

const LONG = "route-an-account-whose-name-has-no-place-to-break-and-is-far-too-long-for-a-narrow-window";
test.beforeAll(async () => {
  for (const [id, priority] of [
    ["route-top", 10],
    ["route-middle", 0],
    ["route-bottom", -5],
    ["route-focus", 400],
    ["route-weight", 500],
    ["route-edit", 600],
    ["route-drag", 700],
    ["route-once", 800],
    [LONG, 900],
  ] as const)
    await seed(id, priority);
});

test.beforeEach(async () => {
  await core.mgmt("PATCH", "/settings", {
    routing: {
      strategy: "round-robin",
      session_affinity: { enabled: false },
      disable_cooling: false,
      quota_response_mode: "retryable",
    },
  });
  for (const chain of await chains()) await core.mgmt("DELETE", `/chains/${encodeURIComponent(chain.name)}`);
});

const picture = (page: Page) => page.locator('[data-part="route-picture"]');
const result = (page: Page) => page.locator('[data-part="route-result"]');
const settled = (page: Page) => expect(result(page)).not.toHaveAttribute("aria-busy", "true");

async function open(page: Page) {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Order & fallbacks");
  await expect(picture(page)).toBeVisible();
}

async function openOrder(page: Page, model = "server-error") {
  await open(page);
  await choose(picture(page).getByRole("combobox", { name: "Model", exact: true }), model);
  await expect(result(page)).toBeVisible();
  await settled(page);
}

async function openRules(page: Page) {
  await open(page);
  await page.getByRole("link", { name: "Advanced rules", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Advanced rules" })).toBeVisible();
}

const row = (page: Page, id: string) => page.locator(`[data-part="route-step"][data-account="${id}"]`);
const group = (page: Page, priority: number) =>
  page.locator(`[data-part="tier"][data-priority="${priority}"]`);
const arrow = (page: Page, id: string, direction: "up" | "down") =>
  page.getByRole("button", { name: `Move ${id} ${direction}`, exact: true });
const weightButton = (page: Page, id: string) =>
  page.getByRole("button", { name: `Change ${id}'s weight`, exact: true });
const weightInput = (page: Page, id: string) =>
  page.getByRole("spinbutton", { name: `Change ${id}'s weight`, exact: true });

async function choose(combobox: Locator, option: string) {
  await combobox.click();
  await combobox
    .page()
    .getByRole("option", { name: new RegExp(`^${option.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`) })
    .first()
    .click();
  await expect(combobox).toHaveText(option);
}

async function expectChain(line: Locator, asked: string, steps: [string, string | undefined][]) {
  await expect(line.locator(".fallback-ask")).toHaveText(asked);
  const chips = line.locator(".fallback-chip");
  await expect(chips).toHaveCount(steps.length);
  for (const [i, [model, detail]] of steps.entries()) {
    await expect(chips.nth(i).locator(".fallback-chip-model")).toHaveText(model);
    const shown = chips.nth(i).locator(".fallback-chip-detail");
    if (detail === undefined) await expect(shown).toHaveCount(0);
    else await expect(shown).toHaveText(detail);
  }
}

const accountsRead = (page: Page) =>
  page.waitForResponse((r) => r.url().endsWith("/v0/management/accounts") && r.request().method() === "GET");

test("an account moves up a group and back, keeps keyboard focus, and its priority survives a reload", async ({
  page,
}) => {
  await openOrder(page);
  const read = accountsRead(page);
  await arrow(page, "route-middle", "up").click();
  await expect.poll(async () => priority("route-middle")).toBe(10);
  await read;
  await settled(page);
  await expect(group(page, 10)).toContainText("route-middle");
  await expect(group(page, 10)).toContainText("route-top");
  await expect(arrow(page, "route-middle", "up")).toBeFocused();
  await arrow(page, "route-middle", "down").focus();
  await page.keyboard.press("Enter");
  await expect.poll(async () => priority("route-middle")).toBe(-5);
  await settled(page);
  await expect(group(page, -5)).toContainText("route-middle");
  await expect(arrow(page, "route-middle", "down")).toBeFocused();
  await page.reload();
  await expect(group(page, -5)).toContainText("route-middle");
  await expect(group(page, 10)).not.toContainText("route-middle");
  await core.mgmt("PATCH", "/accounts/route-middle", { priority: 0 });
});

test("an account set in the settings file cannot be moved or weighted, and links to its entry", async ({
  page,
}) => {
  await core.mgmt("PATCH", "/settings", { routing: { strategy: "weighted" } });
  await openOrder(page, "alpha-model");
  const file = row(page, "alpha-1");
  await expect(file).toBeVisible();
  await expect(file.getByRole("button")).toHaveCount(0);
  await expect(file.locator(".rp-grip .icon")).toHaveCount(0);
  const fileLink = file.getByRole("link", { name: "Set in the settings file", exact: true });
  await expect(fileLink).toHaveAttribute("href", "#/settings/config-file?account=alpha-1");
});

test("a sole account of the first group cannot go up and one of the last cannot go down", async ({
  page,
}) => {
  await openOrder(page);
  await expect(arrow(page, LONG, "up")).toBeDisabled();
  await expect(arrow(page, LONG, "up")).toHaveAccessibleDescription("Already first");
  await expect(arrow(page, LONG, "down")).toBeEnabled();
  await expect(arrow(page, "route-bottom", "down")).toBeDisabled();
  await expect(arrow(page, "route-bottom", "down")).toHaveAccessibleDescription("Already last");
  await expect(arrow(page, "route-bottom", "up")).toBeEnabled();
});

test("weight shows only under Spread by weight, saves on Enter once, and Escape cancels", async ({
  page,
}) => {
  await openOrder(page);
  await expect(page.getByRole("button", { name: /^Change .*'s weight$/ })).toHaveCount(0);
  await page.getByText("More ways", { exact: true }).click();
  await page.getByRole("radio", { name: /^Spread by weight/ }).check();
  await expect.poll(async () => (await settings()).routing.strategy).toBe("weighted");
  await expect(weightButton(page, "route-edit")).toHaveText("Weight 1");
  const patches: string[] = [];
  page.on("request", (r) => {
    if (r.method() === "PATCH" && r.url().includes("/accounts/")) patches.push(r.url());
  });
  await weightButton(page, "route-edit").click();
  await weightInput(page, "route-edit").fill("7");
  await expect(page.getByText("It takes 7 shares of the requests. 0 takes none; empty is 1.")).toBeVisible();
  await weightInput(page, "route-edit").press("Escape");
  await expect(weightInput(page, "route-edit")).toHaveCount(0);
  await expect(weightButton(page, "route-edit")).toBeFocused();
  await page.waitForTimeout(300);
  expect(patches).toEqual([]);
  expect((await account("route-edit"))?.weight).toBeUndefined();
  await weightButton(page, "route-once").click();
  await weightInput(page, "route-once").fill("2");
  await weightInput(page, "route-once").press("Enter");
  await expect.poll(async () => (await account("route-once"))?.weight).toBe(2);
  await expect(weightButton(page, "route-once")).toHaveText("Weight 2");
  await settled(page);
  expect(patches).toHaveLength(1);
  await weightButton(page, "route-edit").click();
  await weightInput(page, "route-edit").fill("4");
  expect((await core.mgmt("PATCH", "/accounts/route-once", { label: "Renamed" })).status).toBe(200);
  await expect(row(page, "route-once")).toContainText("Renamed");
  await expect(weightInput(page, "route-edit")).toHaveValue("4");
  await settled(page);
  await arrow(page, "route-edit", "down").click();
  await expect.poll(async () => (await account("route-edit"))?.weight).toBe(4);
  await expect.poll(async () => (await account("route-edit"))?.priority).toBeLessThan(600);
  await page.getByRole("button", { name: "Undo", exact: true }).click();
  await expect.poll(() => priority("route-edit")).toBe(600);
  expect((await account("route-edit"))?.weight).toBe(4);
  await weightButton(page, "route-edit").click();
  await weightInput(page, "route-edit").fill("");
  await weightInput(page, "route-edit").press("Enter");
  await expect.poll(async () => (await account("route-edit"))?.weight).toBeUndefined();
});

test("keyboard focus stays on the same account's button after a move, and the weight field takes typing at once", async ({
  page,
}) => {
  await core.mgmt("PATCH", "/settings", { routing: { strategy: "weighted" } });
  await openOrder(page);
  const down = arrow(page, "route-focus", "down");
  await down.focus();
  const read = accountsRead(page);
  await page.keyboard.press("Enter");
  await expect.poll(async () => (await account("route-focus"))?.priority).toBeLessThan(400);
  await read;
  await settled(page);
  await expect(down).toBeEnabled();
  await expect(down).toBeFocused();
  await weightButton(page, "route-focus").focus();
  await page.keyboard.press("Enter");
  await weightInput(page, "route-focus").fill("5");
  await page.keyboard.press("Enter");
  await expect.poll(async () => (await account("route-focus"))?.weight).toBe(5);
  await expect(weightButton(page, "route-focus")).toBeFocused();
});

test("keyboard focus follows the moved account when the order redrew just before the key press", async ({
  page,
}) => {
  await openOrder(page);
  const before = await priority("route-weight");
  const down = arrow(page, "route-weight", "down");
  await down.focus();
  const read = accountsRead(page);
  await row(page, "route-weight").evaluate(async (el) => {
    const handle = el.querySelector(".rp-grip") as HTMLElement;
    const redrawn = () => new Promise<void>((resolve) => queueMicrotask(() => queueMicrotask(resolve)));
    const pointer = { bubbles: true, button: 0, pointerId: 7, isPrimary: true, pointerType: "mouse" };
    handle.dispatchEvent(new PointerEvent("pointerdown", pointer));
    await redrawn();
    window.dispatchEvent(new PointerEvent("pointerup", pointer));
    await redrawn();
    (document.activeElement as HTMLElement).click();
  });
  await expect.poll(async () => priority("route-weight")).toBeLessThan(before);
  await read;
  await settled(page);
  await expect(down).toBeFocused();
});

test("under one, then the next, a row dragged between two others lands there, and Undo puts it back", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 1100 });
  await core.mgmt("PATCH", "/settings", { routing: { strategy: "fill-first" } });
  await openOrder(page);
  const ids = () =>
    result(page)
      .locator('[data-part="route-step"]')
      .evaluateAll((rows) => rows.map((r) => r.getAttribute("data-account")));
  const before = await ids();
  const to = before.indexOf("route-focus");
  await row(page, "route-middle")
    .locator(".rp-grip")
    .dragTo(row(page, "route-focus"), {
      targetPosition: { x: 40, y: 4 },
    });
  const wanted = before.filter((id) => id !== "route-middle");
  wanted.splice(to, 0, "route-middle");
  await expect.poll(ids).toEqual(wanted);
  await page.getByRole("button", { name: "Undo", exact: true }).click();
  await expect.poll(ids).toEqual(before);
});

test("a row dragged onto a group joins it", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 1100 });
  await openOrder(page);
  await row(page, "route-drag").locator(".rp-grip").dragTo(group(page, 10));
  await expect.poll(async () => (await account("route-drag"))?.priority).toBe(10);
  await settled(page);
  await expect(group(page, 10)).toContainText("route-drag");
});

test("a fallback is made with its own model first, steps reordered, saved, read back and removed after a question", async ({
  page,
}) => {
  await open(page);
  await expect(page.getByText("No fallbacks yet. When every account for a model is out")).toBeVisible();
  await page.getByRole("button", { name: "+ Add a fallback", exact: true }).click();
  await page.getByLabel("When a tool asks for").fill("fake-model");
  await expect(page.getByRole("combobox", { name: "Model, step 1", exact: true })).toHaveValue("fake-model");
  await expect(page.getByRole("combobox", { name: "Provider, step 1", exact: true })).toHaveText(
    "Any provider",
  );
  await page.getByRole("combobox", { name: "Model, step 2", exact: true }).fill("server-error");
  await expect(page.getByRole("combobox", { name: "Provider, step 2", exact: true })).toHaveText("Alpha");
  await expect(page.getByText("Only some accounts", { exact: true }).first()).toBeVisible();
  await page.getByRole("button", { name: "Move step 2 up", exact: true }).click();
  await expect(page.getByRole("combobox", { name: "Model, step 1", exact: true })).toHaveValue(
    "server-error",
  );
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.locator('[data-part="fallback-editor"]')).toHaveCount(0);
  const line = page.locator('[data-part="fallback"]');
  await expect(line).toContainText("fake-model");
  await expectChain(line, "fake-model", [
    ["server-error", "Alpha"],
    ["fake-model", undefined],
  ]);
  expect(await chains()).toEqual([
    {
      name: "fake-model",
      steps: [{ model: "server-error", provider: "test/alpha" }, { model: "fake-model" }],
    },
  ]);
  await page.reload();
  await expectChain(page.locator('[data-part="fallback"]'), "fake-model", [
    ["server-error", "Alpha"],
    ["fake-model", undefined],
  ]);
  await page.getByRole("button", { name: "Edit the fallback for fake-model", exact: true }).click();
  await expect(page.locator('[data-part="fallback"][data-open] [data-part="fallback-editor"]')).toBeVisible();
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(page.locator('[data-part="fallback-editor"]')).toHaveCount(0);
  await page.getByRole("button", { name: "Remove the fallback for fake-model…", exact: true }).click();
  await expect(
    page.getByText(
      "Remove the fallback for fake-model? Requests for fake-model go back to its own accounts only.",
    ),
  ).toBeVisible();
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  expect(await chains()).toHaveLength(1);
  await page.getByRole("button", { name: "Remove the fallback for fake-model…", exact: true }).click();
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(page.getByText("No fallbacks yet. When every account for a model is out")).toBeVisible();
  expect(await chains()).toEqual([]);
});

test("core's refusal of a fallback shows its message and leaves the editor open", async ({ page }) => {
  await open(page);
  await page.getByRole("button", { name: "+ Add a fallback", exact: true }).click();
  await page.getByLabel("When a tool asks for").fill("no-such-model");
  await page.getByRole("combobox", { name: "Model, step 2", exact: true }).fill("also-missing");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(
    page.getByRole("alert").filter({
      hasText:
        "pluxy could not save this fallback: step 1, no-such-model: no account serves it. Pick a model your accounts serve (Tools › Models lists them), or add an account that serves it first.",
    }),
  ).toBeVisible();
  await expect(page.locator('[data-part="fallback-editor"]')).toBeVisible();
  expect(await chains()).toEqual([]);
});

test("the editor refuses a missing step model before it asks core", async ({ page }) => {
  await open(page);
  let puts = 0;
  page.on("request", (r) => {
    if (r.method() === "PUT" && r.url().includes("/chains/")) puts++;
  });
  await page.getByRole("button", { name: "+ Add a fallback", exact: true }).click();
  await page.getByLabel("When a tool asks for").fill("fake-model");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("alert")).toHaveText("Each step needs a model.");
  expect(puts).toBe(0);
});

test("a settings file that cannot hold fallbacks gets the config.yaml notice, from core's refusal", async ({
  page,
}) => {
  await page.route("**/v0/management/chains/*", (route) =>
    route.request().method() === "PUT"
      ? route.fulfill({
          status: 409,
          contentType: "application/json",
          body: JSON.stringify({
            error: { code: "conflict", message: "a config.yaml cannot hold fallback chains" },
          }),
        })
      : route.fallback(),
  );
  await open(page);
  await page.getByRole("button", { name: "+ Add a fallback", exact: true }).click();
  await page.getByLabel("When a tool asks for").fill("fake-model");
  await page.getByRole("combobox", { name: "Model, step 2", exact: true }).fill("server-error");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(
    page.getByText("pluxy's settings file is CLIProxyAPI's config.yaml, which cannot hold fallbacks."),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "+ Add a fallback" })).toHaveCount(0);
});

test("a settings file that is a config.yaml shows the notice at once", async ({ page }) => {
  await page.route("**/v0/management/config", (route) =>
    route.request().method() === "GET"
      ? route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ format: "yaml", hash: "x", content: "" }),
        })
      : route.fallback(),
  );
  await open(page);
  await expect(page.getByText("Move it to pluxy's own format with pluxy import cpa")).toBeVisible();
  await expect(page.getByRole("button", { name: "+ Add a fallback" })).toHaveCount(0);
});

test("the way pluxy chooses is one choice, saved at once and kept", async ({ page }) => {
  await open(page);
  const soonest = page.getByRole("radio", { name: /^Use the one with most to spare/ });
  await expect(page.getByRole("radio", { name: /^Spread evenly/ })).toBeChecked();
  await soonest.check();
  await expect.poll(async () => (await settings()).routing.strategy).toBe("soonest-reset");
  await page.getByRole("switch", { name: /^Keep a conversation on one account/ }).click();
  await expect.poll(async () => (await settings()).routing.session_affinity.enabled).toBe(true);
  await page.reload();
  await expect(soonest).toBeChecked();
});

test("More is closed at first; a rule saves at once, and a refused one goes back with core's message", async ({
  page,
}) => {
  await openRules(page);
  const more = page.locator("details.setting-more");
  await expect(more).not.toHaveAttribute("open", "");
  await expect(page.getByRole("spinbutton", { name: "Accounts to try per round", exact: true })).toBeHidden();
  const rest = page.getByRole("switch", { name: "Rest an account after it fails" });
  await expect(rest).toBeChecked();
  await rest.click();
  await expect.poll(async () => (await settings()).routing.disable_cooling).toBe(true);
  await rest.click();
  await expect.poll(async () => (await settings()).routing.disable_cooling).toBe(false);
  await page.getByRole("switch", { name: "Show tools when a limit resets" }).click();
  await expect.poll(async () => (await settings()).routing.quota_response_mode).toBe("usage-limit");
  await page.route("**/v0/management/settings", (route) =>
    route.request().method() === "PATCH"
      ? route.fulfill({
          status: 400,
          contentType: "application/json",
          body: JSON.stringify({ error: { code: "invalid", message: "core would not take that" } }),
        })
      : route.fallback(),
  );
  await rest.click();
  await expect(page.getByRole("alert").filter({ hasText: "core would not take that" })).toBeVisible();
  await expect(rest).toBeChecked();
  expect((await settings()).routing.disable_cooling).toBe(false);
});

test("a rule's switch shows the rule's name once, so its sentence keeps the row's width", async ({
  page,
}) => {
  await openRules(page);
  await page.locator("details.setting-more summary").click();
  const rules = page.locator('[data-part="setting-row"]:has(.switch)');
  await expect(rules).not.toHaveCount(0);
  const sizes = await rules.evaluateAll((items) =>
    items.map((item) => ({
      name: item.querySelector(".setting-name")?.textContent ?? "",
      row: item.getBoundingClientRect().width,
      about: item.querySelector(".setting-about")?.getBoundingClientRect().width ?? 0,
      label: item.querySelector(".switch .label")?.getBoundingClientRect().width ?? 0,
    })),
  );
  for (const s of sizes) {
    expect(s.label, s.name).toBeLessThanOrEqual(1);
    expect(s.about, s.name).toBeGreaterThan(s.row / 2);
  }
  for (const s of sizes) await expect(page.getByRole("switch", { name: s.name, exact: true })).toBeVisible();
});

test("a number rule checks itself and saves on Enter", async ({ page }) => {
  await openRules(page);
  await page.locator("details.setting-more summary").click();
  const perRound = page.getByRole("spinbutton", { name: "Accounts to try per round", exact: true });
  await perRound.fill("-3");
  await perRound.press("Enter");
  await expect(page.getByText("Enter 0 or more.")).toBeVisible();
  await expect(perRound).toHaveValue("-3");
  await perRound.fill("2");
  await perRound.press("Enter");
  await expect.poll(async () => (await settings()).routing.max_accounts).toBe(2);
});

for (const appearance of ["light", "dark"] as const) {
  test(`under a stale notice, words keep 4.5:1 contrast while only bars and marks fade (${appearance})`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: appearance });
    let failAccounts = false;
    const reset = Math.floor(Date.now() / 1000) + 7200;
    const quota = {
      plan: "Test plan",
      limits: [
        { id: "5h", window_seconds: 5 * 3600, used_percent: 50, resets_at: reset },
        { id: "wk", window_seconds: 7 * 86400, used_percent: 90, resets_at: reset + 86400 },
      ],
    };
    await page.route("**/v0/management/accounts/stale-warn/quota*", (route) =>
      failAccounts
        ? route.fulfill({ status: 502, json: { error: { code: "unavailable", message: "refresh failed" } } })
        : route.fulfill({ json: { quota } }),
    );
    await page.route("**/v0/management/accounts", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      if (failAccounts) {
        return route.fulfill({
          status: 500,
          contentType: "application/json",
          body: JSON.stringify({ error: { code: "internal", message: "refresh failed" } }),
        });
      }
      const now = new Date().toISOString();
      return route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          accounts: [
            {
              id: "stale-warn",
              label: "stale-warn",
              source: "login",
              state: "active",
              priority: 10,
              refreshable: false,
              extension: "test/alpha",
              quota: { fetched_at: now, quota },
            },
            {
              id: "stale-ok",
              label: "stale-ok",
              source: "login",
              state: "active",
              priority: 0,
              refreshable: false,
              extension: "test/alpha",
            },
          ],
        }),
      });
    });
    await page.route("**/v0/management/route?*", (route) =>
      route.fulfill({
        json: {
          model: "alpha-model",
          strategy: "round-robin",
          affinity: false,
          order: ["stale-warn", "stale-ok"].map((id, i) => ({
            id,
            account: id,
            provider: "test/alpha",
            model: "alpha-model",
            priority: 10 - i * 10,
            pick: "round-robin",
          })),
          left_out: [],
        },
      }),
    );
    await openOrder(page);
    await expect(page.getByRole("meter", { name: /: 10% left$/ })).toBeVisible();
    failAccounts = true;
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    await expect(page.locator('[data-part="refresh-notice"]')).toContainText(
      /^Could not refresh accounts.*quota for stale-warn/,
    );
    await expect(page.getByRole("meter", { name: /: 10% left$/ })).toBeVisible();

    const textParts = page.locator(
      [
        ".rp-answer",
        ".rp-group-head",
        ".rp-why",
        ".rp-ends p",
        ".rp-row .b-meter-value",
        ".rp-row .b-meter-reset",
        ".rs-about",
        ".refresh-notice-text",
        ".refresh-notice-kept",
      ].join(", "),
    );
    const measured = await measureContrast(textParts);
    const texts = await textParts.allTextContents();
    expect(measured.length).toBeGreaterThanOrEqual(6);
    const low = measured
      .map((m, i) => ({ text: texts[i]?.trim().slice(0, 30), ...m }))
      .filter((m) => m.ratio < 4.5)
      .map((m) => `"${m.text}": ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
    expect(low).toEqual([]);

    expect(
      await page.evaluate(() => ({
        rows: getComputedStyle(document.querySelector(".rp-rows") as Element).opacity,
        meter: getComputedStyle(document.querySelector(".rp-rows .b-meter-bar") as Element).opacity,
      })),
    ).toEqual({ rows: "1", meter: "0.6" });
  });
}

for (const size of [
  { width: 640, height: 480 },
  { width: 1100, height: 760 },
  { width: 1280, height: 800 },
]) {
  test(`nothing scrolls sideways at ${size.width} by ${size.height}, with a long name and the editor open`, async ({
    page,
  }) => {
    await page.setViewportSize(size);
    await core.mgmt("PATCH", "/settings", { routing: { strategy: "weighted" } });
    await openOrder(page);
    await page.getByRole("button", { name: "+ Add a fallback", exact: true }).click();
    await page.getByRole("button", { name: "+ Add a step", exact: true }).click();
    await choose(page.getByRole("combobox", { name: "Provider, step 1", exact: true }), "Alpha");
    await expect(page.getByText("Only some accounts", { exact: true }).first()).toBeVisible();
    const hint = row(page, "route-edit").locator(".rp-why");
    const lines = await hint.evaluate(
      (el) => el.clientHeight / Number.parseFloat(getComputedStyle(el).lineHeight),
    );
    expect(lines).toBeLessThanOrEqual(3);
    const overflow = await page.evaluate(() =>
      [
        document.documentElement,
        ...document.querySelectorAll("main, .routing-main, .rp, .rs, .fallback-editor"),
      ].map((el) => el.scrollWidth - el.clientWidth),
    );
    expect(
      overflow.every((n) => n <= 0),
      `sideways overflow: ${overflow}`,
    ).toBe(true);
    const box = await arrow(page, LONG, "down").boundingBox();
    expect(Math.min(box?.width ?? 0, box?.height ?? 0)).toBeGreaterThanOrEqual(24);
    await expect(row(page, LONG).locator(".rp-name")).toHaveAttribute("title", LONG);
    await expect(row(page, LONG).locator(".rp-name")).toBeVisible();
  });
}

const routeRows = (page: Page) => picture(page).locator('[data-part="route-step"]');
const answer = (page: Page) => picture(page).locator(".rp-answer");
const inOrder = (page: Page) =>
  picture(page)
    .locator('[data-part="route-step"][data-kind="in"]')
    .evaluateAll((rows) => rows.map((r) => r.getAttribute("data-account")));

async function askAbout(page: Page, model: string) {
  const more = picture(page).getByText("Ask about another name, account or conversation");
  if (!(await picture(page).getByLabel("Model name", { exact: true }).isVisible())) await more.click();
  const field = picture(page).getByLabel("Model name", { exact: true });
  await field.fill(model);
  await field.press("Tab");
  await expect(result(page)).toBeVisible();
}

test("the picture lists the accounts a request would try in core's order, and a chosen account narrows it", async ({
  page,
}) => {
  await openOrder(page);
  const route = await core.mgmt<RoutePlan>("GET", "/route?model=server-error");
  const ids = route.body.order.map((s) => s.id);
  expect(ids.length).toBeGreaterThan(1);
  await expect.poll(() => inOrder(page)).toEqual(ids);
  await expect(answer(page)).toHaveText(`Goes to ${ids[0]} first, then ${ids.length - 1} more accounts.`);
  await expect(picture(page).getByRole("link", { name: ids[0], exact: true }).first()).toHaveAttribute(
    "href",
    `#/accounts/${encodeURIComponent(ids[0] ?? "")}`,
  );
  await askAbout(page, "server-error");
  const account = picture(page).getByRole("combobox", { name: "Account", exact: true });
  await choose(account, "route-top");
  await expect.poll(() => inOrder(page)).toEqual(["route-top"]);
  await expect(routeRows(page).first()).toContainText("The account you picked");
  await choose(account, "Any account");
  await askAbout(page, "no-such-model");
  await expect(answer(page)).toContainText("No account offers no-such-model.");
  await expect(answer(page).getByRole("link", { name: "Models", exact: true })).toHaveAttribute(
    "href",
    "#/models",
  );
});

test.describe("in a pool with accounts out", () => {
  test.describe.configure({ timeout: 300_000 });
  const pool = useCore({ pool: true });

  const openPool = async (page: Page, model: string) => {
    await openPanel(page, pool);
    await signIn(page, pool);
    await goTo(page, "Order & fallbacks");
    await choose(picture(page).getByRole("combobox", { name: "Model", exact: true }), model);
    await expect(result(page)).toBeVisible();
  };
  const fits = async (page: Page, name: string) => {
    for (const size of [
      { width: 1280, height: 1400 },
      { width: 390, height: 2000 },
    ])
      for (const colorScheme of ["light", "dark"] as const) {
        await page.setViewportSize(size);
        await page.emulateMedia({ colorScheme });
        const overflow = await picture(page).evaluate((el) => el.scrollWidth - el.clientWidth);
        expect(overflow, `sideways overflow at ${size.width}`).toBeLessThanOrEqual(0);
        await picture(page).screenshot({
          path: test.info().outputPath(`${name}-${size.width}-${colorScheme}.png`),
          animations: "disabled",
        });
      }
  };

  test("the picture says where a request goes, why the others wait, and fits narrow and wide in both themes", async ({
    page,
  }) => {
    for (const id of ["work-max", "home-max"])
      expect((await pool.mgmt("GET", `/accounts/${id}/quota`)).status).toBe(200);
    await openPool(page, "claude-demo-sonnet");
    const route = await pool.mgmt<RoutePlan>("GET", "/route?model=claude-demo-sonnet");
    const ids = route.body.order.map((s) => s.id);
    expect([...ids].sort()).toEqual(["home-max", "work-max"]);
    await expect.poll(() => inOrder(page)).toEqual(ids);
    await expect(answer(page)).toHaveText(
      `Goes to ${ids[0] === "work-max" ? "Work" : "Home"} first, then 1 more account.`,
    );
    const work = row(page, "work-max");
    await expect(work.locator('[data-part="plan-pill"]')).toContainText("Ultra");
    await expect(work.locator('[data-part="account-window"]')).toContainText("5-hour");
    await expect(row(page, "side-pro")).toContainText(/Limit used up, back .*\d/);
    await expect(row(page, "claude-team")).toContainText("Turned off");
    await expect(picture(page).locator('[data-part="route-aside"][data-account="claude-key"]')).toContainText(
      "Kept aside: paid per use",
    );
    await fits(page, "route-picture");
  });

  test("a model goes on to the API key once its owner says so, and the picture shows it", async ({
    page,
  }) => {
    await openPool(page, "claude-demo-haiku");
    await picture(page).getByRole("button", { name: "Then use Claude API key", exact: true }).click();
    await expect(picture(page)).toContainText(
      "claude-demo-haiku requests go to Claude API key, which is paid per use",
    );
    await picture(page).getByRole("button", { name: "Use it", exact: true }).click();
    await expect(picture(page)).toContainText("When those are out: claude-demo-haiku on Claude (API keys)");
    await expect(row(page, "claude-key")).toHaveAttribute("data-kind", "in");
    await picture(page).getByRole("button", { name: "Change the fallback", exact: true }).click();
    await expect(page.locator('[data-part="fallback-editor"]')).toBeInViewport();
  });

  test("a chain, a cut on tries and warnings draw in steps, with the stop and each warning in place", async ({
    page,
  }) => {
    const soon = new Date(Date.now() + 20 * 60_000).toISOString();
    const reply: RoutePlan = {
      model: "claude-demo-sonnet",
      strategy: "round-robin",
      decided_by: "acme/pacer",
      affinity: false,
      tries_at_most: 3,
      chain: [{ model: "claude-demo-sonnet" }, { model: "gpt-demo-large", provider: "demo/codex" }],
      order: [
        {
          id: "work-max",
          name: "Work",
          account: "acc_1",
          provider: "demo/claude",
          model: "claude-demo-sonnet",
          priority: 10,
          pick: "round-robin",
          step: 1,
          check: true,
        },
        {
          id: "home-max",
          name: "Home",
          account: "acc_2",
          provider: "demo/claude",
          model: "claude-demo-sonnet",
          priority: 10,
          pick: "round-robin",
          step: 1,
        },
        {
          id: "codex-pro",
          name: "Main",
          account: "acc_3",
          provider: "demo/codex",
          model: "gpt-demo-large",
          priority: 10,
          pick: "first",
          step: 2,
          via: { prefix: "team" },
          extension: { state: "crashed", until: soon },
        },
        {
          id: "codex-plus",
          name: "Spare",
          account: "acc_4",
          provider: "demo/codex",
          model: "gpt-demo-large",
          priority: 0,
          pick: "backup",
          step: 2,
        },
      ],
      left_out: [
        {
          id: "side-pro",
          name: "Side project",
          account: "acc_5",
          provider: "demo/claude",
          model: "claude-demo-sonnet",
          step: 1,
          state: "cooling",
          reason: "cooling",
          why: "rate limited",
          until: soon,
        },
        {
          id: "gemini-free",
          name: "Personal",
          account: "acc_6",
          provider: "demo/gemini",
          step: 2,
          state: "ok",
          reason: "not_in_step",
          rule: "2",
        },
      ],
      providers_off: [{ provider: "demo/kimi", state: "turned_off", accounts: ["k1", "k2"] }],
    };
    await page.route("**/v0/management/route?*", (route) => route.fulfill({ json: reply }));
    await openPool(page, "claude-demo-sonnet");
    await expect(answer(page)).toHaveText("Goes to Work first, then 2 more accounts, fallback included.");
    await expect(picture(page).locator(".rp-step")).toHaveText([
      "First: claude-demo-sonnet",
      "When those are out: gpt-demo-large on ChatGPT (Codex)",
    ]);
    await expect(picture(page).locator('[data-part="route-stop"]')).toContainText(
      "A request stops here: it tries at most 3 accounts.",
    );
    await expect(row(page, "codex-plus")).toHaveAttribute("data-beyond", "");
    await expect(row(page, "work-max")).toContainText("On trial");
    await expect(row(page, "side-pro")).toContainText("Resting until");
    await expect(row(page, "codex-pro")).toContainText("ChatGPT (Codex): Crashed");
    await expect(row(page, "codex-pro")).toContainText("sent as gpt-demo-large, without its team/ prefix");
    await expect(picture(page)).toContainText("acme/pacer picks among the first group");
    await expect(picture(page)).toContainText("Kimi Code is turned off, so its 2 accounts aren't counted.");
    await fits(page, "route-picture-states");
  });

  test("an account picked that cannot take the model says so, and why", async ({ page }) => {
    await openPool(page, "gpt-demo-mini");
    await askAbout(page, "gpt-demo-mini");
    await choose(picture(page).getByRole("combobox", { name: "Account", exact: true }), "Old laptop");
    await expect(answer(page)).toHaveText("Old laptop can't take this request right now.");
    await expect(row(page, "codex-old")).toContainText("Needs you to sign in again");
  });
});

test("a conflicting weight edit cannot overwrite another page's saved weight", async ({ page }) => {
  const id = "route-weight";
  const path = `/accounts/${id}`;
  await core.mgmt("PATCH", "/settings", { routing: { strategy: "weighted" } });
  await openOrder(page);
  await weightButton(page, id).click();
  const input = weightInput(page, id);
  await input.fill("7");
  expect((await core.mgmt("PATCH", path, { weight: 13 })).status).toBe(200);
  const sent = page.waitForResponse((r) => r.url().endsWith(path) && r.request().method() === "PATCH");
  await input.press("Enter");
  expect((await sent).status()).toBe(409);
  await expect(weightButton(page, id)).toHaveText("Weight 13");
  expect((await account(id))?.weight).toBe(13);
  await core.mgmt("PATCH", path, { weight: null });
});

test("a partial move can undo its saved priorities without touching the conflicting account", async ({
  page,
}) => {
  const group = ["route-edit", "route-weight", "route-focus"];
  const previous = await Promise.all(group.map(priority));
  const set = async (id: string, value: number) =>
    expect((await core.mgmt("PATCH", `/accounts/${id}`, { priority: value })).status).toBe(200);
  for (const id of group) await set(id, 950);
  await core.mgmt("PATCH", "/settings", { routing: { strategy: "fill-first" } });
  await openOrder(page);
  const rows = await picture(page)
    .locator('[data-part="route-step"]')
    .evaluateAll((items) => items.map((row) => row.getAttribute("data-account")));
  const [first, , third] = rows.filter((id): id is string => !!id && group.includes(id));
  if (!first || !third) throw new Error("missing group");
  const path = `/accounts/${third}`;
  await page.route(
    `**/v0/management${path}`,
    async (route) => {
      if (route.request().method() === "PATCH") await set(third, 990);
      await route.continue();
    },
    { times: 1 },
  );
  const reply = page.waitForResponse((r) => r.url().endsWith(path) && r.request().method() === "PATCH");
  await arrow(page, third, "up").click();
  expect((await reply).status()).toBe(409);
  expect(await priority(first)).toBe(952);
  const partial = page.getByRole("status").filter({ hasText: "Only part of the order changed" });
  await partial.getByRole("button", { name: "Undo" }).click();
  await expect.poll(() => priority(first)).toBe(950);
  expect(await priority(third)).toBe(990);
  for (const [i, id] of group.entries()) await set(id, previous[i] ?? 0);
});
