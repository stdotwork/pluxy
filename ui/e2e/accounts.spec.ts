import { expect, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import type { RoutePlan } from "../kit/api/route";
import { accountPanel, accountRow, factsShown, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

const listed = async () => (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts;

async function addKeys(prefix: string, count: number) {
  for (let n = 1; n <= count; n++) {
    const suffix = String(n).padStart(2, "0");
    expect(
      (
        await core.mgmt("POST", "/accounts", {
          id: `${prefix}-${suffix}`,
          extension: "test/local",
          method: "api_key",
          input: { api_key: `k-${suffix}`, label: `${prefix}-${suffix}` },
        })
      ).status,
    ).toBe(202);
  }
  await expect
    .poll(async () => (await listed()).filter((a) => a.id.startsWith(`${prefix}-`)).length)
    .toBe(count);
}

for (const theme of ["default", "terminal"]) {
  test(`Find an account, Select and its actions in ${theme}`, async ({ page }) => {
    await addKeys("bulk", 8);
    await page.addInitScript((id) => localStorage.setItem("pluxy.theme", `pluxy/${id}`), theme);
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    await expect(page.locator('[data-part="account-facts"]')).toHaveCount(0);
    await expect(page.locator('[data-part="account-row"][data-status="serving"]')).toHaveCount(11);

    const find = page.getByPlaceholder("Find an account");
    const bulk = (await listed()).find((a) => a.id === "bulk-05");
    await find.fill(bulk?.public_id ?? "");
    await expect(page.locator('[data-part="account-row"]')).toHaveCount(1);
    await expect(accountRow(page, "bulk-05")).toBeVisible();
    await find.fill("alpha");
    await expect(page.locator('[data-part="account-row"]')).toHaveCount(2);
    await find.fill("no-such-account");
    await expect(page.getByText('No account matches "no-such-account".')).toBeVisible();
    await page
      .getByRole("main")
      .locator('[data-part="empty"]')
      .getByRole("button", { name: "Clear search", exact: true })
      .click();
    await expect(page.locator('[data-part="account-row"]')).toHaveCount(11);

    await page.getByRole("button", { name: "Select", exact: true }).click();
    const bar = page.getByRole("toolbar", { name: "Actions for the selected accounts" });
    for (const id of ["bulk-01", "bulk-02", "alpha-1"])
      await page.getByRole("checkbox", { name: `Select ${id}`, exact: true }).check();
    await expect(bar).toContainText("3 selected");
    await bar.getByRole("button", { name: "Turn off", exact: true }).click();
    await expect
      .poll(async () =>
        (await listed())
          .filter((a) => a.disabled)
          .map((a) => a.id)
          .sort(),
      )
      .toEqual(["alpha-1", "bulk-01", "bulk-02"]);
    await bar.getByRole("button", { name: "Done", exact: true }).click();
    await expect(page.locator('[data-part="account-row"][data-status="off"]')).toHaveCount(3);
    await expect.poll(() => factsShown(page)).toBe("All11Ready8Turned off3");
    if (process.env.P2A_SHOTS)
      await page.screenshot({ path: `${process.env.P2A_SHOTS}/${theme}-list.png`, fullPage: true });

    await page.getByRole("button", { name: "Select", exact: true }).click();
    for (const id of ["bulk-01", "bulk-02", "alpha-1"])
      await page.getByRole("checkbox", { name: `Select ${id}`, exact: true }).check();
    await bar.getByRole("button", { name: "Turn on", exact: true }).click();
    await expect.poll(async () => (await listed()).filter((a) => a.disabled).length).toBe(0);

    for (const id of ["bulk-03", "alpha-2"])
      await page.getByRole("checkbox", { name: `Select ${id}`, exact: true }).check();
    await bar.getByRole("button", { name: "Remove…", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Remove 3 accounts?" });
    await expect(dialog).toContainText(
      "pluxy deletes their saved sign-ins. To use them again, add them again.",
    );
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect((await listed()).length).toBe(11);
    await bar.getByRole("button", { name: "Remove…", exact: true }).click();
    await dialog.getByRole("button", { name: "Remove", exact: true }).click();
    await expect
      .poll(async () => (await listed()).map((a) => a.id).sort())
      .toEqual(
        ["alpha-1", "alpha-2", "local-1", ...["04", "05", "06", "07", "08"].map((n) => `bulk-${n}`)].sort(),
      );
    await expect(page.getByText("Skipped 2 accounts set in pluxy's settings file.")).toBeVisible();
    await bar.getByRole("button", { name: "Done", exact: true }).click();
    for (const n of ["04", "05", "06", "07", "08"])
      expect((await core.mgmt("DELETE", `/accounts/bulk-${n}`)).status).toBe(204);
  });
}

test("Select acts on one account after another and keeps every failure on screen", async ({ page }) => {
  await addKeys("failure", 4);
  let active = 0;
  let most = 0;
  await page.route("**/v0/management/accounts/failure-*", async (route) => {
    if (route.request().method() !== "PATCH") return route.continue();
    active++;
    most = Math.max(most, active);
    const id = route.request().url().split("/").at(-1);
    if (id === "failure-01" || id === "failure-03") {
      await route.fulfill({
        status: 409,
        contentType: "application/json",
        body: JSON.stringify({ error: { code: "conflict", message: `Update refused for ${id}` } }),
      });
    } else {
      const response = await route.fetch();
      await route.fulfill({ response });
    }
    active--;
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await page.getByRole("button", { name: "Select", exact: true }).click();
  for (let n = 1; n <= 4; n++)
    await page.getByRole("checkbox", { name: `Select failure-0${n}`, exact: true }).check();
  await page.getByRole("toolbar").getByRole("button", { name: "Turn off", exact: true }).click();
  await expect
    .poll(async () => (await page.getByRole("alert").allTextContents()).sort())
    .toEqual(["failure-01: Update refused for failure-01", "failure-03: Update refused for failure-03"]);
  expect(most).toBe(1);
  expect(
    (await listed())
      .filter((a) => a.id.startsWith("failure-") && a.disabled)
      .map((a) => a.id)
      .sort(),
  ).toEqual(["failure-02", "failure-04"]);
  for (let n = 1; n <= 4; n++)
    expect((await core.mgmt("DELETE", `/accounts/failure-0${n}`)).status).toBe(204);
});

test("an account set in the settings file offers no Remove… on its page; one added here asks first", async ({
  page,
}) => {
  await addKeys("gone", 1);
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/accounts/alpha-1`);
  await expect(page.locator('[data-part="account-page"]')).toContainText("Set in pluxy's settings file");
  await page.locator('[data-part="account-more"] summary').click();
  await expect(page.locator('[data-part="account-more"]')).toContainText(
    "Changes here are saved into pluxy's settings file. Its ID and key can only be changed in that file.",
  );
  await expect(page.getByRole("button", { name: "Remove…", exact: true })).toHaveCount(0);
  await page.goto(`${core.base}/panel/#/accounts/gone-01`);
  await page.locator('[data-part="account-more"] summary').click();
  const remove = page.getByRole("button", { name: "Remove…", exact: true });
  await remove.click();
  const dialog = page.getByRole("dialog", { name: "Remove gone-01?" });
  await expect(dialog).toContainText("pluxy deletes its saved sign-in. To use it again, add it again.");
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(remove).toBeFocused();
  expect((await listed()).some((a) => a.id === "gone-01")).toBe(true);
  await remove.click();
  await dialog.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(page).toHaveURL(/#\/accounts$/);
  await expect.poll(async () => (await listed()).some((a) => a.id === "gone-01")).toBe(false);
});

test("Accounts shows its list by default, and other lists keep their table", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");

  await expect(page.locator('[data-part="account-facts"]')).toHaveCount(0);
  await expect(page.locator('[data-part="account-row"]')).toHaveCount(3);
  await expect(page.locator('[data-part="account-card"]')).toHaveCount(0);
  await expect(page.locator(".accounts-page")).toHaveAttribute("data-view", "list");

  await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "fake-model", messages: [{ role: "user", content: "hi" }] }),
  }).then((r) => r.text());
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(page.getByRole("table").first()).toBeVisible();

  await page.goto(`${core.base}/panel/#/accounts`);
  await expect(page.locator(".accounts-page")).toHaveAttribute("data-view", "list");
  await expect(page.locator('[data-part="account-row"]')).toHaveCount(3);

  await page.setViewportSize({ width: 560, height: 800 });
  await expect(page.locator('[data-part="account-row"]')).toHaveCount(3);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
});

test("Select's sticky batch bar keeps the focused last row above it while scrolling", async ({ page }) => {
  const many = Array.from({ length: 12 }, (_, i) => ({
    id: `scroll-${String(i + 1).padStart(2, "0")}`,
    label: `scroll-${String(i + 1).padStart(2, "0")}`,
    extension: "test/alpha",
    source: "login",
    state: "active",
    refreshable: false,
  }));
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    return route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ accounts: many }),
    });
  });

  await page.setViewportSize({ width: 1280, height: 480 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await page.getByRole("button", { name: "Select", exact: true }).click();
  const bar = page.getByRole("toolbar", { name: "Actions for the selected accounts" });
  await expect(bar).toBeVisible();

  for (let i = 1; i <= many.length; i++) {
    const id = `scroll-${String(i).padStart(2, "0")}`;
    const box = page.getByRole("checkbox", { name: `Select ${id}`, exact: true });
    await box.evaluate((el) => (el as HTMLElement).focus());
    const focusedRect = await box.boundingBox();
    const barRect = await bar.boundingBox();
    expect(focusedRect).not.toBeNull();
    expect(barRect).not.toBeNull();
    expect((focusedRect?.y ?? 0) + (focusedRect?.height ?? 0)).toBeLessThanOrEqual(barRect?.y ?? 0);
  }

  await page.locator(".main").evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  const lastRowRect = await page.locator('[data-part="account-row"]').last().boundingBox();
  const endBarRect = await bar.boundingBox();
  expect(lastRowRect).not.toBeNull();
  expect(endBarRect).not.toBeNull();
  expect((lastRowRect?.y ?? 0) + (lastRowRect?.height ?? 0)).toBeLessThanOrEqual(endBarRect?.y ?? 0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
});

test("Accounts and Routing list accounts of one priority in the order core tries them under Fill first", async ({
  page,
}) => {
  for (const [id, label] of [
    ["fill-1", "Zebra"],
    ["fill-2", "Mango"],
    ["fill-3", "Apple"],
  ])
    await core.mgmt("POST", "/accounts", {
      id,
      extension: "test/alpha",
      method: "api_key",
      input: { api_key: `k-${id}`, label },
    });
  await expect.poll(async () => (await listed()).filter((a) => a.id.startsWith("fill-")).length).toBe(3);
  await core.mgmt("PATCH", "/settings", { routing: { strategy: "fill-first" } });
  const plan = await core.mgmt<RoutePlan>("GET", "/route?model=server-error");
  const tried = plan.body.order.map((s) => s.name);
  expect(tried).toEqual(["Zebra", "Mango", "Apple"]);

  await openPanel(page, core);
  await signIn(page, core);
  await page.evaluate(() => {
    location.hash = "#/routing?model=server-error";
  });
  const ordered = page.locator('[data-part="route-step"][data-account^="fill-"]');
  await expect(ordered).toHaveText(tried.map((name) => new RegExp(name ?? "")));
  await goTo(page, "Accounts");
  const names = page.locator('[data-part="account-row"] a.al-name[href*="pick=fill-"]');
  await expect(names).toHaveText(tried.map((name) => name ?? ""));
});

test("an account opens beside the list, is acted on there, and Escape gives the list its focus back", async ({
  page,
}) => {
  await core.mgmt("POST", "/accounts", {
    id: "beside-1",
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "k-beside", label: "Beside" },
  });
  await expect.poll(async () => (await listed()).some((a) => a.id === "beside-1")).toBe(true);
  await page.setViewportSize({ width: 1440, height: 900 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const name = accountRow(page, "beside-1").locator("a.al-name");
  await name.focus();
  await page.keyboard.press("Enter");
  const panel = accountPanel(page);
  await expect(panel.getByRole("heading", { level: 2, name: "Beside" })).toBeVisible();
  await expect(accountRow(page, "beside-1")).toBeVisible();
  await expect(panel.getByText("What used it", { exact: true })).toBeVisible();
  await expect(panel.getByText("server-error", { exact: true })).toBeVisible();

  await panel.getByRole("button", { name: "Turn off Beside", exact: true }).click();
  await page.getByRole("menuitem", { name: "Until I turn it on", exact: true }).click();
  await expect.poll(async () => (await listed()).find((a) => a.id === "beside-1")?.disabled).toBe(true);
  await panel.getByRole("button", { name: "Turn on Beside", exact: true }).click();
  await expect
    .poll(async () => (await listed()).find((a) => a.id === "beside-1")?.disabled ?? false)
    .toBe(false);

  await page.reload();
  await expect(panel.getByRole("heading", { level: 2, name: "Beside" })).toBeVisible();
  await panel.getByRole("button", { name: "More for Beside", exact: true }).focus();
  await page.keyboard.press("Escape");
  await expect(panel).toHaveCount(0);
  await expect(name).toBeFocused();
  expect(new URL(page.url()).hash).toBe("#/accounts");
});

test("on a phone an account takes the list's place, and both Back buttons return to it", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const row = accountRow(page, "alpha-1");
  await row.locator("a.al-name").click();
  await expect(accountPanel(page)).toBeVisible();
  await expect(row).toBeHidden();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
  await accountPanel(page).getByRole("button", { name: "Back to the list", exact: true }).click();
  await expect(row).toBeVisible();
  await row.locator("a.al-name").click();
  await expect(row).toBeHidden();
  await page.goBack();
  await expect(row).toBeVisible();
});
