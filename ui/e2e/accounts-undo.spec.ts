import { expect, type Page, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const bar = (page: Page) => page.getByRole("toolbar", { name: "Actions for the selected accounts" });
const action = (page: Page, name: string) => bar(page).getByRole("button", { name, exact: true });
const pick = (page: Page, name: string) =>
  page.getByRole("checkbox", { name: `Select ${name}`, exact: true });
const notices = (page: Page) => page.getByRole("region", { name: "Notifications" });
const notice = (page: Page, words: string) => notices(page).getByRole("status").filter({ hasText: words });
const undo = (page: Page) => notices(page).getByRole("button", { name: "Undo", exact: true });
const turnedOff = async () =>
  (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts
    .filter((a) => a.disabled)
    .map((a) => a.id)
    .sort();
const setDisabled = (id: string, disabled: boolean) => core.mgmt("PATCH", `/accounts/${id}`, { disabled });

async function picking(page: Page) {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await page.getByRole("button", { name: "Select", exact: true }).click();
}

test.beforeEach(async () => {
  for (const id of await turnedOff()) if (id !== "claude-team") await setDisabled(id, false);
  expect(await turnedOff()).toEqual(["claude-team"]);
});

test("Undo with the keyboard puts back what Turn off changed, and focus returns to where it came from", async ({
  page,
}) => {
  await picking(page);
  await action(page, "Select all").click();
  await action(page, "Turn off").focus();
  await page.keyboard.press("Enter");
  await expect(notice(page, "Turned off 13 accounts")).toBeVisible();
  expect(await turnedOff()).toHaveLength(14);
  await expect(undo(page)).toHaveAccessibleDescription("Turned off 13 accounts");
  await expect(action(page, "Turn off")).toBeFocused();

  let presses = 0;
  while (!(await undo(page).evaluate((el) => el === document.activeElement))) {
    await page.keyboard.press("Tab");
    expect(++presses, "Undo is far from the button that did it").toBeLessThan(10);
  }
  await page.keyboard.press("Enter");
  await expect(notice(page, "Turned 13 accounts back on")).toBeVisible();
  expect(await turnedOff()).toEqual(["claude-team"]);
  await expect(action(page, "Done")).toBeFocused();
  await expect(page.locator('[data-part="account-row"][data-status="off"]')).toHaveCount(1);
  await expect(notices(page).getByRole("status")).toHaveCount(0);
});

test("Undo after Turn on turns off only what was off", async ({ page }) => {
  await picking(page);
  await pick(page, "Team seat").check();
  await pick(page, "Work").check();
  await action(page, "Turn on").click();
  await expect(notice(page, "Turned on Team seat")).toBeVisible();
  expect(await turnedOff()).toEqual([]);
  await undo(page).click();
  await expect(notice(page, "Turned 1 account back off")).toBeVisible();
  expect(await turnedOff()).toEqual(["claude-team"]);
});

test("Turn on leaves a newer pause in place when another client replaces the selected pause", async ({
  page,
}) => {
  await picking(page);
  await pick(page, "Team seat").check();
  expect((await setDisabled("claude-team", false)).status).toBe(200);
  expect((await setDisabled("claude-team", true)).status).toBe(200);
  await action(page, "Turn on").click();
  await expect(page.getByRole("alert")).toContainText("Team seat");
  expect(await turnedOff()).toEqual(["claude-team"]);
  await expect(undo(page)).toHaveCount(0);
});

test("Undo restores each pause as it stood at Turn on, except those that have ended", async ({ page }) => {
  const now = Date.now();
  const until = new Date(now + 3_600_000).toISOString().replace("Z", "123456Z");
  const pause = async (id: string, deadline: string) =>
    core.mgmt("PATCH", `/accounts/${id}`, { disabled: true, disabled_until: deadline });
  expect((await pause("work-max", until)).status).toBe(200);
  expect((await pause("home-max", new Date(now + 60_000).toISOString())).status).toBe(200);
  await picking(page);
  for (const name of ["Team seat", "Work", "Home", "Main"]) await pick(page, name).check();
  await action(page, "Turn on").click();
  await expect(notice(page, "Turned on 3 accounts")).toBeVisible();
  expect(await turnedOff()).toEqual([]);
  await page.clock.setFixedTime(new Date(now + 120_000));
  await undo(page).click();
  await expect(undo(page)).toHaveCount(0);
  await expect(notices(page)).toContainText("back off");
  expect(await turnedOff()).toEqual(["claude-team", "work-max"]);
  const restored = (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts;
  expect(restored.find((a) => a.id === "work-max")?.disabled_until).toBe(until);
  expect(restored.find((a) => a.id === "claude-team")?.disabled_until).toBeUndefined();
});

test("Turn on in the row offers Undo for the remaining pause", async ({ page }) => {
  const until = Date.now() + 3_600_000;
  await core.mgmt("PATCH", "/accounts/work-max", {
    disabled: true,
    disabled_until: new Date(until).toISOString(),
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await page.getByRole("button", { name: "Turn on: Work" }).press("Enter");
  await expect(notice(page, "Turned on Work")).toBeVisible();
  await undo(page).click();
  await expect(notice(page, "Turned 1 account back off")).toBeVisible();
  const work = await core.mgmt<{ account: Account }>("GET", "/accounts/work-max");
  expect(Date.parse(work.body.account.disabled_until ?? "")).toBe(until);
});

test("an account someone else turned off before the action stays off after Undo", async ({ page }) => {
  await picking(page);
  await pick(page, "Work").check();
  await pick(page, "Home").check();
  await setDisabled("work-max", true);
  await action(page, "Turn off").click();
  await expect(notice(page, "Turned off Home")).toBeVisible();
  await undo(page).click();
  await expect(notice(page, "Turned 1 account back on")).toBeVisible();
  expect(await turnedOff()).toEqual(["claude-team", "work-max"]);
});

test("Undo skips a new indefinite pause, even when another client replaces it during Undo", async ({
  page,
}) => {
  await picking(page);
  for (const name of ["Work", "Home", "Main"]) await pick(page, name).check();
  await action(page, "Turn off").click();
  await expect(notice(page, "Turned off 3 accounts")).toBeVisible();

  const replace = async (id: string) => {
    expect((await setDisabled(id, false)).status).toBe(200);
    expect((await setDisabled(id, true)).status).toBe(200);
  };
  await replace("work-max");
  const path = "/accounts/codex-pro";
  const priority = async () => (await core.mgmt<{ account: Account }>("GET", path)).body.account.priority;
  const previous = await priority();
  const next = (previous ?? 0) + 1;
  expect((await core.mgmt("PATCH", path, { priority: next })).status).toBe(200);
  await page.route("**/v0/management/accounts/home-max", async (route) => {
    if (route.request().method() === "PATCH") await replace("home-max");
    await route.continue();
  });
  const reply = page.waitForResponse(
    (r) => r.url().endsWith("/accounts/home-max") && r.request().method() === "PATCH",
  );
  await undo(page).click();
  expect((await reply).status()).toBe(409);
  await expect(notices(page)).toContainText("Turned 1 account back on");
  expect(await turnedOff()).toEqual(["claude-team", "home-max", "work-max"]);
  await expect(notices(page)).toContainText("Skipped 2 accounts");
  expect(await priority()).toBe(next);
  expect((await core.mgmt("PATCH", path, { priority: previous ?? null })).status).toBe(200);
});

test("Undo after a partial failure covers what was turned off, and still works from another page", async ({
  page,
}) => {
  await page.route("**/v0/management/accounts/work-max", (route) =>
    route.request().method() === "PATCH"
      ? route.fulfill({ status: 409, json: { error: { code: "conflict", message: "refused" } } })
      : route.continue(),
  );
  await picking(page);
  await pick(page, "Work").check();
  await pick(page, "Home").check();
  await action(page, "Turn off").click();
  await expect(page.getByRole("alert")).toHaveText("Work: refused");
  await expect(notice(page, "Turned off Home")).toBeVisible();
  expect(await turnedOff()).toEqual(["claude-team", "home-max"]);
  await goTo(page, "Usage");
  await undo(page).click();
  await expect(notice(page, "Turned 1 account back on")).toBeVisible();
  expect(await turnedOff()).toEqual(["claude-team"]);
});

test("a second action takes the first Undo with it, and Remove and Try again now offer none", async ({
  page,
}) => {
  await page.route("**/v0/management/accounts/home-max", (route) =>
    route.request().method() === "DELETE" ? route.fulfill({ status: 204 }) : route.continue(),
  );
  await picking(page);
  await pick(page, "Home").check();
  await action(page, "Turn off").click();
  await expect(notice(page, "Turned off Home")).toBeVisible();
  await pick(page, "Work").check();
  await action(page, "Turn on").click();
  await expect(notice(page, "Turned on Home")).toBeVisible();
  await expect(undo(page)).toHaveCount(1);
  await action(page, "Try again now").click();
  await expect(undo(page)).toHaveCount(0);
  await pick(page, "Work").uncheck();
  await action(page, "Remove…").click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove", exact: true }).click();
  await expect(action(page, "Remove…")).toBeDisabled();
  await expect(notices(page).getByRole("status")).toHaveCount(0);
});

test("an action pressed while Undo is failing takes that Undo's second offer with it", async ({ page }) => {
  let refuse = () => {};
  const held = new Promise<void>((resolve) => {
    refuse = resolve;
  });
  await page.route("**/v0/management/accounts/work-max", async (route) => {
    if (route.request().method() !== "PATCH" || route.request().postDataJSON().disabled)
      return route.continue();
    await held;
    await route.fulfill({ status: 409, json: { error: { code: "conflict", message: "refused" } } });
  });
  await picking(page);
  await pick(page, "Work").check();
  await action(page, "Turn off").click();
  await undo(page).click();
  await action(page, "Turn off").click();
  await expect(action(page, "Turn off")).toHaveAttribute("aria-busy", "true");
  refuse();
  await expect(action(page, "Turn off")).not.toHaveAttribute("aria-busy", "true");
  await expect(notices(page).getByRole("status")).toHaveCount(0);
  expect(await turnedOff()).toEqual(["claude-team", "work-max"]);
});

test("Undo stays while the focus is on it, and Dismiss gives the focus back", async ({ page }) => {
  await page.clock.install();
  await picking(page);
  await pick(page, "Home").check();
  await action(page, "Turn off").focus();
  await page.keyboard.press("Enter");
  await expect(undo(page)).toBeVisible();
  await page.clock.runFor(15_000);
  await expect(undo(page)).toBeVisible();
  await action(page, "Done").focus();
  while (!(await undo(page).evaluate((el) => el === document.activeElement)))
    await page.keyboard.press("Tab");
  await undo(page).hover();
  await page.mouse.move(0, 0);
  await page.clock.runFor(60_000);
  await expect(undo(page)).toBeFocused();
  await page.keyboard.press("Tab");
  await page.clock.runFor(21_000);
  await expect(notices(page).getByRole("button", { name: "Dismiss" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(undo(page)).toHaveCount(0);
  await expect(action(page, "Done")).toBeFocused();

  await action(page, "Turn on").click();
  await expect(undo(page)).toBeVisible();
  await undo(page).hover();
  await undo(page).focus();
  await action(page, "Done").focus();
  await page.clock.runFor(21_000);
  await expect(undo(page)).toBeVisible();
  await page.mouse.move(0, 0);
  await page.clock.runFor(21_000);
  await expect(undo(page)).toHaveCount(0);
});

for (const width of [1440, 390])
  test(`a row is turned off, put first and renamed from the list at ${width} px, and each can be undone`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    const work = async () =>
      (await core.mgmt<{ account: Account }>("GET", "/accounts/work-max")).body.account;
    const before = await work();
    const choose = async (item: string) => {
      await page.getByRole("button", { name: "More for Work", exact: true }).click();
      await page.getByRole("menuitem", { name: item, exact: true }).click();
    };

    await choose("Turn off");
    await expect(notice(page, "Turned off Work")).toBeVisible();
    expect(await turnedOff()).toEqual(["claude-team", "work-max"]);
    await undo(page).click();
    await expect.poll(turnedOff).toEqual(["claude-team"]);

    await choose("Use first");
    await expect(notice(page, "Work is used first for Claude")).toBeVisible();
    expect((await work()).priority ?? 0).toBeGreaterThan(before.priority ?? 0);
    await page
      .getByRole("status")
      .filter({ hasText: "Work is used first" })
      .getByRole("button", { name: "Undo" })
      .click();
    await expect.poll(async () => (await work()).priority).toBe(before.priority);

    await choose("Rename…");
    const dialog = page.getByRole("dialog", { name: "Rename Work", exact: true });
    await dialog.getByRole("textbox").fill("Office");
    await dialog.getByRole("button", { name: "Save", exact: true }).click();
    await expect(notice(page, "Renamed to Office")).toBeVisible();
    expect((await work()).label).toBe("Office");
    await page
      .getByRole("status")
      .filter({ hasText: "Renamed to Office" })
      .getByRole("button", { name: "Undo" })
      .click();
    await expect.poll(async () => (await work()).label).toBe(before.label);
  });

test("a name typed before a concurrent rename stays in the dialog until confirmed", async ({ page }) => {
  const path = "/accounts/home-max";
  const read = async () => (await core.mgmt<{ account: Account }>("GET", path)).body.account.label;
  const before = await read();
  await openPanel(page, core, "/panel/#/accounts/home-max");
  await signIn(page, core);
  await page.getByRole("button", { name: "Rename", exact: true }).click();
  const dialog = page.getByRole("dialog");
  const name = dialog.getByRole("textbox");
  await name.fill("Orchard");
  expect((await core.mgmt("PATCH", path, { label: "Grove" })).status).toBe(200);
  const save = page.waitForResponse((r) => r.url().endsWith(path) && r.request().method() === "PATCH");
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  expect((await save).status()).toBe(409);
  await expect(name).toHaveValue("Orchard");
  await expect(dialog).toContainText("Grove");
  expect(await read()).toBe("Grove");
  await dialog.getByRole("button", { name: "Save my name" }).click();
  await expect(dialog).toHaveCount(0);
  expect(await read()).toBe("Orchard");
  expect((await core.mgmt("PATCH", path, { label: before })).status).toBe(200);
});

test("Undo of a rename leaves a more recent name intact", async ({ page }) => {
  const path = "/accounts/work-max";
  const read = async () => (await core.mgmt<{ account: Account }>("GET", path)).body.account;
  const before = await read();
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await page.getByRole("button", { name: "More for Work", exact: true }).click();
  await page.getByRole("menuitem", { name: "Rename…", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox").fill("Office");
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(notice(page, "Renamed to Office")).toBeVisible();
  expect((await core.mgmt("PATCH", path, { label: "New office" })).status).toBe(200);
  const rejected = page.waitForResponse((r) => r.url().endsWith(path) && r.request().method() === "PATCH");
  await undo(page).click();
  expect((await rejected).status()).toBe(409);
  expect((await read()).label).toBe("New office");
  expect((await core.mgmt("PATCH", path, { label: before.label })).status).toBe(200);
});

for (const step of ["Use first", "Undo"] as const)
  test(`${step} leaves a newer priority intact`, async ({ page }) => {
    const path = "/accounts/work-max";
    const read = async () => (await core.mgmt<{ account: Account }>("GET", path)).body.account;
    const previous = await read();
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    const first = async () => {
      await page.getByRole("button", { name: "More for Work", exact: true }).click();
      await page.getByRole("menuitem", { name: "Use first", exact: true }).click();
    };
    if (step === "Undo") {
      await first();
      await expect(notice(page, "Work is used first")).toBeVisible();
    }
    await page.route(
      `**/v0/management${path}`,
      async (route) => {
        if (route.request().method() === "PATCH")
          expect((await core.mgmt("PATCH", path, { priority: 608 })).status).toBe(200);
        await route.continue();
      },
      { times: 1 },
    );
    const reply = page.waitForResponse((r) => r.url().endsWith(path) && r.request().method() === "PATCH");
    if (step === "Undo") await undo(page).click();
    else await first();
    expect((await reply).status()).toBe(409);
    expect((await read()).priority).toBe(608);
    await expect(notices(page)).toContainText("Could not change Work");
    expect((await core.mgmt("PATCH", path, { priority: previous.priority ?? null })).status).toBe(200);
  });
