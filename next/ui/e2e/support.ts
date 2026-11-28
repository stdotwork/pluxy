import { type ChildProcess, spawn } from "node:child_process";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { expect, type Locator, type Page, test } from "@playwright/test";

export interface Core {
  base: string;
  key: string;
  clientKey: string;
  config: string;
  mgmt<T = unknown>(method: string, path: string, body?: unknown): Promise<{ status: number; body: T }>;
}

export function useCore(options: { firstRun?: boolean; cpa?: boolean; listen?: string } = {}): Core {
  let proc: ChildProcess | undefined;
  const core: Core = {
    base: "",
    key: "",
    clientKey: "",
    config: "",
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
      ...(options.listen ? ["-listen", options.listen] : []),
    ];
    const p = spawn("go", ["run", "./e2e/panelcore", ...flags], {
      cwd: join(import.meta.dirname, "..", ".."),
      stdio: ["pipe", "pipe", "inherit"],
    });
    proc = p;
    const exited = new Promise<never>((_, reject) => {
      p.once("exit", (code) => reject(new Error(`panelcore exited with ${code} before core was ready`)));
    });
    const ready = new Promise<{ base: string; key: string; client_key: string; config: string }>(
      (resolve) => {
        if (!p.stdout) throw new Error("no stdout");
        createInterface({ input: p.stdout }).once("line", (line) => resolve(JSON.parse(line)));
      },
    );
    const r = await Promise.race([ready, exited]);
    core.base = r.base;
    core.key = r.key;
    core.clientKey = r.client_key;
    core.config = r.config;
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

export async function openPanel(page: Page, core: Core, path = "/panel/") {
  await page.goto(core.base + path);
}

export const setupFocus = (page: Page) => page.locator('[data-part="setup-focus"]');

export async function signIn(page: Page, core: Core) {
  await page.getByLabel("Management key").fill(core.key);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(nav(page).or(setupFocus(page))).toBeVisible();
}

export const headerTabs = (page: Page) => page.locator('[data-part="header-tabs"]');

export const topics = (page: Page) => page.locator('[data-part="topics"]');

export const pageTitle = (page: Page) => page.locator('[data-part="page-title"]');

const PLACES: Record<string, { dest: string; tab?: string; link?: string }> = {
  Home: { dest: "Home" },
  Accounts: { dest: "Accounts" },
  "Add an account": { dest: "Accounts", link: "Add an account" },
  "Order & fallback": { dest: "Accounts", tab: "Order & fallback" },
  Requests: { dest: "Activity" },
  Usage: { dest: "Activity", tab: "Usage" },
  Tools: { dest: "Tools" },
};

export async function goTo(page: Page, name: string) {
  const place = PLACES[name] ?? { dest: "Settings" };
  const destination = nav(page).getByRole("link", { name: place.dest, exact: true });
  if (place.tab) {
    const tab = headerTabs(page).getByRole("link", { name: place.tab, exact: true });
    if (!(await tab.isVisible())) await destination.click();
    await tab.click();
  } else if (place.link) {
    await destination.click();
    await page.locator('[data-part="header-actions"]').getByRole("link", { name: place.link }).click();
  } else if (place.dest === "Settings") {
    const topic = topics(page).getByRole("link", { name, exact: true });
    const select = page.locator('[data-part="topics-select"] select');
    if (!(await topic.isVisible()) && !(await select.isVisible())) {
      await destination.click();
      await expect(topic.or(select)).toBeVisible();
    }
    if (await select.isVisible()) await select.selectOption({ label: name });
    else await topic.click();
  } else await destination.click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
}

const TITLES: Record<string, string> = {
  status: "Home",
  accounts: "Accounts",
  "add-account": "Add an account",
  routing: "Order & fallback",
  usage: "Requests",
  "activity/usage": "Usage",
  settings: "General",
  setup: "Setup",
  config: "Config",
  system: "System",
  extensions: "Extensions",
  themes: "Themes",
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
    .filter({ has: page.locator(`a.account-name[href="#/accounts/${encodeURIComponent(id)}"]`) });
}

export async function openAccount(page: Page, id: string) {
  await goTo(page, "Accounts");
  await accountRow(page, id).locator("a.account-name").click();
  await expect(page).toHaveURL(new RegExp(`#/accounts/${encodeURIComponent(id)}$`));
  await expect(page.locator('[data-part="account-page"]')).toBeVisible();
}
