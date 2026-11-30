import { execFileSync } from "node:child_process";
import { readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { dirname, join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { goTo, nav, openPanel, signIn, useCore } from "./support";

const corePort = execFileSync(process.execPath, [
  "-e",
  "const s=require('net').createServer().listen(0,'127.0.0.1',()=>{process.stdout.write(String(s.address().port));s.close()})",
])
  .toString()
  .trim();
const core = useCore({ firstRun: true, cpa: true, listen: `127.0.0.1:${corePort}` });

interface Accounts {
  accounts: { id: string; extension: string; disabled?: boolean }[];
}

interface SetupBody {
  found: {
    imports: {
      config: string;
      address?: string;
      switched?: { at: string; address: string; before: string };
    }[];
  };
}

const found = async () => {
  const cpa = (await core.mgmt<SetupBody>("GET", "/setup")).body.found.imports[0];
  if (!cpa?.address) throw new Error("core found no CLIProxyAPI setup with an address");
  return { ...cpa, address: cpa.address };
};

const answersAt = async (address: string, key: string) => {
  try {
    const r = await fetch(`http://${address}/v1/models`, { headers: { Authorization: `Bearer ${key}` } });
    return r.status;
  } catch {
    return 0;
  }
};

const freeToTake = (address: string) => {
  const [host, port] = address.split(":");
  return new Promise<boolean>((resolve) => {
    const server = createServer();
    server.once("error", () => resolve(false));
    server.listen(Number(port), host, () => server.close(() => resolve(true)));
  });
};

const importLine = (page: Page) => page.locator('[data-part="setup-import"]');

const openAccountsStep = (page: Page) =>
  page
    .locator('[data-part="setup-stepper"]')
    .getByRole("button", { name: /Your AI accounts/ })
    .click();

test("a setup core refuses or can no longer read says why, and changes nothing", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/setup`);
  const line = page.locator('[data-part="setup-import"]');
  const file = join(dirname(core.config), "home", ".cli-proxy-api", "config.yaml");
  const before = (await core.mgmt<Accounts>("GET", "/accounts")).body.accounts;
  const text = readFileSync(file, "utf8");

  writeFileSync(file, "port: [8317\n");
  await line.getByRole("button", { name: "Only import", exact: true }).click();
  await expect(line.getByRole("alert")).toContainText("This setup cannot be imported:");
  await expect(line.getByRole("alert")).toContainText("Nothing changed.");
  await expect(line.locator('[data-part="setup-report"]')).toBeHidden();

  rmSync(file);
  await line.getByRole("button", { name: "Only import", exact: true }).click();
  await expect(line.getByRole("alert")).toContainText("Could not read the CLIProxyAPI setup:");
  await expect(line.getByRole("alert")).toContainText(`there is no file at ${file}`);
  await expect(line.getByRole("button", { name: "Try again", exact: true })).toBeVisible();
  await expect(line).not.toContainText("pluxy import");
  expect((await core.mgmt<Accounts>("GET", "/accounts")).body.accounts).toEqual(before);
  writeFileSync(file, text);
});

test("a found CLIProxyAPI setup is previewed, imported, and the kind its accounts need is ticked", async ({
  page,
}) => {
  await openPanel(page, core);
  let scanStarted = false;
  const openingScanDone = page.waitForResponse(async (r) => {
    const url = r.url();
    if (r.request().method() === "POST" && url.endsWith("/v0/management/setup/scan")) {
      scanStarted = true;
      return false;
    }
    if (r.request().method() !== "GET" || !url.endsWith("/v0/management/setup")) return false;
    const body = (await r.json().catch(() => null)) as { scanning?: boolean } | null;
    if (body?.scanning === true) {
      scanStarted = true;
      return false;
    }
    return scanStarted && body?.scanning === false;
  });
  await signIn(page, core);
  await expect(page.getByRole("heading", { level: 1, name: "Set up pluxy" })).toBeVisible();
  await openingScanDone;

  const line = page.locator('[data-part="setup-import"]');
  await expect(line).toContainText(
    "Found a CLIProxyAPI setup on this computer, with 3 account files. It is not running.",
  );
  await expect(line).toContainText("~/.cli-proxy-api/config.yaml");
  const kind = page.locator('[data-part="setup-pick"]').filter({ hasText: "Claude" });
  await kind.getByRole("checkbox").uncheck();

  await line.getByRole("button", { name: "Only import", exact: true }).click();
  const report = line.locator('[data-part="setup-report"]');
  await expect(report).toHaveAttribute("data-state", "preview");
  await expect(report).toContainText(
    "Importing would bring across 4, set 2 differently in pluxy and leave out 2.",
  );
  await report.getByText("Will import (4)").click();
  await expect(report).toContainText("auth file claude-work.json");
  await report.getByText("Set differently in pluxy (2)").click();
  await expect(report).toContainText("listen cannot change while core runs");
  await report.getByText("Left out (2)").click();
  await expect(report).toContainText("qwen-a.json");
  await expect(page.locator("body")).not.toContainText("fake-c");
  await expect(kind.getByRole("checkbox")).not.toBeChecked();
  expect((await core.mgmt<Accounts>("GET", "/accounts")).body.accounts).toEqual([]);

  await line.getByRole("button", { name: "Cancel" }).click();
  await expect(report).toBeHidden();
  await line.getByRole("button", { name: "Only import", exact: true }).click();
  await line.getByRole("button", { name: "Import now" }).click();
  await expect(report).toHaveAttribute("data-state", "done");
  await expect(line).toContainText("Imported.");
  await expect(line).toContainText("The imported accounts need Claude. They are ticked in step 1.");
  await expect(page.locator("body")).not.toContainText("fake-c");
  const accounts = (await core.mgmt<Accounts>("GET", "/accounts")).body.accounts;
  expect(accounts.map((a) => `${a.extension} ${a.id}`).sort()).toEqual([
    "pluxy/claude claude-home",
    "pluxy/claude claude-work",
  ]);

  await expect(kind.getByRole("checkbox")).toBeChecked();
  await page.getByRole("button", { name: "Add Claude", exact: true }).click();
  const one = page.getByRole("region", { name: "Your AI accounts" });
  await expect(one).toContainText("2 accounts connected.");
  await line.getByRole("button", { name: "Close" }).click();
  await expect(report).toBeHidden();

  for (const reload of [false, true]) {
    if (reload) {
      await page.reload();
      await page
        .locator('[data-part="setup-stepper"]')
        .getByRole("button", { name: /Your AI accounts/ })
        .click();
    }
    await expect(line).toHaveAttribute("data-state", "imported");
    await expect(line).toContainText("Imported a CLIProxyAPI setup");
    await expect(line.getByRole("button", { name: "Import again" })).toBeVisible();
  }
});

test("Switch to pluxy previews, takes CLIProxyAPI's address for real, stays switched, and Switch back gives it back", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/setup`);
  await openAccountsStep(page);
  const line = importLine(page);
  const cpa = await found();
  expect(cpa.address).toMatch(/^127\.0\.0\.1:\d+$/);
  expect(cpa.address).not.toBe("127.0.0.1:8317");
  expect(cpa.switched).toBeUndefined();
  await expect(line).toContainText(`has pluxy answer at ${cpa.address}, where CLIProxyAPI did`);
  expect(await answersAt(cpa.address, core.clientKey)).toBe(0);

  await line.getByRole("button", { name: "Preview switch", exact: true }).click();
  await expect(line).toHaveAttribute("data-state", "switch-plan");
  await expect(line).toContainText("Switching to pluxy would do this. Nothing has changed yet.");
  await expect(line).toContainText("Bring across CLIProxyAPI's accounts, keys and settings");
  const stop = line.locator("li[data-status]").filter({ hasText: "Stop CLIProxyAPI" });
  await expect(stop).toHaveAttribute("data-status", "skipped");
  await expect(stop).toContainText("it is not running");
  await expect(
    line.locator("li[data-status]").filter({ hasText: `Answer on ${cpa.address}` }),
  ).toHaveAttribute("data-status", "would");
  await expect(page.locator("body")).not.toContainText("fake-c");
  expect((await found()).switched).toBeUndefined();
  expect(await answersAt(cpa.address, core.clientKey)).toBe(0);

  await line.getByRole("button", { name: "Switch to pluxy", exact: true }).click();
  await expect(line).toHaveAttribute("data-state", "switch-result", { timeout: 45_000 });
  await expect(line).toContainText(
    `Switched. pluxy answers at ${cpa.address}, so tools set up for CLIProxyAPI now reach pluxy with no change.`,
  );
  await expect(
    line.locator("li[data-status]").filter({ hasText: `Answer on ${cpa.address}` }),
  ).toHaveAttribute("data-status", "done");
  const switched = (await found()).switched;
  expect(switched?.address).toBe(cpa.address);
  expect(switched?.before).toBe(`127.0.0.1:${corePort}`);
  expect(await answersAt(cpa.address, core.clientKey)).toBe(200);
  expect(await answersAt(cpa.address, "fake-cpa-client-key")).toBe(200);

  await line.getByRole("button", { name: "Close", exact: true }).click();
  for (const reload of [false, true]) {
    if (reload) {
      await page.reload();
      await openAccountsStep(page);
    }
    await expect(line).toHaveAttribute("data-state", "switched");
    await expect(line).toContainText(`pluxy answers at ${cpa.address} in CLIProxyAPI's place, since`);
    await expect(line.getByRole("button", { name: "Only import" })).toHaveCount(0);
  }

  await line.getByRole("button", { name: "Switch back", exact: true }).click();
  await expect(line).toHaveAttribute("data-state", "back-plan");
  await expect(line).toContainText("Switching back would do this. Nothing has changed yet.");
  await expect(line).toContainText(`Answer on 127.0.0.1:${corePort} again`);
  await expect(line).not.toContainText("This page is open at");
  expect((await found()).switched).toBeDefined();
  await line.getByRole("button", { name: "Switch back now", exact: true }).click();
  await expect(line).toHaveAttribute("data-state", "back-result", { timeout: 45_000 });
  await expect(line).toContainText(
    `Switched back. pluxy answers at 127.0.0.1:${corePort}, and ${cpa.address} is CLIProxyAPI's again.`,
  );
  expect((await found()).switched).toBeUndefined();
  expect(await freeToTake(cpa.address)).toBe(true);
  const accounts = (await core.mgmt<Accounts>("GET", "/accounts")).body.accounts;
  expect(
    accounts
      .filter((a) => a.disabled)
      .map((a) => a.id)
      .sort(),
  ).toEqual(["claude-home", "claude-work"]);
  await line.getByRole("button", { name: "Close", exact: true }).click();
  await expect(line).toHaveAttribute("data-state", "imported");
  await expect(line.getByRole("button", { name: "Preview switch" })).toBeVisible();
});

test("a page open at CLIProxyAPI's address is sent to pluxy's own address when it switches back", async ({
  page,
}) => {
  const cpa = await found();
  const taken = await core.mgmt<{ done: boolean }>("POST", "/setup/switch", { config: cpa.config });
  expect(taken.status).toBe(200);
  expect(taken.body.done).toBe(true);
  const there = { ...core, base: `http://${cpa.address}` };
  await openPanel(page, there);
  await signIn(page, there);
  await page.goto(`${there.base}/panel/#/setup`);
  await openAccountsStep(page);
  const line = importLine(page);
  await expect(line).toHaveAttribute("data-state", "switched");
  await line.getByRole("button", { name: "Switch back", exact: true }).click();
  const own = `${core.base}/panel/`;
  await expect(line).toContainText(
    `This page is open at ${cpa.address}. Once pluxy leaves it, open pluxy at ${own}.`,
  );
  await line.getByRole("button", { name: "Switch back now", exact: true }).click();
  const link = line.getByRole("link", { name: own, exact: true });
  await expect(line).toHaveAttribute("data-state", /^back-(result|lost)$/, { timeout: 45_000 });
  await expect(link).toBeVisible();
  expect((await found()).switched).toBeUndefined();
  expect(await freeToTake(cpa.address)).toBe(true);
  await link.click();
  await expect(page).toHaveURL(own);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/setup`);
  await openAccountsStep(page);
  await expect(importLine(page)).toHaveAttribute("data-state", "imported");
});

test("Finish later ends the first run and leaves a card on Home; Setup reopened has every step folded", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/setup`);
  await expect(
    page.getByText("Finish later leaves a reminder on Home. Setup stays under Settings."),
  ).toBeVisible();
  await page.getByRole("button", { name: "Finish later", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Home" })).toBeVisible();
  await expect(nav(page)).toBeVisible();
  expect((await core.mgmt<{ first_run: boolean }>("GET", "/setup")).body.first_run).toBe(false);
  const card = page.locator('[data-part="setup-later"]');
  await expect(card).toContainText("Finish setting up pluxy");
  await expect(card).toContainText("Your coding tool");
  await card.getByRole("link", { name: "Continue setup" }).click();
  await expect(page).toHaveURL(/#\/setup$/);
  await expect(page.locator('[data-part="flow-frame"]')).toBeVisible();
  await expect(nav(page)).toHaveCount(0);
  await page.goto(`${core.base}/panel/#/`);
  await card.getByRole("button", { name: "Hide" }).click();
  await expect(card).toHaveCount(0);
  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: "Home" })).toBeVisible();
  await expect(card).toHaveCount(0);
  await goTo(page, "Setup");
  const steps = page.locator('[data-part="setup-step"]');
  await expect(steps).toHaveCount(3);
  for (let i = 0; i < 3; i++) await expect(steps.nth(i)).not.toHaveAttribute("data-state", "open");
  await expect(page.getByText("Review or change your accounts and coding tools.")).toBeVisible();
  await expect(page.getByRole("link", { name: "Back to Home" })).toHaveAttribute("href", "#/");
  await expect(page.getByRole("button", { name: "Finish later" })).toHaveCount(0);
});
