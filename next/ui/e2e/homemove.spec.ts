import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test } from "@playwright/test";
import { goTo, openAccount, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

const shots = process.env.HOME_MOVE_SHOTS;

function backupRecord(id: string) {
  return {
    format: 0,
    id,
    extension: "pluxy/codex",
    registration: `reg-${id}`,
    version: 1,
    state: "active",
    account: { id },
    credential: { kind: "oauth", access_token: `access-${id}`, refresh_token: `refresh-${id}` },
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  };
}

test("Devices makes this pluxy the home from a backup folder, after a confirmation that says what happens", async ({
  page,
}) => {
  const folder = mkdtempSync(join(tmpdir(), "pluxy-backup-"));
  writeFileSync(join(folder, "work.json"), JSON.stringify(backupRecord("work")));

  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const modal = settingsModal(page);
  await modal.getByRole("button", { name: "Make this pluxy the home" }).click();
  await expect(page.getByText("This pluxy unlinks from its old home")).toBeVisible();

  await page.locator('input[type="file"]').setInputFiles(folder);
  await expect(page.getByText("1 sign-ins")).toBeVisible();
  if (shots) {
    await page.emulateMedia({ colorScheme: "light" });
    await page.screenshot({ path: join(shots, "devices-make-home-light.png") });
    await page.emulateMedia({ colorScheme: "dark" });
    await page.screenshot({ path: join(shots, "devices-make-home-dark.png") });
  }

  await page.getByRole("button", { name: "Take these sign-ins" }).click();
  await expect(page.getByText("This pluxy is the home now, with 1 sign-ins.")).toBeVisible();
  const accounts = await core.mgmt<{ accounts: { id: string; source: string }[] }>("GET", "/accounts");
  expect(accounts.body.accounts.find((a) => a.id === "work")?.source).toBe("login");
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

  await move.getByRole("button", { name: "Move to home" }).click();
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
