import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { accountRow, nav, openPanel, signIn, useCore } from "./support";

const core = useCore();
const ELSEWHERE = "http://pluxy-remote.test";

test.use({
  channel: "chromium",
  launchOptions: { args: [`--unsafely-treat-insecure-origin-as-secure=${ELSEWHERE}`] },
});

async function signInLink(): Promise<string> {
  const localKey = readFileSync(join(dirname(core.config), "state", "local-management-key"), "utf8").trim();
  const r = await fetch(`${core.base}/v0/management/panel/codes`, {
    method: "POST",
    headers: { Authorization: `Bearer ${localKey}` },
  });
  expect(r.status).toBe(200);
  const { code } = (await r.json()) as { code: string };
  return `${core.base}/panel/#sign-in=${code}`;
}

const fromElsewhere = (address: string) => {
  const url = new URL(address);
  return ELSEWHERE + url.pathname.replace(/^\/$/, "") + url.hash;
};

const keptKey = (page: Page) =>
  page.evaluate(() => sessionStorage.getItem("pluxy.session") ?? localStorage.getItem("pluxy.session"));

test.describe("from another address", () => {
  test.use({
    extraHTTPHeaders: { "X-Forwarded-For": "203.0.113.9" },
    proxy: async ({ browserName: _ }, use) => use({ server: core.base }),
  });

  test("the sign-in screen leads with how to use this pluxy from here", async ({ page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    const keyed: string[] = [];
    page.on("request", (r) => {
      if (r.url().includes("/v0/management") && r.headers().authorization) keyed.push(r.url());
    });
    await page.goto(`${fromElsewhere(core.base)}/panel/`);

    await expect(page.getByRole("heading", { name: "This pluxy runs on another computer" })).toBeVisible();
    await expect(page.getByText("From this device you can use it in your coding tools.")).toBeVisible();
    await expect(page.locator('[data-part="signin-address"] .mono')).toHaveText(fromElsewhere(core.base));
    await expect(page.getByText("Your tools also need a client key.")).toBeVisible();
    await expect(page.getByText("Managing pluxy is done on the computer it runs on.")).toBeVisible();
    await expect(page.getByLabel("Management key")).toBeHidden();
    expect(keyed).toEqual([]);

    await page.getByRole("button", { name: `Copy ${fromElsewhere(core.base)}` }).click();
    await expect(page.getByRole("button", { name: `Copy ${fromElsewhere(core.base)}` })).toHaveText("Copied");
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(fromElsewhere(core.base));
  });

  test("a sign-in link signs in no browser that reaches pluxy through a proxy", async ({ page }) => {
    await page.goto(fromElsewhere(await signInLink()));

    await expect(page.getByRole("heading", { name: "This pluxy runs on another computer" })).toBeVisible();
    await expect(nav(page)).toBeHidden();
    expect(new URL(page.url()).hash).toBe("");
    expect(await keptKey(page)).toBeNull();
  });

  test("the key form and how to turn on remote management are behind the disclosure", async ({ page }) => {
    await page.goto(`${fromElsewhere(core.base)}/panel/`);
    await page.getByText("I run pluxy on that computer").click();

    const owner = page.locator('[data-part="signin-owner"]');
    await expect(owner).toContainText("This pluxy answers only the computer it runs on");
    await expect(owner).toContainText('set "management_allow_remote": true in pluxy\'s config.json');

    await page.getByLabel("Management key").fill(core.key);
    await page.getByRole("button", { name: "Sign in" }).click();

    const message = page.getByRole("alert");
    await expect(message).toContainText("This pluxy answers only the computer it runs on");
    await expect(message).not.toContainText("The reply from pluxy was 403");
    await expect(owner.getByText("This pluxy answers only the computer it runs on")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
  });
});

test("from the computer it runs on, the sign-in is the plain key form, reached without asking core anything", async ({
  page,
}) => {
  const asked: string[] = [];
  const errors: string[] = [];
  page.on("request", (r) => {
    if (r.url().includes("/v0/management")) asked.push(r.url());
  });
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  await page.goto(`${core.base}/panel/`);

  await expect(page.getByRole("heading", { name: "Sign in to pluxy" })).toBeVisible();
  await expect(page.getByLabel("Management key")).toBeVisible();
  await expect(page.getByText("This pluxy runs on another computer")).toHaveCount(0);
  expect(asked).toEqual([]);
  expect(errors).toEqual([]);
});

test("the sign-in screen waits for a session before loading the other pages", async ({ page }) => {
  const assets: string[] = [];
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (/^\/panel\/(pages-.*\.css|(?:overlays|accounts)-.*\.js)$/.test(path)) assets.push(path);
  });
  await page.clock.install();
  await openPanel(page, core, "/panel/#/accounts");
  await page.getByLabel("Management key").fill("intentionally-wrong");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByText("This management key was not accepted.")).toBeVisible();
  await page.clock.runFor(5_000);
  expect(assets).toEqual([]);

  await signIn(page, core);
  await expect(accountRow(page, "local-1")).toBeVisible();
  expect(assets.filter((path) => path.endsWith(".css"))).toHaveLength(1);
  expect(assets.filter((path) => path.startsWith("/panel/accounts-"))).toHaveLength(1);
});

test("a sign-in link from the app opens the panel signed in once, and the same link again asks for the key", async ({
  context,
}) => {
  const link = await signInLink();
  const first = await context.newPage();
  await first.goto(link);
  await expect(nav(first)).toBeVisible();
  await expect(first.getByRole("heading", { name: "Overview", level: 1 }).first()).toBeVisible();
  expect(new URL(first.url()).hash).not.toContain("sign-in");
  expect(await keptKey(first)).not.toBeNull();

  const again = await context.newPage();
  await again.goto(link);
  await expect(again.getByRole("heading", { name: "Sign in to pluxy" })).toBeVisible();
  await expect(
    again.getByText("This sign-in link was already used or is more than a minute old."),
  ).toBeVisible();
  await expect(nav(again)).toBeHidden();
  expect(await keptKey(again)).toBeNull();
});
