import { expect, type Page, test } from "@playwright/test";
import type { DevicesReply, LinkStatus } from "../kit/api/devices";
import { closeSettings, goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

const HOME = "Marions-Homeserver";
const HERE = "Marions-Laptop";
const TWINS = ["Marions-Pine", "Marions-Alpine"];
const ASKING = "Marions-Studio";
const REPLACED = "Marions-Attic";
const NEARBY = "Marions-Kitchen";
const PEER = "Marions-Printer";
const RAW = /marion|homeserver|(?<!data-kind=)laptop|pine|studio|attic|kitchen|printer/i;
const HOME_AT = "http://marions-homeserver.tail.lab:7589";
const LENT = [
  { id: "marions-lent-api", name: "Marions-Work-Key", why: "Marions-Work-Key is an API key" },
  { id: "marions-old-key" },
];
const REFUSED = `routing is managed on your home ${HOME} while this pluxy is linked to it: change it there`;

const id = (start: string) => start.padEnd(32, "0");
const now = () => new Date().toISOString();

const none: LinkStatus = { state: "none", core_id: id("c0"), name: HERE };
const homeAt = { core_id: id("d0"), name: HOME, address: HOME_AT, version: "1.4.0" };
const LACKS = [
  { id: "pluxy/codex", state: "unavailable" },
  { id: "pluxy/gemini", state: "needs_ok" },
];
const linked: LinkStatus = {
  ...none,
  state: "linked",
  connection: "online",
  linked_at: now(),
  since: now(),
  home: homeAt,
  providers: LACKS,
  addresses: [
    { url: HOME_AT, kind: "tailnet", in_use: true },
    { url: "http://192.168.1.20:7589", kind: "home", error: `${HOME} did not answer` },
  ],
};

const devices: Partial<DevicesReply> = {
  accounts: LENT.map(({ id }) => ({ id, lent: true })),
  devices: TWINS.map((name, i) => ({
    id: id(`${i + 1}abcde`),
    name,
    os: "darwin",
    version: "1.3.0",
    match: "one-two-three",
    linked_at: now(),
    online: i === 0,
    since: now(),
    last_seen: now(),
    address: `${name.toLowerCase()}.tail.lab`,
    missing_providers: ["pluxy/codex"],
    providers: i === 0 ? LACKS : undefined,
    limited_to: [],
  })),
  requests: [
    {
      id: "ask",
      core_id: id("e0"),
      name: ASKING,
      match: "four-five-six",
      address: `${ASKING.toLowerCase()}.tail.lab`,
      replaces: REPLACED,
      asked_at: now(),
      expires_at: new Date(Date.now() + 600_000).toISOString(),
    },
  ],
};

async function answer(page: Page, path: string, change: (body: Record<string, unknown>) => unknown) {
  await page.route(`**/v0/management${path}`, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    await route.fulfill({ response, json: change(await response.json()) });
  });
}

test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" }));

const asDevice = (page: Page, link: LinkStatus) => answer(page, "/link", () => link);
const asHome = async (page: Page) => {
  await answer(page, "/link", () => none);
  const home = structuredClone(devices);
  await answer(page, "/devices", (body) => ({ ...body, ...home }));
  const first = home.devices?.[0];
  if (!first) throw new Error("Missing linked computer");
  return first;
};

const shown = (page: Page) =>
  page.evaluate(() => {
    const typed = new Set(["value", "href", "src"]);
    const attributes = [...document.querySelectorAll("body, body *")].flatMap((el) =>
      [...el.attributes].filter((a) => !typed.has(a.name)).map((a) => `${a.name}=${a.value}`),
    );
    return [document.title, document.body.textContent ?? "", ...attributes].join("\n");
  });

async function expectShown(page: Page, name: string) {
  await expect.poll(() => shown(page), `"${name}" is shown`).toContain(name);
}

async function settled(page: Page) {
  let before = "";
  const same = async () => {
    const last = before;
    before = await page.locator("body").innerText();
    return before === last;
  };
  await expect.poll(same, { intervals: [250] }).toBe(true);
}

async function expectHidden(page: Page) {
  const all = await shown(page);
  const at = all.search(RAW);
  expect(at < 0 ? "" : all.slice(Math.max(0, at - 60), at + 60), "a computer's name is shown").toBe("");
}

async function hideNames(page: Page) {
  await goTo(page, "General");
  await page.getByRole("switch", { name: "Hide names" }).check();
  await closeSettings(page);
}

async function start(page: Page) {
  await openPanel(page, core);
  await signIn(page, core);
}

const open = async (page: Page, hash: string) => {
  await page.goto(`${core.base}/panel/${hash}`);
  await page.reload();
};

test("browser tabs name the linked computer until names are hidden or the session ends", async ({ page }) => {
  await asDevice(page, linked);
  await openPanel(page, core);
  await expect(page).toHaveTitle("pluxy");
  await signIn(page, core);
  await expect(page).toHaveTitle(`Overview · ${HERE} · pluxy`);
  await goTo(page, "Requests");
  await expect(page).toHaveTitle(`Requests · ${HERE} · pluxy`);
  await hideNames(page);
  await expect(page).toHaveTitle("Requests · Device · pluxy");
  await goTo(page, "General");
  await expect(page).toHaveTitle("General · Device · pluxy");
  await expect(settingsModal(page).getByText("Linked computer", { exact: true })).toBeVisible();
  await expect(settingsModal(page)).not.toContainText(HERE);
  await page.getByRole("switch", { name: "Hide names" }).uncheck();
  await expect(page).toHaveTitle(`General · ${HERE} · pluxy`);
  await expect(settingsModal(page)).toContainText(HERE);
  await page.getByRole("button", { name: "Sign out", exact: true }).click();
  await page.getByRole("button", { name: "Yes, sign out", exact: true }).click();
  await expect(page).toHaveTitle("pluxy");
});

test("Tools identifies the computer it changes and hides its name on the tool page", async ({ page }) => {
  await asDevice(page, linked);
  await start(page);
  await goTo(page, "Tools");
  await expect(page.getByRole("heading", { name: `Linked computer · ${HERE}` })).toBeVisible();
  await open(page, "#/tools/codex");
  const hero = page.locator('[data-part="tool-hero"]');
  await expect(hero).toContainText(HERE);
  await hideNames(page);
  await expect(hero).toContainText("Linked computer");
  await expectHidden(page);
});

test("browser tabs keep addresses, route parameters and extension names out of the title", async ({
  page,
}) => {
  await asDevice(page, { ...linked, name: `${HOME_AT}/panel/?tab=details` });
  await start(page);
  await open(page, "#/accounts/alpha-1?from=private");
  await expect(page).toHaveTitle("Account · Device · pluxy");
  await goTo(page, "Alpha usage");
  await expect(page).toHaveTitle("Extensions · Device · pluxy");
});

test("no page of a linked device names its home or itself while names are hidden", async ({ page }) => {
  await asDevice(page, linked);
  await answer(page, "/chains", (body) => ({ ...body, home: HOME }));
  await answer(page, "/settings/schema", (body) => ({
    ...body,
    settings: (body.settings as object[]).map((s) => ({ ...s, home: HOME })),
  }));
  await answer(page, "/packages", (body) => ({
    ...body,
    packages: (body.packages as { id: string }[]).map((p) => ({ ...p, home: HOME })),
  }));
  let owned = "";
  await answer(page, "/accounts", (body) => {
    const accounts = body.accounts as { id: string }[];
    owned = accounts[0]?.id ?? "";
    return { ...body, accounts: accounts.map((a, i) => ({ ...a, source: i === 0 ? "home" : "login" })) };
  });
  await start(page);
  await expectShown(page, `Device of ${HOME}`);
  await hideNames(page);
  await expect(page.locator('[data-part="status"]').first()).toContainText("Device of Ma***er");
  await expect(page.locator('[data-part="status"] a').first()).toHaveAttribute(
    "title",
    /Ma\*\*\*er\.tail\.lab/,
  );

  await page.locator('[data-part="view-switch"]').click();
  await expect(page.locator('[data-part="view-home"]')).toHaveText("Your home, Ma***er");
  await expect(page.locator('[data-part="view-home"]')).toHaveAttribute("href", `${HOME_AT}/panel/`);
  await expectHidden(page);
  await page.keyboard.press("Escape");

  for (const place of [
    "Overview",
    "Accounts",
    "Devices",
    "Usage",
    "Requests",
    "Tools",
    "Extensions",
    "Order & fallbacks",
    "Models",
    "Network",
    "Access",
    "History & logs",
    "Logs",
    "About",
  ]) {
    await goTo(page, place);
    await settled(page);
    await expectHidden(page);
  }
  await closeSettings(page);

  await goTo(page, "Order & fallbacks");
  await expect(page.getByText(/Managed on your home Ma\*\*\*er/).first()).toBeVisible();
  await open(page, "#/routing-rules");
  await expect(page.getByText(/Managed on your home Ma\*\*\*er/).first()).toBeVisible();
  await expectHidden(page);
  await open(page, `#/accounts/${owned}`);
  await expect(page.locator('[data-part="account-managed"]')).toContainText("Ma***er");
  await expectHidden(page);
  await open(page, "#/accounts/alpha-2");
  await page.locator('[data-part="account-more"] summary').click();
  await page.getByRole("button", { name: "Move to your home", exact: true }).click();
  await expect(page.getByRole("dialog")).toContainText("Ma***er takes this");
  await expectHidden(page);
  const packages = (await core.mgmt<{ packages: { id: string }[] }>("GET", "/packages")).body.packages;
  await open(page, `#/extensions/${packages[0]?.id}`);
  await expect(page.getByText(/Managed on your home Ma\*\*\*er/)).toBeVisible();
  await expectHidden(page);

  await goTo(page, "Setup");
  await page.locator('[data-part="setup-rail"] li[data-step="accounts"] button').click();
  await expect(page.locator('[data-part="setup-link"]')).toContainText("Ma***er");
  await expectHidden(page);

  await open(page, "#/devices/home");
  await expect(
    page.getByText("Ma***op needs these 2 providers for accounts from home", { exact: false }),
  ).toBeVisible();
  const details = page.getByLabel("Details: Ma***er");
  await expect(details).toContainText("http://Ma***er.tail.lab:7589");
  await details.getByText("Addresses of your home").click();
  await details.getByRole("button", { name: "Unlink", exact: true }).click();
  await expect(details.getByText("Unlink from Ma***er?", { exact: false })).toBeVisible();
  await expectHidden(page);
  await page.route("**/v0/management/link", (route) =>
    route.request().method() === "DELETE"
      ? route.fulfill({ json: { ...linked, home_told: false } })
      : route.fallback(),
  );
  await details.getByRole("button", { name: "Yes, unlink" }).click();
  await expect(page.getByText("Ma***er could not be reached", { exact: false })).toBeVisible();
  await expectHidden(page);
});

test("a home that is away, asked, or gone stays unnamed while names are hidden", async ({ page }) => {
  let link: LinkStatus = { ...linked, connection: "offline", last_error: `dial ${HOME_AT}: refused` };
  await answer(page, "/link", () => link);
  await start(page);
  await hideNames(page);
  const seen = async (words: RegExp) => {
    await open(page, "#/devices");
    await expect(page.getByText(words).first()).toBeVisible();
    await expectHidden(page);
  };
  await seen(/Cannot reach Ma\*\*\*er/);
  link = { ...none, state: "waiting", match: "one-two-three", home: homeAt };
  await seen(/Waiting for Ma\*\*\*er to approve/);
  await expect(page.locator('[data-part="status"]').first()).toContainText("Asked Ma***er to link");
  for (const why of ["unlinked_by_home", "unlinked", "declined", "expired", "failed"] as const) {
    link = {
      ...none,
      ended: { why, at: now(), home: homeAt, message: `your home says: ${HOME} is full` },
    };
    await seen(/Ma\*\*\*er/);
  }
});

test("the form that links to a home names no computer while names are hidden", async ({ page }) => {
  await asDevice(page, none);
  await page.route("**/v0/management/link/homes", (route) =>
    route.fulfill({
      json: {
        homes: [
          {
            core_id: id("f0"),
            name: NEARBY,
            machine: PEER,
            address: "http://100.64.0.9:7589",
            link: "closed",
            method: "tailscale",
            method_label: "Tailscale",
            duplicate_id: false,
          },
        ],
        online: 1,
        checked: 1,
        unanswered: 0,
        complete: true,
      },
    }),
  );
  await start(page);
  await hideNames(page);
  await goTo(page, "Devices");
  await page.getByRole("button", { name: "Link to your home" }).click();
  await page.locator('[data-part="nearby-home"]').click();
  await expect(page.getByText("Ma***en is not taking link requests now", { exact: false })).toBeVisible();
  await expect(page.getByLabel("Name for this computer")).toHaveAttribute("placeholder", "Ma***op");
  await expectHidden(page);
});

test("a home's pages name no computer while names are hidden, and tell two alike apart", async ({ page }) => {
  const first = await asHome(page);
  first.status = {
    reported_at: now(),
    accounts: [{ source: "login", id: "marions-account", name: "Marions-Work", state: "needs_login" }],
    packages: [],
  };
  const group = (name: string, label: string) => ({ name, label, total_requests: 3, failure_count: 0 });
  await page.route("**/v0/management/usage?*", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    const groups = TWINS.map((name, i) => group(id(`${i + 1}abcde`), name));
    await route.fulfill({ response, json: { ...body, total_requests: 6, devices: groups } });
  });
  await answer(page, "/network", (body) => ({
    ...body,
    methods: [
      {
        id: "tailscale",
        label: "Tailscale",
        state: "running",
        notes: [],
        addresses: [{ url: "http://marions-laptop.tail.lab:7589", kind: "tailnet" }],
        peers: [{ name: PEER, addresses: ["100.64.0.3"], online: true, os: "linux" }],
        share: { state: "on", url: "https://marions-laptop.tail.lab" },
        detail: { tailnet: "tail.lab", magic_dns: true, https: true, self: { name: HERE } },
      },
    ],
  }));
  await start(page);
  await goTo(page, "Devices");
  await expect(page).toHaveTitle("Devices · Home · pluxy");
  for (const name of [HERE, ...TWINS, ASKING, REPLACED]) await expectShown(page, name);
  const map = page.locator('[data-part="devices-map"]');
  const mine = map.locator('[data-node="here"] .dmach');
  await expect(mine).toHaveAttribute("data-kind", "laptop");

  await hideNames(page);
  await goTo(page, "Devices");
  await expect(map).toContainText("Ma***ne · 1abcde");
  await expect(mine).toHaveAttribute("data-kind", "desktop");
  await expect(map).toContainText("Ma***ne · 2abcde");
  await expectHidden(page);
  await map.locator(`[data-node="${id("1abcde")}"]`).click();
  const details = page.getByLabel("Details: Ma***ne · 1abcde");
  await expect(details).toContainText("Ma***ne.tail.lab");
  await expect(details).toContainText("Ma***ne · 1abcde needs these 2 providers for accounts from home");
  await expect(details).toContainText(
    "On Ma***ne · 1abcde, open Devices and choose “Look at them and install”",
  );
  await expect(details).toContainText("On Ma***ne · 1abcde, open Accounts");
  await details.getByRole("button", { name: "Unlink", exact: true }).click();
  await expect(details.getByText("Unlink Ma***ne · 1abcde?", { exact: false })).toBeVisible();
  await expectHidden(page);

  await details.getByRole("button", { name: /^Rename/ }).click();
  await expect(details.getByLabel("Name", { exact: true })).toHaveValue(TWINS[0] ?? "");
  await page.keyboard.press("Escape");
  const changes: unknown[] = [];
  await page.route(`**/v0/management/devices/${first.id}`, (route) => {
    const request = route.request();
    if (request.method() === "PATCH") {
      const chosen: unknown = request.postDataJSON().limited_to;
      if (chosen !== null && !Array.isArray(chosen)) return route.abort();
      changes.push(chosen);
      first.limited_to = chosen ?? undefined;
    }
    return route.fulfill({ json: { device: first, keys: first.limited_to ? LENT : [] } });
  });
  const access = details.getByRole("region", { name: "Accounts from home" });
  const save = access.getByRole("button", { name: "Save access" });
  await access.getByRole("radio", { name: "All accounts" }).click();
  await expect(access).toContainText("New accounts will be included automatically.");
  await expect(access).toContainText("2 of 2 selected");
  await expectHidden(page);
  expect(changes).toEqual([]);
  await save.click();
  await expect(access).toContainText("Saved at home");
  await access.getByRole("button", { name: "Review previous selection" }).click();
  await expect(access).toContainText("This computer will get no accounts from home.");
  await expect(access).toContainText("0 of 2 selected");
  await expectHidden(page);
  expect(changes).toEqual([null]);
  await save.click();
  await expect(details.getByText("Ma***ne · 1abcde had keys", { exact: false })).toBeVisible();
  expect(changes).toEqual([null, []]);
  await expect(details.locator(".devices-keys a")).toHaveText(["Ma***ey", "ma***ey"]);
  await expectHidden(page);
  await details.getByRole("button", { name: "Yes, unlink" }).click();
  await expect(page.getByText("Ma***ne was lent keys", { exact: false })).toBeVisible();
  await expect(page.locator(".devices-removed .devices-keys a")).toHaveText(["Ma***ey", "ma***ey"]);
  await expectHidden(page);

  await goTo(page, "Overview");
  await expect(page.locator('[data-part="home-quota"]')).toBeVisible();
  await expectHidden(page);

  await goTo(page, "Usage");
  await page.getByRole("radio", { name: "Computer", exact: true }).check();
  await expect(page.locator('[data-part="usage-breakdown"]')).toContainText("Ma***ne · 1abcde");
  await expectHidden(page);
  await open(page, `#/usage?device=${id("1abcde")}`);
  await expect(page.locator('[data-part="usage-chip"]')).toContainText("Ma***ne · 1abcde");
  await expectHidden(page);
  await open(page, `#/requests?device=${id("2abcde")}`);
  await expect(page.getByText("Ma***ne · 2abcde").first()).toBeVisible();
  await expectHidden(page);

  await goTo(page, "Access");
  await page.locator(".remote-peers summary").click();
  await expect(page.locator(".remote-peers")).toContainText("Ma***er");
  await expect(settingsModal(page)).toContainText("https://Ma***op.tail.lab");
  await expectHidden(page);
});

test("errors and the log do not name a computer while names are hidden", async ({ page }) => {
  await asDevice(page, linked);
  await page.route("**/v0/management/settings", (route) =>
    route.request().method() === "PATCH"
      ? route.fulfill({ status: 409, json: { error: { code: "conflict", message: REFUSED } } })
      : route.fallback(),
  );
  await page.route(/\/v0\/management\/logs(\?|$)/, async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    const line = `2026/12/25 10:00:00 link: linking to ${HOME} ended: refused`;
    await route.fulfill({ response, json: { ...body, lines: [...(body.lines ?? []), line] } });
  });
  await start(page);
  await hideNames(page);
  await open(page, "#/routing-rules");
  await page.getByRole("main").getByRole("switch").first().click();
  await expect(page.getByText("on your home Ma***er while", { exact: false })).toBeVisible();
  await expectHidden(page);
  await answer(page, "/usage?*", (body) => ({
    ...body,
    keys: [{ name: "k1", label: "Marions-Work-Key", total_requests: 3, failure_count: 0 }],
  }));
  await goTo(page, "Order & fallbacks");
  const tool = page
    .locator('[data-part="route-picture"]')
    .getByRole("combobox", { name: "Tool", exact: true });
  await tool.click();
  await expect(page.getByRole("option", { name: "Ma***ey" })).toBeVisible();
  await expectHidden(page);
  await page.keyboard.press("Escape");
  await page.getByRole("switch", { name: "Keep a conversation on one account" }).click();
  await expect(page.getByText("on your home Ma***er while", { exact: false })).toBeVisible();
  await expectHidden(page);
  await open(page, "#/logs");
  await expect(page.getByText("linking to Ma***er ended").first()).toBeVisible();
  await expectHidden(page);
});

test("a linked computer opens just its own report at home without local search or identifying filters", async ({
  page,
}) => {
  let state = linked;
  await answer(page, "/link", () => state);
  await start(page);
  await hideNames(page);
  await page.setViewportSize({ width: 375, height: 812 });
  const main = page.getByRole("main");
  const report = main.locator(`a[href^="${HOME_AT}/panel/#/"]`);
  const picks = "account=local-only&key=tool-here&model=example-model&provider=example";
  await open(page, `#/usage?range=30d&show=tokens&${picks}`);
  await expect(report).toBeVisible();
  const usage = new URL((await report.getAttribute("href")) ?? "");
  expect(usage.hash.split("?")[0]).toBe("#/usage");
  expect(Object.fromEntries(new URLSearchParams(usage.hash.split("?")[1]))).toEqual({
    range: "30d",
    show: "tokens",
    device: linked.core_id,
  });
  await expectHidden(page);
  await open(page, `#/requests?${picks}`);
  await page.getByPlaceholder("Search requests").fill("local search text");
  await expect(report).toHaveAttribute("href", `${HOME_AT}/panel/#/requests?device=${linked.core_id}`);
  await expectHidden(page);
  state = { ...linked, connection: "offline" };
  await page.reload();
  await expect(main.locator('a[href^="#/devices"]').first()).toBeVisible();
  await expect(report).toHaveCount(0);
  state = none;
  await page.reload();
  await expect(page.getByPlaceholder("Search requests")).toBeVisible();
  await expect(report).toHaveCount(0);
  await expect(main.locator('a[href^="#/devices"]')).toHaveCount(0);
});
