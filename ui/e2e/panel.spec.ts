import { mkdirSync, readFileSync } from "node:fs";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import { type ConsoleMessage, expect, type Page, test } from "@playwright/test";
import {
  accountPanel,
  accountRow,
  expectSwitch,
  extensionRow,
  goTo,
  nav,
  openPanel,
  pageTitle,
  settingsModal,
  signIn,
  useCore,
} from "./support";

const core = useCore();

interface Seen {
  url: string;
  auth?: string;
}

const signInProbe = (m: ConsoleMessage) =>
  m.text() === "Failed to load resource: the server responded with a status of 401 (Unauthorized)" &&
  m.location().url === `${core.base}/v0/management/status`;

async function open(page: Page, path = "/panel/") {
  const requests: Seen[] = [];
  const problems: string[] = [];
  page.on("request", (r) => {
    requests.push({ url: r.url(), auth: r.headers().authorization });
  });
  page.on("pageerror", (e) => {
    problems.push(`page error: ${e.message}`);
  });
  page.on("console", (m) => {
    if (m.type() === "error" && !signInProbe(m)) problems.push(`console: ${m.text()}`);
  });
  await openPanel(page, core, path);
  return { requests, problems };
}

const root = (page: Page) => page.locator("html");

test("panel shows core, switches layout and theme live, and recovers from custom CSS", async ({ page }) => {
  const { requests, problems } = await open(page);
  await signIn(page, core);

  await expect(nav(page).locator('[data-part="nav-item"]')).toHaveText([
    "Overview",
    "Accounts",
    "Devices",
    "Usage",
    "Requests",
    "Tools",
    "Extensions",
    "Alpha usage",
    "Hostile",
    "Settings",
  ]);
  await expect(nav(page).getByRole("link", { name: "Overview", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await expect(pageTitle(page)).toHaveText("Overview");

  for (const [provider, ids] of [
    ["Local", ["local-1"]],
    ["Alpha", ["alpha-1", "alpha-2"]],
  ] as const) {
    const row = page.locator('[data-part="home-quota"] [data-part="home-provider"]').filter({
      has: page.locator(".hs-name", { hasText: new RegExp(`^${provider}`) }),
    });
    await expect(row).toHaveAttribute("data-state", "ok");
    await expect(row.locator(".serving-words")).toHaveText(
      ids.length === 1 ? "Ready" : `${ids.length} ready`,
    );
  }

  await goTo(page, "Accounts");
  for (const id of ["local-1", "alpha-1", "alpha-2"]) await expect(accountRow(page, id)).toBeVisible();

  await goTo(page, "Extensions");
  await expect(extensionRow(page, "test/alpha")).toBeVisible();
  await expectSwitch(extensionRow(page, "test/alpha"), true);
  await expectSwitch(extensionRow(page, "test/beta"), false);

  await goTo(page, "Appearance");
  await page.evaluate(() => {
    (window as unknown as { marker: number }).marker = 1;
  });
  await expect(root(page)).toHaveAttribute("data-nav", "sidebar");
  const sideBox = await page.locator('[data-part="nav"]').boundingBox();
  expect(sideBox && sideBox.height > sideBox.width).toBe(true);

  await page.getByRole("radiogroup", { name: "Navigation" }).getByRole("radio", { name: "Rail" }).check();
  await expect(root(page)).toHaveAttribute("data-nav", "rail");
  await expect(page.locator('[data-part="shell"]')).toHaveAttribute("data-frame", "rail");
  const railBox = await page.locator('[data-part="nav"]').boundingBox();
  expect(railBox && railBox.height > railBox.width && railBox.width < 80).toBe(true);
  await page.getByRole("radiogroup", { name: "Navigation" }).getByRole("radio", { name: "Top" }).check();
  await expect(root(page)).toHaveAttribute("data-nav", "top");
  await expect(page.locator('[data-part="shell"]')).toHaveAttribute("data-frame", "top");
  const topBox = await page.locator('[data-part="nav"]').boundingBox();
  const titleBox = await pageTitle(page).boundingBox();
  expect(topBox && titleBox && topBox.width > topBox.height && topBox.y + topBox.height <= titleBox.y).toBe(
    true,
  );
  await expect(page.locator('[data-part="sidebar-resize"]')).toHaveCount(0);
  await expect(page.locator('[data-part="nav"] [data-place="accounts"] .sb-label')).toBeVisible();
  expect(await page.evaluate(() => (window as unknown as { marker?: number }).marker)).toBe(1);

  await page.getByRole("radiogroup", { name: "Lists" }).getByRole("radio", { name: "Cards" }).check();
  await expect(root(page)).toHaveAttribute("data-list", "cards");

  const bg = () => page.evaluate(() => getComputedStyle(document.body).backgroundColor);
  const before = await bg();
  await page.getByRole("radiogroup", { name: "Theme" }).getByRole("radio", { name: "Terminal" }).check();
  await expect.poll(bg).not.toBe(before);
  await expect(root(page)).toHaveAttribute("data-nav", "top");

  const title = pageTitle(page);
  const titleColor = () => title.evaluate((e) => getComputedStyle(e).color);
  await page.getByLabel("Your CSS").fill('[data-part="page-title"] { color: rgb(255, 0, 0); }');
  await expect.poll(titleColor).toBe("rgb(255, 0, 0)");
  const customCss = page.getByRole("switch", { name: "Custom CSS" });
  await expect(customCss).toBeChecked();
  await customCss.uncheck();
  await expect.poll(titleColor).not.toBe("rgb(255, 0, 0)");
  await customCss.check();
  await expect.poll(titleColor).toBe("rgb(255, 0, 0)");

  let reached = 0;
  const canary = createServer((_, res) => {
    reached++;
    res.end();
  });
  await new Promise<void>((resolve) => canary.listen(0, "127.0.0.1", resolve));
  const outside = `http://127.0.0.1:${(canary.address() as AddressInfo).port}/leak.png`;
  await page.getByLabel("Your CSS").fill(`[data-part="main"] { background-image: url(${outside}); }`);
  await expect
    .poll(() => problems.some((p) => p.includes("Content Security Policy") && p.includes(outside)))
    .toBe(true);
  const refused = problems.filter((p) => p.includes(outside));
  problems.splice(0, problems.length, ...problems.filter((p) => !p.includes(outside)));
  expect(refused.length).toBeGreaterThan(0);
  expect(reached).toBe(0);
  canary.close();

  await page.getByLabel("Your CSS").fill('[data-part="nav"] { display: none; }');
  await expect(nav(page)).toBeHidden();
  await openPanel(page, core, "/panel/?safe");
  await expect(nav(page)).toBeVisible();
  await page.reload();
  await expect(nav(page)).toBeVisible();
  await goTo(page, "Appearance");
  await expect(page.getByRole("switch", { name: "Custom CSS" })).not.toBeChecked();

  await page.getByRole("radiogroup", { name: "Theme" }).getByRole("radio", { name: "Default" }).check();
  await page.getByRole("button", { name: "Reset layout", exact: true }).click();
  await expect(root(page)).toHaveAttribute("data-nav", "sidebar");
  await expect(root(page)).not.toHaveAttribute("data-list", "cards");

  const keyed = requests.filter((r) => r.auth !== undefined);
  expect(keyed.length).toBeGreaterThan(0);
  for (const r of keyed) {
    expect(r.url.startsWith(`${core.base}/v0/management/`), r.url).toBe(true);
    if (r.url.endsWith("/panel/sessions")) expect(r.auth).toBe(`Bearer ${core.key}`);
    else expect(r.auth, r.url).toMatch(/^Bearer pxs_/);
  }
  for (const r of requests) {
    if (r.url !== outside) expect(new URL(r.url).origin, r.url).toBe(core.base);
  }
  expect(requests.some((r) => r.url.includes(core.key))).toBe(false);
  expect(problems).toEqual([]);
});

test("themes are kept by core: added from a file and from pasted JSON, followed, exported, removed", async ({
  page,
}) => {
  const fixtures = join(import.meta.dirname, "..", "tests", "fixtures");
  const nightfall = join(fixtures, "t3-docs-nightfall.json");
  const dawn = readFileSync(join(fixtures, "t3-short-variants-css.json"), "utf8");
  interface Themes {
    current: string;
    themes: { id: string; name: string; source: string }[];
  }
  const listed = async () => (await core.mgmt<Themes>("GET", "/themes")).body;
  const stored = async () => {
    const all = await listed();
    return { ...all, themes: all.themes.filter((t) => t.source !== "built-in") };
  };
  const variable = (name: string) =>
    page.evaluate((n) => getComputedStyle(document.documentElement).getPropertyValue(n).trim(), name);
  const picker = page.getByRole("radiogroup", { name: "Theme" });

  const { problems } = await open(page);
  await signIn(page, core);
  await goTo(page, "Appearance");
  await expect(picker.getByRole("radio", { name: "Default" })).toBeChecked();
  expect((await listed()).themes).toEqual([
    { id: "pluxy/atelier", name: "Atelier", bytes: 0, source: "built-in" },
    { id: "pluxy/default", name: "Default", bytes: 0, source: "built-in" },
    { id: "pluxy/midnight", name: "Midnight", bytes: 0, source: "built-in" },
    { id: "pluxy/paper", name: "Paper", bytes: 0, source: "built-in" },
    { id: "pluxy/terminal", name: "Terminal", bytes: 0, source: "built-in" },
  ]);
  const defaultBg = await variable("--px-color-bg");
  expect(await variable("--app-theme-canvas")).toBe("");

  await page.getByLabel("Choose files", { exact: true }).setInputFiles(nightfall);
  await expect(page.getByText("Added and turned on Nightfall.")).toBeVisible();
  await expect(picker.getByRole("radio", { name: "Nightfall" })).toBeChecked();
  await expect.poll(() => variable("--px-color-bg")).not.toBe(defaultBg);
  const nightfallBg = await variable("--px-color-bg");
  expect(await variable("--app-theme-canvas")).toBe(nightfallBg);
  expect(await stored()).toEqual({
    current: "t3/nightfall",
    themes: [expect.objectContaining({ id: "t3/nightfall", name: "Nightfall" })],
  });

  const paste = page.getByLabel("Or paste a theme file");
  const add = page.getByRole("button", { name: "Add", exact: true });
  await expect(add).toBeDisabled();
  await paste.fill(dawn);
  await add.click();
  await expect(picker.getByRole("radio", { name: "Dawn and Dusk" })).toBeChecked();
  await expect(paste).toHaveValue("");
  await expect.poll(() => variable("--px-color-bg")).not.toBe(nightfallBg);
  const dawnBg = await variable("--px-color-bg");
  expect((await stored()).current).toBe("t3/dawn-and-dusk");

  await paste.fill('{"name": "No colours", "appearance": "dark"}');
  await add.click();
  await expect(page.getByRole("alert").filter({ hasText: "Not added:" })).toBeVisible();
  await expect(paste).toHaveValue(/No colours/);
  expect((await stored()).themes.map((t) => t.id)).toEqual(["t3/dawn-and-dusk", "t3/nightfall"]);
  expect(await variable("--px-color-bg")).toBe(dawnBg);

  await page.reload();
  await expect(page.locator('[data-part="nav"]')).toBeVisible();
  await expect.poll(() => variable("--px-color-bg")).toBe(dawnBg);
  await goTo(page, "Appearance");
  await expect(picker.getByRole("radio", { name: "Dawn and Dusk" })).toBeChecked();

  await core.mgmt("PUT", "/theme", { id: "t3/nightfall" });
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(picker.getByRole("radio", { name: "Nightfall" })).toBeChecked();
  await expect.poll(() => variable("--px-color-bg")).toBe(nightfallBg);

  const saving = page.waitForEvent("download");
  await page.getByRole("button", { name: "Save theme file", exact: true }).click();
  const saved = await saving;
  expect(saved.suggestedFilename()).toBe("nightfall.json");
  expect(JSON.parse(readFileSync(await saved.path(), "utf8"))).toEqual(
    JSON.parse(readFileSync(nightfall, "utf8")),
  );

  await page.getByRole("button", { name: "Remove Nightfall" }).click();
  await page.getByRole("button", { name: "Yes, remove Nightfall", exact: true }).click();
  await expect(picker.getByRole("radio", { name: "Nightfall" })).toHaveCount(0);
  await expect(picker.getByRole("radio", { name: "Default" })).toBeChecked();
  await expect.poll(() => variable("--px-color-bg")).toBe(defaultBg);
  expect(await stored()).toEqual({
    current: "",
    themes: [expect.objectContaining({ id: "t3/dawn-and-dusk" })],
  });

  await picker.getByRole("radio", { name: "Dawn and Dusk" }).check();
  await page.getByRole("button", { name: "Remove Dawn and Dusk" }).click();
  await page.getByRole("button", { name: "Yes, remove Dawn and Dusk", exact: true }).click();
  await expect(picker.getByRole("radio")).toHaveCount(5);
  expect((await stored()).themes).toEqual([]);
  expect(problems).toEqual([]);
});

test("the Appearance page says what is still true, and what to do about a file it cannot use", async ({
  page,
}) => {
  const fixtures = join(import.meta.dirname, "..", "tests", "fixtures");
  const picker = page.getByRole("radiogroup", { name: "Theme" });
  const paste = page.getByLabel("Or paste a theme file");
  const add = page.getByRole("button", { name: "Add", exact: true });
  const alerts = page.getByRole("alert");
  const ids = async () =>
    (await core.mgmt<{ themes: { id: string; source: string }[] }>("GET", "/themes")).body.themes
      .filter((t) => t.source !== "built-in")
      .map((t) => t.id);

  const { problems } = await open(page);
  await signIn(page, core);
  await goTo(page, "Appearance");

  await paste.fill('{"foo": 1}');
  await add.click();
  await expect(alerts).toHaveText(
    /^Not added: the file is not a theme file\. A pluxy theme file has “theme_version”/,
  );
  await paste.pressSequentially(" ");
  await expect(alerts).toHaveCount(0);
  await add.click();
  await expect(alerts).toHaveCount(1);
  await picker.getByRole("radio", { name: "Terminal" }).check();
  await expect(alerts).toHaveCount(0);

  await paste.fill(readFileSync(join(import.meta.dirname, "..", "themes", "default.json"), "utf8"));
  await add.click();
  await expect(alerts).toHaveText(
    'Not added: "id" is pluxy/default, a built-in theme\'s ID. Change "id" in the file to your own, such as my/default, and add it again',
  );

  await page
    .getByLabel("Choose files", { exact: true })
    .setInputFiles(join(fixtures, "t3-docs-nightfall.json"));
  const added = page.getByText("Added and turned on Nightfall.");
  await expect(added).toBeVisible();
  await expect(alerts).toHaveCount(0);
  await picker.getByRole("radio", { name: "Default" }).check();
  await expect(added).toHaveCount(0);

  const nightfallFile = JSON.parse(readFileSync(join(fixtures, "t3-docs-nightfall.json"), "utf8"));
  const changed = JSON.stringify({ ...nightfallFile, description: "A second file with this name" });
  const secondFile = { name: "nightfall.json", mimeType: "application/json", buffer: Buffer.from(changed) };
  await page.getByLabel("Choose files", { exact: true }).setInputFiles(secondFile);
  await expect(
    page.getByText("Added and turned on Nightfall, replacing the theme of the same name."),
  ).toBeVisible();
  await page.getByLabel("Choose files", { exact: true }).setInputFiles(secondFile);
  await expect(page.getByText("Added and turned on Nightfall.", { exact: true })).toBeVisible();

  await picker.getByRole("radio", { name: "Nightfall" }).check();
  await core.mgmt("DELETE", "/themes/t3/nightfall");
  await page.getByRole("button", { name: "Remove Nightfall" }).click();
  await page.getByRole("button", { name: "Yes, remove Nightfall", exact: true }).click();
  await expect(picker.getByRole("radio", { name: "Nightfall" })).toHaveCount(0);
  await expect(picker.getByRole("radio", { name: "Default" })).toBeChecked();
  await expect(alerts).toHaveCount(0);

  expect((await core.mgmt("PUT", "/themes/me/broken", { name: "Broken Thing" })).status).toBe(200);
  await core.mgmt("PUT", "/theme", { id: "me/broken" });
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("status").filter({ hasText: "cannot be used" })).toHaveText(
    /^Broken Thing cannot be used: the file is not a theme file\..* Pick another theme or remove it\.$/,
  );
  const broken = picker.locator('[data-part="card"][data-unusable]');
  await expect(broken).toContainText("Broken Thing");
  await expect(broken).toContainText("Cannot be used: the file is not a theme file.");
  await expect(picker.getByRole("radio", { name: "Default" })).toBeChecked();
  await broken.getByRole("button", { name: "Remove Broken Thing" }).click();
  await broken.getByRole("button", { name: "Yes, remove Broken Thing", exact: true }).click();
  await expect(broken).toHaveCount(0);
  await expect(alerts).toHaveCount(0);
  expect(await ids()).toEqual([]);
  expect((await core.mgmt<{ current: string }>("GET", "/themes")).body.current).toBe("");
  expect(problems).toEqual([
    "console: Failed to load resource: the server responded with a status of 404 (Not Found)",
  ]);
});

test("a narrow window shows the sidebar as a rail of icons and a phone a tab bar with the rest under More, whatever the theme says, and every entry keeps its name", async ({
  page,
}) => {
  await open(page);
  await signIn(page, core);
  const frame = page.locator('[data-part="shell"]');
  await expect(frame).toHaveAttribute("data-frame", "sidebar");
  const entries = [
    ["Overview", "O"],
    ["Accounts", "A"],
    ["Devices", "D"],
    ["Usage", "U"],
    ["Requests", "R"],
    ["Tools", "T"],
    ["Extensions", "E"],
    ["Settings", "S"],
  ];

  await page.setViewportSize({ width: 700, height: 800 });
  await expect(frame).toHaveAttribute("data-frame", "rail");
  await expect(root(page)).toHaveAttribute("data-nav", "sidebar");
  const rail = await nav(page).boundingBox();
  expect(rail && rail.width < 80 && rail.height > 700).toBe(true);
  for (const [name, key] of entries) {
    const entry = nav(page).getByRole("link", { name, exact: true });
    await expect(entry).toBeVisible();
    await expect(entry).toHaveAttribute("title", `${name} · G then ${key}`);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);

  await page.setViewportSize({ width: 500, height: 800 });
  await expect(frame).toHaveAttribute("data-frame", "phone");
  await expect(root(page)).toHaveAttribute("data-nav", "sidebar");
  const bar = await nav(page).boundingBox();
  expect(bar && bar.width === 500 && bar.y + bar.height === 800 && bar.height >= 56).toBe(true);
  await expect(nav(page).getByRole("link")).toHaveText([
    "Overview",
    "Accounts",
    "Devices",
    "Usage",
    "Requests",
  ]);
  const more = nav(page).getByRole("button", { name: "More", exact: true });
  await expect(more).toHaveAttribute("aria-expanded", "false");
  await page.setViewportSize({ width: 320, height: 800 });
  const labels = await nav(page)
    .locator(".tabbar-label")
    .evaluateAll(async (items) => {
      await document.fonts.ready;
      return items.map((item) => {
        const { left, right } = item.getBoundingClientRect();
        return { left, right, clipped: item.scrollWidth > item.clientWidth };
      });
    });
  expect(labels).toHaveLength(6);
  for (const [i, label] of labels.entries()) {
    expect(label.clipped).toBe(false);
    const previous = labels[i - 1];
    if (previous) expect(label.left - previous.right).toBeGreaterThanOrEqual(6);
  }
  await more.click();
  const sheet = page.getByRole("dialog", { name: "Menu" });
  await expect(sheet).toBeVisible();
  await expect(more).toHaveCount(0);
  for (const [name, key] of entries) {
    const entry = sheet.getByRole("link", { name, exact: true });
    await expect(entry).toBeVisible();
    await expect(entry).toHaveAttribute("title", `G then ${key}`);
  }
  await expect(sheet.getByRole("link", { name: "Overview", exact: true })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(sheet).toHaveCount(0);
  await expect(nav(page).getByRole("button", { name: "More", exact: true })).toBeFocused();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);

  await goTo(page, "Requests");
  await expect(pageTitle(page)).toBeFocused();
  await more.press("Enter");
  await sheet.getByRole("link", { name: "Requests", exact: true }).press("Enter");
  await expect(sheet).toHaveCount(0);
  await expect(more).toBeFocused();

  await goTo(page, "About");
  await expect(page).toHaveURL(/#\/settings\/about$/);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
});

test("the header names the place, shows its one action, and the way back from a page under it", async ({
  page,
}) => {
  await open(page);
  await signIn(page, core);
  const header = page.locator('[data-part="page-header"]');
  for (const name of ["Overview", "Accounts", "Devices", "Usage", "Requests", "Tools", "Extensions"]) {
    await goTo(page, name);
    await expect(page.getByRole("heading", { level: 1 })).toHaveCount(1);
    await expect(header.getByRole("heading", { level: 1 })).toHaveText(name);
    await expect(page).toHaveTitle(new RegExp(`^${name} · `));
    await expect(nav(page).getByRole("link", { name, exact: true })).toHaveAttribute("aria-current", "page");
  }
  await goTo(page, "Accounts");
  await expect(
    header.locator('[data-part="header-actions"]').getByRole("link", { name: "Add an account" }),
  ).toBeVisible();

  await goTo(page, "Add an account");
  await expect(page.getByRole("heading", { level: 1 })).toHaveAccessibleName("Add an account");
  await expect(nav(page).getByRole("link", { name: "Accounts", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await header.getByRole("link", { name: "Back to Accounts", exact: true }).click();
  await expect(page).toHaveURL(/#\/accounts$/);

  await page.getByRole("link", { name: "alpha-1", exact: true }).click();
  await accountPanel(page).getByRole("link", { name: "All settings", exact: true }).click();
  await expect(page).toHaveURL(/#\/accounts\/alpha-1$/);
  await expect(page.getByRole("heading", { level: 1 })).toHaveAccessibleName("alpha-1");
  await expect(nav(page).getByRole("link", { name: "Accounts", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await header.getByRole("link", { name: "Back to Accounts", exact: true }).click();
  await expect(page).toHaveURL(/#\/accounts$/);
});

test("the status row says where pluxy runs, shows its address on hover, and opens Network", async ({
  page,
}) => {
  await open(page);
  await signIn(page, core);
  const status = page.locator('[data-part="status"]');
  const host = new URL(core.base).host;
  await expect(status).toHaveAttribute("data-state", "running");
  await expect(status).toContainText("Running");
  await expect(status).toContainText(host);
  const row = status.getByRole("link", { name: `Running, ${host}`, exact: true });
  await expect(row).toHaveAttribute("title", `Running · ${host} · ${core.base}`);
  await row.click();
  await expect(page).toHaveURL(/#\/settings\/network$/);
  await expect(settingsModal(page).getByRole("heading", { level: 1 })).toHaveText("Network");
});

test("a change of page opens the new page at its top; a change inside a page keeps the place", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 250 });
  await open(page);
  await signIn(page, core);
  const pane = page.locator("main");
  const scrolled = () => pane.evaluate((m) => m.scrollTop);
  const scrollDown = async () => {
    await expect
      .poll(async () => {
        await pane.evaluate((m) => m.scrollTo(0, m.scrollHeight));
        return scrolled();
      })
      .toBeGreaterThan(100);
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
    await expect(page.locator('[data-part="page-header"]')).toBeInViewport({ ratio: 1 });
    await expect(nav(page)).toBeInViewport({ ratio: 1 });
    await expect(page.locator('[data-part="status"]')).toBeInViewport({ ratio: 1 });
  };

  await expect(page.getByRole("heading", { name: "Overview", level: 1 })).toBeVisible();
  await scrollDown();
  await page.evaluate(() => {
    location.hash = "#/home";
  });
  await expect(page).toHaveURL(/#\/home$/);
  expect(await scrolled()).toBeGreaterThan(0);

  await goTo(page, "Accounts");
  await expect(page.getByRole("heading", { name: "Accounts", level: 1 })).toBeInViewport();
  expect(await scrolled()).toBe(0);
  await goTo(page, "Overview");
  await scrollDown();
  await goTo(page, "Tools");
  await expect(page.getByRole("heading", { name: "Tools", level: 1 })).toBeInViewport();
  expect(await scrolled()).toBe(0);
});

test("the sign-in page fills the window, says how to open the panel without custom CSS, and Sign out in General asks first", async ({
  page,
}) => {
  await open(page);
  const card = page.locator('[data-part="focus-card"]');
  const box = await card.boundingBox();
  if (!box) throw new Error("no sign-in card");
  expect(box.width).toBeGreaterThan(300);
  expect(Math.abs(box.x + box.width / 2 - 640)).toBeLessThan(2);
  await expect(page.locator('main[data-part="main"]')).toContainText(
    "Page blank or unreadable? Add ?safe to the end of the address.",
  );

  await signIn(page, core);
  await goTo(page, "Appearance");
  await page.getByRole("radiogroup", { name: "Theme" }).getByRole("radio", { name: "Terminal" }).check();
  await expect(root(page)).toHaveAttribute("data-nav", "rail");
  await expect(page.locator('[data-part="shell"]')).toHaveAttribute("data-frame", "rail");
  await expect(page.locator('[data-part="page-header"] [data-part="sign-out"]')).toHaveCount(0);
  await goTo(page, "General");
  await page.getByRole("button", { name: "Sign out", exact: true }).click();
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(pageTitle(page)).toHaveText("General");
  await page.getByRole("button", { name: "Sign out", exact: true }).click();
  await page.getByRole("button", { name: "Yes, sign out", exact: true }).click();
  const again = await card.boundingBox();
  if (!again) throw new Error("no sign-in card");
  expect(Math.abs(again.x + again.width / 2 - 640)).toBeLessThan(2);
  expect(Math.abs(again.y + again.height / 2 - 400)).toBeLessThan(2);

  await page.setViewportSize({ width: 1280, height: 420 });
  const safeHint = page.getByText("Page blank or unreadable? Add ?safe to the end of the address.");
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  await expect(safeHint).toBeInViewport({ ratio: 1 });
  const [mainBox, hintBox] = await Promise.all([
    page.locator('main[data-part="main"]').boundingBox(),
    safeHint.boundingBox(),
  ]);
  if (!mainBox || !hintBox) throw new Error("missing sign-in layout box");
  expect(hintBox.y + hintBox.height).toBeLessThanOrEqual(mainBox.y + mainBox.height + 1);
});

test("adding a file shows the result and keeps an unrelated paste draft", async ({ page }) => {
  const nightfall = join(import.meta.dirname, "..", "tests", "fixtures", "t3-docs-nightfall.json");
  const paste = page.getByLabel("Or paste a theme file");
  const add = page.getByRole("button", { name: "Add", exact: true });
  await page.setViewportSize({ width: 1280, height: 560 });
  await open(page);
  await signIn(page, core);
  await goTo(page, "Appearance");

  await paste.fill('{"foo": 1}');
  await add.evaluate((b) =>
    b.closest("main")?.scrollBy(0, b.getBoundingClientRect().bottom - window.innerHeight + 4),
  );
  await add.click();
  await expect(page.getByRole("alert")).toContainText("Not added:");
  await expect(page.getByRole("alert")).toBeInViewport({ ratio: 0.95 });

  await page.getByLabel("Choose files", { exact: true }).setInputFiles(nightfall);
  await expect(page.getByText("Added and turned on Nightfall.")).toBeInViewport({ ratio: 0.95 });
  await expect(paste).toHaveValue('{"foo": 1}');
  await page.getByRole("button", { name: "Remove Nightfall", exact: true }).click();
  await page.getByRole("button", { name: "Yes, remove Nightfall", exact: true }).click();
  await expect(
    page.getByRole("radiogroup", { name: "Theme" }).getByRole("radio", { name: "Default" }),
  ).toBeChecked();
});

test("adding a pasted theme keeps edits made while the request is pending", async ({ page }) => {
  const nightfall = join(import.meta.dirname, "..", "tests", "fixtures", "t3-docs-nightfall.json");
  const paste = page.getByLabel("Or paste a theme file");
  await open(page);
  await signIn(page, core);
  await goTo(page, "Appearance");

  await paste.fill(readFileSync(nightfall, "utf8"));
  await page.route("**/v0/management/theme", async (route) => {
    await paste.fill("another draft");
    await route.continue();
  });
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await expect(page.getByText("Added and turned on Nightfall.")).toBeVisible();
  await expect(paste).toHaveValue("another draft");
  await core.mgmt("DELETE", "/themes/t3/nightfall");
});

for (const source of ["file", "paste"]) {
  test(`adding a theme by ${source} reports a failed activation after storage`, async ({ page }) => {
    const nightfall = join(import.meta.dirname, "..", "tests", "fixtures", "t3-docs-nightfall.json");
    await open(page);
    await signIn(page, core);
    await goTo(page, "Appearance");
    await page.route("**/v0/management/theme", (route) => route.abort());
    if (source === "file") {
      await page.getByLabel("Choose files", { exact: true }).setInputFiles(nightfall);
    } else {
      await page.getByLabel("Or paste a theme file").fill(readFileSync(nightfall, "utf8"));
      await page.getByRole("button", { name: "Add", exact: true }).click();
    }
    const alert = page.getByRole("alert");
    await expect(alert).toBeVisible();
    expect((await core.mgmt("GET", "/themes/t3/nightfall")).status).toBe(200);
    await expect(page.getByRole("radio", { name: "Default" })).toBeChecked();
    await expect(alert).toHaveText(/^Nightfall was added, but could not be turned on: cannot reach pluxy/);
    await core.mgmt("DELETE", "/themes/t3/nightfall");
  });
}

test("screenshots in two themes", async ({ page }) => {
  const dir = process.env.PANEL_SHOTS_DIR;
  test.skip(!dir, "set PANEL_SHOTS_DIR to take screenshots");
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await open(page);
  await signIn(page, core);
  for (const [theme, file] of [
    ["Default", "panel-default.png"],
    ["Terminal", "panel-terminal.png"],
  ] as const) {
    await goTo(page, "Appearance");
    await page.getByRole("radiogroup", { name: "Theme" }).getByRole("radio", { name: theme }).check();
    await goTo(page, "Accounts");
    await page.getByRole("link", { name: "alpha-1", exact: true }).click();
    await accountPanel(page).getByRole("link", { name: "All settings", exact: true }).click();
    await expect(page.locator('[data-part="account-page"]')).toBeVisible();
    await page.screenshot({ path: join(dir, file), fullPage: true, animations: "disabled" });
  }
  await goTo(page, "Appearance");
  await page.screenshot({ path: join(dir, "panel-themes.png"), fullPage: true, animations: "disabled" });
});
