import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test } from "@playwright/test";
import { goTo, openAccount, openPanel, signIn, useCore } from "./support";

const core = useCore();

const shots = process.env.HOME_MOVE_SHOTS;

function backupRecord(
  id: string,
  credential: Record<string, string> = {
    kind: "oauth",
    access_token: `access-${id}`,
    refresh_token: `refresh-${id}`,
  },
) {
  return {
    format: 0,
    id,
    extension: "pluxy/codex",
    registration: `reg-${id}`,
    version: 1,
    state: "active",
    account: { id },
    credential,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  };
}

test("Devices makes this pluxy your home from a backup folder, after a confirmation that says what happens", async ({
  page,
}) => {
  const folder = mkdtempSync(join(tmpdir(), "pluxy-backup-"));
  writeFileSync(join(folder, "work.json"), JSON.stringify(backupRecord("work")));

  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  await page.locator('[data-part="home-care"] summary').click();
  await page.getByRole("button", { name: "Restore the sign-ins" }).click();
  await expect(
    page.getByText("Choose your copy of the folder your old home kept its sign-ins in"),
  ).toBeVisible();

  const notes = join(folder, "notes.json");
  writeFileSync(notes, JSON.stringify({ note: "other file" }));
  const picker = page.locator('input[type="file"]');
  const confirm = page.getByRole("button", { name: "Make this pluxy your home" });
  await picker.setInputFiles(folder);
  await expect(page.getByText(": 2 JSON files")).toBeVisible();
  await confirm.click();
  await expect(page.getByText("pluxy could not restore a sign-in from notes.json")).toBeVisible();
  await expect(confirm).toBeDisabled();
  rmSync(notes);
  await picker.setInputFiles(folder);
  await expect(page.getByText(": 1 JSON file")).toBeVisible();
  await expect(page.getByText(/notes.json/)).toHaveCount(0);
  if (shots) {
    await page.emulateMedia({ colorScheme: "light" });
    await page.screenshot({ path: join(shots, "devices-make-home-light.png") });
    await page.emulateMedia({ colorScheme: "dark" });
    await page.screenshot({ path: join(shots, "devices-make-home-dark.png") });
  }

  await page.route("**/v0/management/home/take-over", async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as Record<string, unknown>;
    if (response.status() === 200) body.moves_cancelled = ["laptop"];
    await route.fulfill({ response, json: body });
  });
  await confirm.click();
  await expect(page.getByText("This pluxy is your home now, with 1 sign-in.")).toBeVisible();
  await expect(
    page.getByText("Moves to your old home cancelled, as the copy has no working sign-in from them: laptop."),
  ).toBeVisible();
  const accounts = await core.mgmt<{ accounts: { id: string; source: string }[] }>("GET", "/accounts");
  expect(accounts.body.accounts.find((a) => a.id === "work")?.source).toBe("login");
});

test("signing in again says when it cancelled the account's move to your home", async ({ page }) => {
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id: "moving",
    extension: "test/alpha",
    method: "browser",
    input: {},
  });
  expect(started.status).toBe(202);
  const sent = await core.mgmt("POST", `/logins/${started.body.login.id}/input`, {
    input: { redirect_url: "http://localhost/callback?code=ok" },
  });
  expect(sent.status).toBe(204);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`)).body.login
          .state,
    )
    .toBe("done");

  await page.route("**/v0/management/logins/*", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const body = (await response.json()) as { login?: Record<string, unknown> };
    if (body.login && body.login.id !== started.body.login.id && body.login.state === "done")
      body.login.move_cancelled = true;
    await route.fulfill({ response, json: body });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/accounts/moving/sign-in`);
  const signInPart = page.locator('[data-part="account-sign-in"]');
  await signInPart.getByRole("button", { name: "Start: Test browser", exact: true }).click();
  await signInPart.getByLabel("Address the browser ended on").fill("http://localhost/callback?code=ok");
  await signInPart.getByRole("button", { name: "Continue", exact: true }).click();
  await expect(
    page
      .getByRole("main")
      .getByText("Signed in again. This cancelled its move to your home", { exact: false }),
  ).toBeVisible();
});

test("an account this pluxy signed in to itself can be moved to its home from its page", async ({ page }) => {
  const taken = await core.mgmt("POST", "/home/take-over", { accounts: [backupRecord("mine")] });
  expect(taken.status).toBe(200);

  await page.route("**/v0/management/link", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const body = (await (await route.fetch()).json()) as Record<string, unknown>;
    body.state = "linked";
    body.connection = "online";
    body.home = { core_id: "0".repeat(32), name: "Office", address: "https://office.example:7589" };
    await route.fulfill({ json: body });
  });

  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, "mine");
  await page.locator('[data-part="account-more"] summary').click();
  const move = page.locator('[data-part="account-move"]');
  await expect(move.getByText("Your home keeps this sign-in")).toBeVisible();
  if (shots) {
    await page.emulateMedia({ colorScheme: "light" });
    await move.screenshot({ path: join(shots, "account-move-light.png") });
    await page.emulateMedia({ colorScheme: "dark" });
    await move.screenshot({ path: join(shots, "account-move-dark.png") });
  }

  await move.getByRole("button", { name: "Move to your home" }).click();
  await expect(page.getByText("Office takes this sign-in, refresh token included")).toBeVisible();
  if (shots) {
    await page.emulateMedia({ colorScheme: "light" });
    await page.screenshot({ path: join(shots, "account-move-dialog-light.png") });
    await page.emulateMedia({ colorScheme: "dark" });
    await page.screenshot({ path: join(shots, "account-move-dialog-dark.png") });
  }
  await page.getByRole("button", { name: "Move the sign-in" }).click();
  await expect(page.getByRole("dialog").getByRole("alert")).toHaveText("this pluxy is not linked to a home");
  const still = await core.mgmt<{ accounts: { id: string; source: string }[] }>("GET", "/accounts");
  expect(still.body.accounts.find((a) => a.id === "mine")?.source).toBe("login");
});

test("an API-key account's Move dialog names its key, and its page follows the move without a reload", async ({
  page,
}) => {
  const taken = await core.mgmt("POST", "/home/take-over", {
    accounts: [backupRecord("keyed", { kind: "api_key", api_key: "sk-test-key" })],
  });
  expect(taken.status).toBe(200);

  await page.route("**/v0/management/link", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const body = (await (await route.fetch()).json()) as Record<string, unknown>;
    body.state = "linked";
    body.connection = "online";
    body.home = { core_id: "0".repeat(32), name: "Office", address: "https://office.example:7589" };
    await route.fulfill({ json: body });
  });
  let moved = false;
  let readsSinceMove = 0;
  await page.route("**/v0/management/accounts/keyed/move-to-home", async (route) => {
    moved = true;
    await route.fulfill({ json: { account: "keyed", home: { name: "Office" } } });
  });
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET" || !moved) return route.fallback();
    readsSinceMove++;
    const body = (await (await route.fetch()).json()) as { accounts: { id: string; source: string }[] };
    body.accounts = body.accounts.filter((a) => a.id !== "keyed" || readsSinceMove >= 3);
    for (const a of body.accounts) if (a.id === "keyed") a.source = "home";
    await route.fulfill({ json: body });
  });

  await openPanel(page, core);
  await signIn(page, core);
  await openAccount(page, "keyed");
  await page.locator('[data-part="account-more"] summary').click();
  const move = page.locator('[data-part="account-move"]');
  await expect(move.getByText("Your home keeps this API key and lends it back to this pluxy.")).toBeVisible();
  await move.getByRole("button", { name: "Move to your home" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText("Office takes this API key and lends it back to this pluxy.")).toBeVisible();
  await expect(dialog).not.toContainText(/refresh/i);
  await expect(dialog.getByRole("button", { name: "Move the sign-in" })).toHaveCount(0);

  await dialog.getByRole("button", { name: "Move the API key" }).click();
  await expect(page.getByText("This account is not in pluxy.")).toHaveCount(0);
  await expect(page.locator('[data-part="account-page"]').getByText("From your home").first()).toBeVisible();
  expect(readsSinceMove).toBeGreaterThanOrEqual(3);
  await expect(page.getByText("This account is not in pluxy.")).toHaveCount(0);
});
