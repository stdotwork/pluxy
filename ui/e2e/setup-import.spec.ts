import { readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { dirname, join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { freePort, goTo, nav, openPanel, signIn, useCore } from "./support";

const corePort = freePort();
const core = useCore({ firstRun: true, cpa: true, listen: `127.0.0.1:${corePort}` });

interface Accounts {
  accounts: { id: string; extension: string; disabled?: boolean }[];
}

interface SetupBody {
  scanning: boolean;
  scanned_at?: string;
  found: {
    imports: {
      config: string;
      auth_dir?: string;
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

const screen = (page: Page, step: string) => page.locator(`[data-part="setup-step"][data-step="${step}"]`);
const switchStep = (page: Page) => page.locator('[data-part="setup-switch"]');
const primary = (page: Page) => page.locator('[data-part="setup-foot"] [data-variant="primary"]');
const card = (page: Page, mode: "switch" | "copy") =>
  page.locator(`[data-part="setup-switch-card"][data-mode="${mode}"] input`);

const openRail = (page: Page, step: string) =>
  page.locator(`[data-part="setup-rail"] li[data-step="${step}"] button`).click();

const openForCopy = async (page: Page) => {
  await openPanel(page, core);
  let previous: string | undefined;
  await expect
    .poll(async () => {
      const { body } = await core.mgmt<SetupBody>("GET", "/setup");
      previous = body.scanned_at;
      return body.scanning;
    })
    .toBe(false);
  const refreshed = page.waitForResponse(async (response) => {
    if (!response.url().endsWith("/v0/management/setup") || !response.ok()) return false;
    const setup: unknown = await response.json();
    return (
      typeof setup === "object" &&
      setup !== null &&
      "scanning" in setup &&
      setup.scanning === false &&
      "scanned_at" in setup &&
      typeof setup.scanned_at === "string" &&
      setup.scanned_at !== previous
    );
  });
  await Promise.all([refreshed, signIn(page, core)]);
  await expect(screen(page, "found").getByRole("button", { name: "Look again" })).toBeEnabled();
};

const openSwitch = async (page: Page) => {
  await page.goto(`${page.url().split("/panel/")[0]}/panel/#/setup`);
  await openRail(page, "switch");
  await expect(screen(page, "switch")).toBeVisible();
};

test("a setup core refuses or can no longer read says why, and changes nothing", async ({ page }) => {
  await openForCopy(page);
  await openRail(page, "switch");
  const step = switchStep(page);
  const file = join(dirname(core.config), "home", ".cli-proxy-api", "config.yaml");
  const before = (await core.mgmt<Accounts>("GET", "/accounts")).body.accounts;
  const text = readFileSync(file, "utf8");

  writeFileSync(file, "port: [8317\n");
  await card(page, "copy").check();
  await expect(step).toHaveAttribute("data-state", "refused");
  await expect(step.getByRole("alert").or(step.locator('[data-part="notice"]'))).toContainText(
    "This setup cannot be copied:",
  );
  await expect(step).toContainText("Nothing changed.");
  await expect(step.getByRole("button", { name: "Copy now" })).toHaveCount(0);

  await step.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(step).toHaveAttribute("data-state", "offer");
  rmSync(file);
  await card(page, "copy").check();
  await expect(step).toHaveAttribute("data-state", "refused");
  await expect(step).toContainText("Could not read the CLIProxyAPI setup:");
  await expect(step).toContainText(`there is no file at ${file}`);
  await expect(page.getByRole("button", { name: "Try again", exact: true })).toBeVisible();
  await expect(step).not.toContainText("pluxy import");
  expect((await core.mgmt<Accounts>("GET", "/accounts")).body.accounts).toEqual(before);
  writeFileSync(file, text);
});

test("a found CLIProxyAPI setup is previewed, copied, and the kind its accounts need is ticked in Install", async ({
  page,
}) => {
  await openForCopy(page);
  await expect(page.getByRole("heading", { level: 1, name: "Set up pluxy" })).toBeVisible();
  await expect(screen(page, "found")).toContainText("CLIProxyAPI");
  await expect(screen(page, "found")).toContainText("2 accounts, not running");

  await openRail(page, "install");
  const claude = page.locator('[data-part="setup-pick"][data-pick="pluxy/claude"]');
  await claude.getByRole("checkbox").uncheck();
  await openRail(page, "switch");
  const step = switchStep(page);
  await expect(step).toHaveAttribute("data-state", "offer");
  await expect(step).toContainText("with 2 accounts. It is not running right now.");
  await expect(step.getByRole("radio")).toHaveCount(2);
  await expect(step.getByRole("radio", { checked: true })).toHaveCount(0);

  await card(page, "copy").check();
  await expect(step).toHaveAttribute("data-state", "preview");
  await expect(step).toHaveAttribute("data-mode", "copy");
  await expect(step).toContainText("Nothing changes until you press “Copy now”.");
  const across = step.locator('[data-part="setup-switch-across"]');
  await expect(across).toContainText("2 Claude sign-ins");
  await expect(across).toContainText("1 key your tools use to connect to pluxy");
  await expect(across).toContainText("3 settings");
  await expect(across).toContainText("2 items are left out.");
  await step.getByText("Show every setting (8)").click();
  const every = step.locator('[data-part="setup-switch-every"]');
  await expect(every).toContainText("Sign-in file claude-work.json");
  await expect(every).toContainText("listen cannot change while core runs");
  await expect(every).toContainText("qwen-a.json");
  await expect(page.locator("body")).not.toContainText("fake-c");
  expect((await core.mgmt<Accounts>("GET", "/accounts")).body.accounts).toEqual([]);

  await page.getByRole("button", { name: "Copy now", exact: true }).click();
  await expect(step).toHaveAttribute("data-state", "done");
  await expect(step).toContainText(
    "pluxy now has copies of CLIProxyAPI's accounts, keys and settings. CLIProxyAPI is as it was.",
  );
  await expect(step).toContainText("Next, install Claude: the copied accounts use it.");
  await expect(page.locator("body")).not.toContainText("fake-c");
  const accounts = (await core.mgmt<Accounts>("GET", "/accounts")).body.accounts;
  expect(accounts.map((a) => `${a.extension} ${a.id}`).sort()).toEqual([
    "pluxy/claude claude-home",
    "pluxy/claude claude-work",
  ]);

  await primary(page).click();
  await expect(screen(page, "install")).toBeVisible();
  await expect(claude.getByRole("checkbox")).toBeChecked();
  await page.getByRole("button", { name: "Install Claude", exact: true }).click();
  await expect(screen(page, "accounts")).toBeVisible();
  await expect(page.locator('[data-part="setup-provider"][data-provider="claude"]')).toContainText(
    "2 accounts",
  );

  await page.reload();
  await openRail(page, "switch");
  await expect(step).toHaveAttribute("data-state", "offer");
  await expect(step).toContainText("You copied its accounts, keys and settings on");
});

test("Switch to pluxy previews, takes CLIProxyAPI's address for real, stays switched, and Switch back gives it back", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await openSwitch(page);
  const step = switchStep(page);
  const cpa = await found();
  expect(cpa.address).toMatch(/^127\.0\.0\.1:\d+$/);
  expect(cpa.address).not.toBe("127.0.0.1:8317");
  expect(cpa.switched).toBeUndefined();
  await expect(step).toContainText(`answers at ${cpa.address}, where CLIProxyAPI did`);
  expect(await answersAt(cpa.address, core.clientKey)).toBe(0);

  await card(page, "switch").check();
  await expect(step).toHaveAttribute("data-state", "preview");
  await expect(step).toHaveAttribute("data-mode", "switch");
  await expect(step).toContainText("Nothing changes until you press “Switch now”.");
  const steps = step.locator("li[data-status]");
  await expect(steps.filter({ hasText: "Bring across its accounts, keys and settings" })).toHaveAttribute(
    "data-status",
    "would",
  );
  await expect(steps.filter({ hasText: "Stop CLIProxyAPI" })).toHaveCount(0);
  await expect(
    steps.filter({ hasText: `pluxy answers at ${cpa.address}, where CLIProxyAPI did` }),
  ).toHaveAttribute("data-status", "would");
  await expect(page.locator("body")).not.toContainText("fake-c");
  expect((await found()).switched).toBeUndefined();
  expect(await answersAt(cpa.address, core.clientKey)).toBe(0);

  await page.getByRole("button", { name: "Switch now", exact: true }).click();
  await expect(step).toHaveAttribute("data-state", "done", { timeout: 45_000 });
  await expect(step).toContainText(
    `pluxy now answers at ${cpa.address}, where CLIProxyAPI did. Tools set up for CLIProxyAPI reach pluxy with no change.`,
  );
  const switched = (await found()).switched;
  expect(switched?.address).toBe(cpa.address);
  expect(switched?.before).toBe(`127.0.0.1:${corePort}`);
  expect(await answersAt(cpa.address, core.clientKey)).toBe(200);
  expect(await answersAt(cpa.address, "fake-cpa-client-key")).toBe(200);

  await primary(page).click();
  for (const reload of [false, true]) {
    if (reload) await page.reload();
    await openRail(page, "switch");
    await expect(step).toHaveAttribute("data-state", "switched");
    await expect(step).toContainText(`pluxy answers at ${cpa.address} in CLIProxyAPI's place`);
    await expect(step.getByRole("radio")).toHaveCount(0);
  }

  await step.getByRole("button", { name: "Switch back", exact: true }).click();
  await expect(step).toHaveAttribute("data-state", "back-preview");
  await expect(step).toContainText("Nothing changes until you press “Switch back now”.");
  await expect(step).toContainText(
    `CLIProxyAPI answers at ${cpa.address} again; pluxy moves to 127.0.0.1:${corePort}`,
  );
  await expect(step).not.toContainText("This page is open at");
  expect((await found()).switched).toBeDefined();
  await page.getByRole("button", { name: "Switch back now", exact: true }).click();
  await expect(step).toHaveAttribute("data-state", "back-done", { timeout: 45_000 });
  await expect(step).toContainText(
    `CLIProxyAPI answers at ${cpa.address} again; pluxy moves to 127.0.0.1:${corePort}.`,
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
  await primary(page).click();
  await openRail(page, "switch");
  await expect(step).toHaveAttribute("data-state", "offer");
  await expect(step.getByRole("radio")).toHaveCount(2);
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
  await openRail(page, "switch");
  const step = switchStep(page);
  await expect(step).toHaveAttribute("data-state", "switched");
  await step.getByRole("button", { name: "Switch back", exact: true }).click();
  const own = `${core.base}/panel/`;
  await expect(step).toContainText(
    `This page is open at ${cpa.address}. Once pluxy leaves it, open pluxy at ${own}.`,
  );
  await page.getByRole("button", { name: "Switch back now", exact: true }).click();
  const link = step.getByRole("link", { name: own, exact: true });
  await expect(step).toHaveAttribute("data-state", /^back-(done|lost)$/, { timeout: 45_000 });
  await expect(link).toBeVisible();
  expect((await found()).switched).toBeUndefined();
  expect(await freeToTake(cpa.address)).toBe(true);
  await link.click();
  await expect(page).toHaveURL(own);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/setup`);
  await openRail(page, "switch");
  await expect(step).toHaveAttribute("data-state", "offer");
});

test("Finish later ends the first run and leaves a card on Home; Setup reopened is the wizard with a way out", async ({
  page,
}) => {
  const cpa = await found();
  const copied = await core.mgmt("POST", "/setup/import", { config: cpa.config, auth_dir: cpa.auth_dir });
  expect(copied.status).toBe(200);
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/setup`);
  await expect(page.locator('[data-part="setup-step"]')).toBeVisible();
  await page.getByRole("button", { name: "Finish later", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Home" })).toBeVisible();
  await expect(nav(page)).toBeVisible();
  expect((await core.mgmt<{ first_run: boolean }>("GET", "/setup")).body.first_run).toBe(false);
  const later = page.locator('[data-part="setup-later"]');
  await expect(later).toContainText("Finish setting up pluxy");
  await expect(later).toContainText("Coding tools");
  await expect(later.locator("li").filter({ hasText: "Switch from CLIProxyAPI" })).toHaveAttribute(
    "data-state",
    "done",
  );
  await later.getByRole("link", { name: "Continue setup" }).click();
  await expect(page).toHaveURL(/#\/setup$/);
  await expect(page.locator('[data-part="flow-frame"]')).toBeVisible();
  await expect(nav(page)).toHaveCount(0);
  await page.goto(`${core.base}/panel/#/`);
  await later.getByRole("button", { name: "Hide" }).click();
  await expect(later).toHaveCount(0);
  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: "Home" })).toBeVisible();
  await expect(later).toHaveCount(0);
  await goTo(page, "Setup");
  await expect(page.locator('[data-part="flow-frame"]')).toBeVisible();
  await expect(page.locator('[data-part="setup-step"]')).toHaveCount(1);
  await expect(page.locator('[data-part="setup-rail"] li')).toHaveCount(6);
  await expect(page.getByRole("button", { name: "Finish later" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Close setup" })).toBeVisible();
});
