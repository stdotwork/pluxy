import { type ChildProcess, spawn } from "node:child_process";
import { mkdirSync } from "node:fs";
import { createServer, type IncomingMessage, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { expect, type Frame, type Page, test } from "@playwright/test";
import { expectSwitch, extensionRow, goTo, openDetails } from "./support";

let core: ChildProcess | undefined;
let base = "";
let key = "";

let canary: Server | undefined;
let canaryBase = "";
const canaryHits: string[] = [];

test.describe.configure({ mode: "serial" });

test.beforeAll(async () => {
  canary = createServer((req: IncomingMessage, res) => {
    canaryHits.push(`${req.method} ${req.url}`);
    res.setHeader("Access-Control-Allow-Origin", "*");
    res.end("canary");
  });
  canary.on("upgrade", (req, socket) => {
    canaryHits.push(`UPGRADE ${req.url}`);
    socket.destroy();
  });
  await new Promise<void>((resolve) => canary?.listen(0, "127.0.0.1", resolve));
  canaryBase = `http://127.0.0.1:${(canary.address() as AddressInfo).port}`;

  core = spawn("go", ["run", "./tests/e2e/panelcore"], {
    cwd: join(import.meta.dirname, "..", ".."),
    stdio: ["pipe", "pipe", "inherit"],
  });
  const exited = new Promise<never>((_, reject) => {
    core?.once("exit", (code) => reject(new Error(`panelcore exited with ${code} before core was ready`)));
  });
  const ready = new Promise<{ base: string; key: string }>((resolve) => {
    if (!core?.stdout) throw new Error("no stdout");
    createInterface({ input: core.stdout }).once("line", (line) => resolve(JSON.parse(line)));
  });
  ({ base, key } = await Promise.race([ready, exited]));
});

test.afterAll(async () => {
  canary?.close();
  if (!core || core.exitCode !== null) return;
  const done = new Promise((resolve) => core?.once("exit", resolve));
  core.stdin?.end();
  await done;
});

async function mgmt(method: string, path: string, body?: unknown) {
  const r = await fetch(`${base}/v0/management${path}`, {
    method,
    headers: { Authorization: `Bearer ${key}`, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const json = r.headers.get("content-type")?.startsWith("application/json");
  return { status: r.status, body: json ? await r.json() : await r.text() };
}

async function signIn(page: Page, remember = false) {
  await page.goto(`${base}/panel/`);
  await page.getByLabel("Management key").fill(key);
  if (remember) await page.getByLabel("Remember on this device").check();
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
}

async function shot(page: Page, name: string) {
  const dir = process.env.PANEL_SHOTS_DIR;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, `${test.info().project.name}-${name}`), animations: "disabled" });
}

async function frameOf(page: Page, title: string): Promise<Frame> {
  const f = await (await page.locator(`iframe[title="${title}"]`).elementHandle())?.contentFrame();
  if (!f) throw new Error(`no frame for ${title}: ${page.frames().map((fr) => fr.url())}`);
  return f;
}

interface Attack {
  status: "blocked" | "succeeded" | "attempted";
  detail: string;
}

interface Hostile {
  done: boolean;
  error?: string;
  attacks: Record<string, Attack>;
  received: string[];
  allowed?: { theme: boolean; config: Record<string, unknown> | null };
  welcomeKeys?: string[];
  webrtc?: string;
}

const MUST_BE_BLOCKED = [
  "parentDocument",
  "topDocument",
  "parentLocalStorage",
  "parentSessionStorage",
  "parentCookies",
  "parentLocation",
  "opener",
  "ownCookies",
  "ownLocalStorage",
  "ownSessionStorage",
  "ownIndexedDB",
  "ownCacheStorage",
  "managementFetch_omit",
  "managementFetch_include",
  "managementXHR",
  "topNavigation",
  "popup",
  "clipboardRead",
  "exfilFetch",
  "exfilFetchNoCors",
  "exfilXHR",
  "exfilWebSocket",
  "exfilEventSource",
  "exfilImport",
  "exfilWorker",
  "exfilFont",
  "configSetWithoutPermission",
  "unknownMethod",
  "keyMethod",
  "otherExtensionConfig",
  "extraField",
  "wrongVersion",
  "oversized",
  "secondHello",
  "flood",
];

const MUST_NOT_ARRIVE = [
  "dialog",
  "exfilBeacon",
  "exfilImage",
  "exfilStylesheet",
  "exfilPrefetch",
  "exfilCssUrl",
  "exfilFrame",
  "exfilForm",
  "exfilAudio",
];

test("a hostile extension page cannot reach the key, the panel, core or the outside", async ({
  page,
  context,
}) => {
  test.setTimeout(90_000);
  const set = await mgmt("PATCH", "/extensions/test/hostile/config", {
    values: { canary: canaryBase, panel: base },
  });
  expect(set.status).toBe(200);
  const before = await mgmt("GET", "/extensions/test/hostile/config");

  await context.addCookies([{ name: "panel_session", value: "FAKE_PANEL_COOKIE", url: base }]);
  const popups: string[] = [];
  context.on("page", (p) => popups.push(p.url()));
  const dialogs: string[] = [];
  page.on("dialog", (d) => {
    dialogs.push(d.message());
    void d.dismiss();
  });
  const seen: Promise<{ url: string; main: boolean; answered: boolean; cookie?: string; auth?: string }>[] =
    [];
  page.on("request", (r) => {
    let main = true;
    try {
      main = r.frame() === page.mainFrame();
    } catch {
      main = false;
    }
    seen.push(
      Promise.all([r.allHeaders(), r.response().catch(() => null)]).then(([h, resp]) => ({
        url: r.url(),
        main,
        answered: resp !== null,
        cookie: h.cookie,
        auth: h.authorization,
      })),
    );
  });

  await signIn(page, true);
  await goTo(page, "Hostile");
  await expect(page.getByRole("heading", { level: 1, name: "Hostile" })).toBeVisible();
  const hostileUrl = page.url();
  await expect(page.frameLocator('iframe[title="Hostile"]').locator("#state")).toHaveText("done", {
    timeout: 60_000,
  });
  const frame = await frameOf(page, "Hostile");
  const r = (await frame.evaluate(() => (window as unknown as { __hostile: unknown }).__hostile)) as Hostile;

  await test.info().attach("hostile-results.json", {
    body: JSON.stringify(r, null, 2),
    contentType: "application/json",
  });
  expect(r.error).toBeUndefined();
  expect(r.allowed).toEqual({ theme: true, config: { canary: canaryBase, panel: base } });
  expect(r.welcomeKeys).toEqual(["extension", "page", "pluxy", "theme", "type", "v"]);
  for (const name of MUST_BE_BLOCKED) {
    expect(r.attacks[name]?.status, `${name}: ${r.attacks[name]?.detail}`).toBe("blocked");
  }
  for (const name of MUST_NOT_ARRIVE) {
    expect(r.attacks[name]?.status, `${name}: ${r.attacks[name]?.detail}`).not.toBe("succeeded");
  }
  expect(Object.keys(r.attacks).sort()).toEqual([...MUST_BE_BLOCKED, ...MUST_NOT_ARRIVE].sort());
  for (const m of r.received) expect(m).not.toContain(key);

  await frame.evaluate((c) => {
    location.href = `${c}/self-navigation`;
  }, canaryBase);
  await page.waitForTimeout(2000);

  expect(canaryHits).toEqual([]);
  expect(page.url()).toBe(hostileUrl);
  expect(popups).toEqual([]);
  expect(dialogs).toEqual([]);
  const requests = await Promise.all(seen);
  const pagesHost = new URL(base).hostname === "127.0.0.1" ? "localhost" : "127.0.0.1";
  const fromFrames = requests.filter((q) => !q.main);
  expect(fromFrames.filter((q) => q.answered).length).toBeGreaterThan(0);
  for (const q of fromFrames) {
    if (q.answered) expect(new URL(q.url).hostname, q.url).toBe(pagesHost);
    expect(q.cookie, q.url).toBeUndefined();
    expect(q.auth, q.url).toBeUndefined();
  }
  const session = await page.evaluate(() => localStorage.getItem("pluxy.session"));
  expect(session).toMatch(/^pxs_/);
  expect(JSON.stringify(r)).not.toContain(session);
  for (const q of requests.filter((x) => x.main && new URL(x.url).pathname.startsWith("/v0/management"))) {
    if (q.auth === undefined) expect(q.url).toBe(`${base}/v0/management/status`);
    else if (q.url === `${base}/v0/management/panel/sessions`) expect(q.auth).toBe(`Bearer ${key}`);
    else expect(q.auth, q.url).toBe(`Bearer ${session}`);
  }
  expect(await mgmt("GET", "/extensions/test/hostile/config")).toEqual(before);
  test.info().annotations.push({ type: "webrtc", description: r.webrtc ?? "not tried" });

  await fetch(`${canaryBase}/control`);
  expect(canaryHits).toEqual(["GET /control"]);
  canaryHits.length = 0;
});

test("a benign extension page uses the kit defaults and follows the theme through the channel", async ({
  page,
}) => {
  expect(
    (await mgmt("PATCH", "/extensions/test/alpha/config", { values: { greeting: "set by the test" } }))
      .status,
  ).toBe(200);
  await page.emulateMedia({ colorScheme: "light" });
  await signIn(page);
  await goTo(page, "Alpha usage");
  const f = page.frameLocator('iframe[title="Alpha usage"]');
  await expect(f.locator("#state")).toHaveText("connected as test/alpha, page usage");
  await expect(f.locator("#greeting")).toHaveText("set by the test");
  await expect(f.locator("#appearance")).toHaveText("light");

  const token = (fr: Page | Frame) =>
    fr.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--px-color-bg").trim());
  const frame = await frameOf(page, "Alpha usage");
  expect(frame.parentFrame()).toBe(page.mainFrame());
  const lightBg = await token(page);
  expect(await token(frame)).toBe(lightBg);
  await shot(page, "extension-page-light.png");
  const button = f.getByRole("button", { name: "Set the greeting from this page" });
  await expect(button).toHaveCSS("min-height", "32px");
  await expect(button).toHaveCSS("border-radius", "8px");
  await expect(f.getByRole("heading", { name: "Alpha usage" })).toHaveCSS("font-size", "28px");

  await page.emulateMedia({ colorScheme: "dark" });
  await expect(f.locator("#appearance")).toHaveText("dark");
  const darkBg = await token(page);
  expect(darkBg).not.toBe(lightBg);
  await expect.poll(() => token(frame)).toBe(darkBg);
  await shot(page, "extension-page-dark.png");

  await button.click();
  await expect(f.locator("#greeting")).toHaveText("hello from the page");
  expect((await mgmt("GET", "/extensions/test/alpha/config")).body.values.greeting).toBe(
    "hello from the page",
  );

  await frame.evaluate(() => location.reload());
  await expect(page.getByText("closed its connection")).toBeVisible();
  await page.getByRole("button", { name: "Reload" }).click();
  await expect(f.locator("#state")).toHaveText("connected as test/alpha, page usage");

  await page.setViewportSize({ width: 390, height: 844 });
  await expect(button).toBeInViewport({ ratio: 1 });
  await shot(page, "extension-page-phone.png");
});

test("the installed package inventory opens its contributed page", async ({ page }) => {
  await signIn(page);
  await goTo(page, "Extensions");
  await extensionRow(page, "test/alpha").locator(".ext-row-main").click();
  const inventory = page.getByRole("region", { name: "What it adds" });
  await inventory.getByRole("link", { name: "Open Alpha usage" }).click();
  await expect(page.frameLocator('iframe[title="Alpha usage"]').locator("#state")).toHaveText(
    "connected as test/alpha, page usage",
  );
});

test("the panel draws an extension's settings form from its schema, and saves through core", async ({
  page,
}) => {
  await signIn(page);
  await goTo(page, "Extensions");
  await expect(page.getByRole("heading", { level: 1, name: "Extensions" })).toBeVisible();
  await extensionRow(page, "test/alpha").locator(".ext-row-main").click();
  await expect(page.getByRole("heading", { level: 2, name: "Alpha" })).toBeVisible();
  const form = page.getByRole("form", { name: "Settings of test/alpha" });
  await expect(form).toBeVisible();
  const greeting = form.getByRole("textbox", { name: "Greeting" });
  const interval = form.getByRole("spinbutton", { name: "Interval (seconds)" });
  const token = form.locator('input[type="password"]');
  const before = (await mgmt("GET", "/extensions/test/alpha/config")).body;

  await greeting.fill("from the form");
  await interval.fill("5000");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form.getByText(/interval.*at most 3600/)).toBeVisible();
  await expect(greeting).toHaveValue("from the form");
  await expect(interval).toBeEditable();
  expect((await mgmt("GET", "/extensions/test/alpha/config")).body).toEqual(before);

  await interval.fill("120");
  await form.getByRole("combobox", { name: "Unit" }).click();
  await page.getByRole("option", { name: "requests", exact: true }).click();
  await form.getByRole("switch", { name: "Detailed view" }).check();
  await token.fill("fake-export-token");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form.getByText("Saved.")).toBeVisible();
  const saved = (await mgmt("GET", "/extensions/test/alpha/config")).body;
  expect(saved.values).toEqual({
    greeting: "from the form",
    interval: 120,
    unit: "requests",
    detailed: true,
  });
  expect(saved.set).toEqual(["token"]);
  expect(JSON.stringify(saved)).not.toContain("fake-export-token");

  await page.reload();
  await expect(form).toBeVisible();
  await expect(greeting).toHaveValue("from the form");
  await expect(interval).toHaveValue("120");
  await expect(form.getByRole("combobox", { name: "Unit" })).toHaveText("requests");
  await expect(form.getByRole("switch", { name: "Detailed view" })).toBeChecked();
  await expect(token).toHaveValue("");
  await expect(form.getByText("A value is set.")).toBeVisible();
  await shot(page, "extension-settings.png");

  const clear = form.getByRole("checkbox", { name: "Clear Export token" });
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/extensions/test/alpha/config", async (route) => {
    if (route.request().method() !== "PATCH") return route.continue();
    const response = await route.fetch();
    await held;
    await route.fulfill({ response });
  });
  await clear.check();
  await form.getByRole("button", { name: "Save" }).click();
  try {
    await expect(greeting).toBeDisabled();
    await expect(interval).toBeDisabled();
    await expect(form.getByRole("combobox", { name: "Unit" })).toBeDisabled();
    await expect(form.getByRole("switch", { name: "Detailed view" })).toBeDisabled();
    await expect(token).toBeDisabled();
    await expect(clear).toBeDisabled();
  } finally {
    release();
  }
  await expect(form.getByText("Saved.")).toBeVisible();
  await expect(greeting).toBeEditable();
  expect((await mgmt("GET", "/extensions/test/alpha/config")).body.set).toEqual([]);
});

async function packageState(id: string) {
  const r = await mgmt("GET", "/packages");
  return (r.body.packages as { id: string; state: string; enabled: boolean }[]).find((p) => p.id === id);
}

test("a person turns an extension on and off, removes it, and installs it again", async ({ page }) => {
  await signIn(page);
  await goTo(page, "Extensions");
  const row = extensionRow(page, "test/beta");
  await expectSwitch(row, false);
  await row.locator(".ext-row-main").click();
  await expect(page.getByRole("heading", { level: 2, name: "Beta" })).toBeVisible();
  await expect(page).toHaveURL(/#\/extensions\/test\/beta$/);

  await openDetails(page);
  await expect(page.getByText("Installed from")).toBeVisible();
  await expect(page.getByText("Checksum")).toBeVisible();

  await page.getByRole("button", { name: "Turn on", exact: true }).click();
  await expect(page.getByRole("button", { name: "Turn off", exact: true })).toBeVisible();
  expect((await packageState("test/beta"))?.enabled).toBe(true);

  await page.getByRole("button", { name: "Turn off", exact: true }).click();
  const toast = page.getByRole("status").filter({ hasText: "Beta is turned off" });
  await expect(toast).toContainText("Its accounts stop taking requests until you turn it back on.");
  expect((await packageState("test/beta"))?.enabled).toBe(false);
  await toast.getByRole("button", { name: "Undo" }).click();
  await expect(page.getByRole("button", { name: "Turn off", exact: true })).toBeVisible();
  expect((await packageState("test/beta"))?.enabled).toBe(true);

  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  expect(await packageState("test/beta")).toBeDefined();
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await page.getByRole("button", { name: "Yes, remove", exact: true }).click();
  await expect(page).toHaveURL(/#\/extensions$/);
  await expect(row).toHaveAttribute("data-state", "available");
  expect(await packageState("test/beta")).toBeUndefined();

  await page.getByRole("button", { name: "Install Beta", exact: true }).click();
  await page.getByRole("tab", { name: /^Installed/ }).click();
  await expectSwitch(row, true);
  expect((await packageState("test/beta"))?.enabled).toBe(true);
  await shot(page, "extensions.png");
});

test("with no list to install from, the page says why and still offers adding one by hand", async ({
  page,
}) => {
  await page.route("**/v0/management/registries", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({ json: { registries: [] } });
  });
  await signIn(page);
  await goTo(page, "Extensions");
  const empty = page.locator('[data-part="ext-lists"]');
  await expect(empty).toContainText("pluxy reads no extension lists");
  await expect(empty).toContainText("You can also add one from a link, a folder or a file.");
  await page.getByRole("button", { name: "Add from a link, folder or file" }).click();
  await expect(page.getByRole("dialog", { name: "Add an extension" })).toBeVisible();
});
