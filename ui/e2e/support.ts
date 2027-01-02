import { type ChildProcess, execFileSync, spawn } from "node:child_process";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { createInterface } from "node:readline";
import { expect, type Locator, type Page, type Request, test } from "@playwright/test";

const handedOut = new Set<number>();

const PICK_PORT = `
const net = require("net");
const taken = new Set(JSON.parse(process.argv[1]));
const tryPort = (left) => {
  if (left === 0) {
    const s = net.createServer().listen(0, "127.0.0.1", () => {
      process.stdout.write(String(s.address().port));
      s.close();
    });
    return;
  }
  const port = 20000 + Math.floor(Math.random() * 12768);
  if (taken.has(port)) return tryPort(left - 1);
  const s = net.createServer();
  s.once("error", () => tryPort(left - 1));
  s.listen(port, "127.0.0.1", () => s.close(() => process.stdout.write(String(port))));
};
tryPort(1000);
`;

export function freePort(): number {
  const port = Number(
    execFileSync(process.execPath, ["-e", PICK_PORT, JSON.stringify([...handedOut])])
      .toString()
      .trim(),
  );
  handedOut.add(port);
  return port;
}

export interface StorePaths {
  folder: string;
  file: string;
  git: string;
}

export interface Core {
  base: string;
  key: string;
  clientKey: string;
  config: string;
  store: StorePaths;
  mgmt<T = unknown>(method: string, path: string, body?: unknown): Promise<{ status: number; body: T }>;
}

export function useCore(
  options: {
    firstRun?: boolean;
    cpa?: boolean;
    pieces?: boolean;
    store?: boolean;
    commands?: boolean;
    pool?: boolean;
    listen?: string;
    tools?: string;
  } = {},
): Core {
  let proc: ChildProcess | undefined;
  const core: Core = {
    base: "",
    key: "",
    clientKey: "",
    config: "",
    store: { folder: "", file: "", git: "" },
    async mgmt<T>(method: string, path: string, body?: unknown) {
      const r = await fetch(`${core.base}/v0/management${path}`, {
        method,
        headers: { Authorization: `Bearer ${core.key}`, "Content-Type": "application/json" },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      const json = r.headers.get("content-type")?.startsWith("application/json");
      return { status: r.status, body: (json ? await r.json() : await r.text()) as T };
    },
  };

  test.beforeAll(async () => {
    const flags = [
      ...(options.firstRun ? ["-first-run"] : []),
      ...(options.cpa ? ["-cpa"] : []),
      ...(options.pieces ? ["-pieces"] : []),
      ...(options.store ? ["-store"] : []),
      ...(options.commands ? ["-commands"] : []),
      ...(options.pool ? ["-pool"] : []),
      ...(options.listen ? ["-listen", options.listen] : []),
      ...(options.tools ? ["-tools", options.tools] : []),
    ];
    const p = spawn("go", ["run", "./tests/e2e/panelcore", ...flags], {
      cwd: join(import.meta.dirname, "..", ".."),
      stdio: ["pipe", "pipe", "inherit"],
    });
    proc = p;
    const exited = new Promise<never>((_, reject) => {
      p.once("exit", (code) => reject(new Error(`panelcore exited with ${code} before core was ready`)));
    });
    const ready = new Promise<{
      base: string;
      key: string;
      client_key: string;
      config: string;
      store?: StorePaths;
    }>((resolve) => {
      if (!p.stdout) throw new Error("no stdout");
      createInterface({ input: p.stdout }).once("line", (line) => resolve(JSON.parse(line)));
    });
    const r = await Promise.race([ready, exited]);
    core.base = r.base;
    core.key = r.key;
    core.clientKey = r.client_key;
    core.config = r.config;
    if (r.store) core.store = r.store;
  });

  test.beforeEach(async () => {
    await core.mgmt("PUT", "/theme", { id: "" });
  });

  test.afterAll(async () => {
    const p = proc;
    if (!p || p.exitCode !== null) return;
    const done = new Promise((resolve) => p.once("exit", resolve));
    p.stdin?.end();
    await done;
  });

  return core;
}

export const nav = (page: Page) => page.getByRole("navigation", { name: "Main" });

export async function openNavFor(page: Page, link: Locator) {
  if (await link.isVisible()) return;
  const more = page.locator('[data-part="tabbar-more"]');
  if (await more.isVisible()) await more.click();
}

export async function mainLink(page: Page, name: string) {
  const link = nav(page).getByRole("link", { name, exact: true });
  await openNavFor(page, link);
  return link;
}

export async function openPanel(page: Page, core: Core, path = "/panel/") {
  await page.goto(core.base + path);
}

export const setupFocus = (page: Page) => page.locator('[data-part="setup-focus"]');

export async function signInLink(core: Core): Promise<string> {
  const localKey = readFileSync(join(dirname(core.config), "state", "local-management-key"), "utf8").trim();
  const r = await fetch(`${core.base}/v0/management/panel/codes`, {
    method: "POST",
    headers: { Authorization: `Bearer ${localKey}` },
  });
  expect(r.status).toBe(200);
  const body: unknown = await r.json();
  if (!body || typeof body !== "object" || !("code" in body) || typeof body.code !== "string")
    throw new Error("No panel sign-in code");
  const { code } = body;
  return `${core.base}/panel/#sign-in=${code}`;
}

export async function signIn(page: Page, core: Core) {
  await page.getByLabel("Management key").fill(core.key);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(nav(page).or(setupFocus(page)).or(page.locator('[data-part="settings"]'))).toBeVisible();
}

export const pageTitle = (page: Page) => page.locator('[data-part="page-title"]:not([inert] *)');

export const settingsModal = (page: Page) => page.locator('[data-part="settings"]');

export const viewTabs = (page: Page) =>
  page.getByRole("tablist").filter({ has: page.locator('[data-part="view-tab"]') });

type Where =
  | { place: string; view?: string }
  | { link: string }
  | { section: string; view?: string }
  | { flow: true }
  | { extension: string };

const PLACES = ["Overview", "Accounts", "Devices", "Usage", "Requests", "Tools", "Extensions"];

const WHERE: Record<string, Where> = {
  "Add an account": { link: "Add an account" },
  Settings: { section: "General" },
  "Order & fallbacks": { place: "Accounts", view: "Order & fallbacks" },
  Models: { place: "Tools", view: "Models" },
  Config: { section: "Network" },
  Logging: { section: "History & logs" },
  Keys: { section: "Access" },
  "Settings file": { section: "Config file" },
  System: { section: "About" },
  Logs: { place: "Requests", view: "pluxy's log" },
  "Request logs": { place: "Requests", view: "Request logs" },
  Setup: { flow: true },
};

const SECTIONS = [
  "General",
  "Appearance",
  "Updates",
  "About",
  "Where pluxy runs",
  "Access",
  "History & logs",
  "What you changed",
  "Network",
  "Config file",
];

function whereOf(name: string): Where {
  if (PLACES.includes(name)) return { place: name };
  if (SECTIONS.includes(name)) return { section: name };
  return WHERE[name] ?? { extension: name };
}

export async function chooseSettingsSection(page: Page, section: string) {
  const sections = settingsModal(page).getByRole("navigation", { name: "Settings" });
  const picker = sections.getByRole("button", { name: /^Settings section,/ });
  if (await picker.isVisible()) {
    if ((await picker.textContent()) === section) return;
    await picker.click();
  }
  const link = sections.getByRole("link", { name: section, exact: true });
  if ((await link.getAttribute("aria-current")) !== "page") await link.click();
}

export async function openSettings(page: Page, section: string, view?: string) {
  const modal = settingsModal(page);
  if (!new URL(page.url()).hash.startsWith("#/settings/")) await (await mainLink(page, "Settings")).click();
  await expect(modal).toBeVisible();
  await chooseSettingsSection(page, section);
  await expect(modal.getByRole("heading", { level: 1 })).toHaveText(section);
  if (view) {
    await modal.getByRole("tab", { name: view, exact: true }).click();
    await expect(modal.getByRole("tab", { name: view, exact: true })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  }
}

export async function closeSettings(page: Page) {
  const modal = settingsModal(page);
  if (!(await modal.isVisible())) return;
  await modal.getByRole("button", { name: "Close settings", exact: true }).click();
  await expect(modal).toHaveCount(0);
}

export const openAdvanced = (page: Page, group: string) =>
  settingsModal(page).getByRole("region", { name: group, exact: true }).locator("summary").click();

export async function goTo(page: Page, name: string) {
  const where = whereOf(name);
  if ("section" in where) return openSettings(page, where.section, where.view);
  await closeSettings(page);
  if ("place" in where) {
    await (await mainLink(page, where.place)).click();
    await expect(page.getByRole("heading", { level: 1, name: where.place })).toBeVisible();
    if (!where.view) return;
    const tab = viewTabs(page).getByRole("tab", { name: where.view, exact: true });
    await tab.click();
    await expect(tab).toHaveAttribute("aria-selected", "true");
  } else if ("link" in where) {
    await (await mainLink(page, "Accounts")).click();
    await page.locator('[data-part="header-actions"]').getByRole("link", { name: where.link }).click();
    await expect(page.getByRole("heading", { level: 1, name: where.link })).toBeVisible();
  } else if ("flow" in where) {
    await openSettings(page, "General");
    await settingsModal(page).getByRole("button", { name: "Run setup", exact: true }).click();
    await expect(page.locator('[data-part="flow-frame"], [data-part="setup-focus"]')).toBeVisible();
  } else {
    const link = nav(page)
      .getByRole("group", { name: "From extensions" })
      .getByRole("link", { name: where.extension, exact: true });
    await openNavFor(page, link);
    await link.click();
    await expect(page.getByRole("heading", { level: 1, name: where.extension })).toBeVisible();
  }
}

const TITLES: Record<string, string> = {
  home: "Overview",
  accounts: "Accounts",
  "add-account": "Add an account",
  routing: "Order & fallbacks",
  "routing-rules": "Advanced rules",
  requests: "Requests",
  usage: "Usage",
  settings: "General",
  setup: "Setup",
  network: "Network",
  access: "Access",
  devices: "Devices",
  logging: "History & logs",
  models: "Models",
  about: "About",
  extensions: "Extensions",
  themes: "Appearance",
  logs: "Logs",
  tools: "Tools",
};

export async function goToId(page: Page, id: string) {
  const title = TITLES[id];
  if (!title) throw new Error(`goToId: no core page has the ID ${id}`);
  await goTo(page, title);
}

export function accountRow(scope: Page | Locator, id: string) {
  const page = "frames" in scope ? scope : scope.page();
  return scope
    .locator('[data-part="account-row"]')
    .filter({ has: page.locator(`a.al-name[href$="pick=${encodeURIComponent(id)}"]`) });
}

export function extensionRow(scope: Page | Locator, id: string) {
  return scope.locator(`[data-part="ext-row"][data-package="${id}"]`);
}

export const openDetails = (page: Page) => page.locator('[data-part="ext-more"] summary').click();

export const expectSwitch = (row: Locator, on: boolean) =>
  expect(row.getByRole("switch")).toBeChecked({ checked: on });

export const openFold = async (page: Page, name: string) => {
  const fold = page.getByRole("region", { name, exact: true });
  await fold.locator("summary").first().click();
  return fold;
};

export async function packageById<T extends { id: string }>(core: Core, id: string): Promise<T | undefined> {
  const r = await core.mgmt<{ packages: T[] }>("GET", "/packages");
  return r.body.packages.find((p) => p.id === id);
}

export const accountPanel = (page: Page) => page.locator('aside[data-part="detail"]');

export async function openAccount(page: Page, id: string) {
  await goTo(page, "Accounts");
  await accountRow(page, id).locator("a.al-name").click();
  await accountPanel(page).getByRole("link", { name: "All settings", exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`#/accounts/${encodeURIComponent(id)}$`));
  await expect(page.locator('[data-part="account-page"]')).toBeVisible();
}

export function callsInFlight(page: Page): () => number {
  let open = 0;
  const counted = (url: string) => !new URL(url).pathname.endsWith("/v0/management/events");
  const finished = (r: Request) => {
    if (counted(r.url())) open--;
  };
  page.on("request", (r) => {
    if (counted(r.url())) open++;
  });
  page.on("requestfinished", finished);
  page.on("requestfailed", finished);
  return () => open;
}

export async function settled(inFlight: () => number, quietMs = 500) {
  let quietSince = Date.now();
  while (Date.now() - quietSince < quietMs) {
    if (inFlight() > 0) quietSince = Date.now();
    await new Promise((r) => setTimeout(r, 50));
  }
}

export const factsShown = (page: Page) =>
  page.locator('[data-part="account-facts"]').evaluate((el) => {
    const copy = el.cloneNode(true) as Element;
    for (const hidden of copy.querySelectorAll(".sr-only")) hidden.remove();
    return copy.textContent ?? "";
  });
