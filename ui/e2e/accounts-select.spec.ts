import { expect, type Page, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const select = (page: Page) => page.getByRole("button", { name: "Select", exact: true });
const bar = (page: Page) => page.getByRole("toolbar", { name: "Actions for the selected accounts" });
const action = (page: Page, name: string) => bar(page).getByRole("button", { name, exact: true });
const pick = (page: Page, name: string) =>
  page.getByRole("checkbox", { name: `Select ${name}`, exact: true });
const rows = (page: Page) => page.locator('[data-part="account-row"]');
const listed = async () => (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts;
const turnedOff = async () =>
  (await listed())
    .filter((a) => a.disabled)
    .map((a) => a.id)
    .sort();
const rowTops = (page: Page) =>
  rows(page).evaluateAll((all) => all.map((row) => Math.round(row.getBoundingClientRect().top)));

async function openAccounts(page: Page, address = "") {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await expect(rows(page)).toHaveCount(14);
  if (address) await page.goto(`${core.base}/panel/#/accounts${address}`);
}

async function tabTo(page: Page, name: string, most: number) {
  for (let n = 0; n < most; n++) {
    await page.keyboard.press("Tab");
    const at = await page.evaluate(() => {
      const el = document.activeElement;
      return el?.getAttribute("aria-label") ?? el?.textContent;
    });
    if (at === name) return;
  }
  throw new Error(`${name} is more than ${most} presses of Tab away`);
}

for (const [width, address] of [
  [1440, "?provider=demo%2Fclaude"],
  [1366, ""],
  [1024, ""],
  [768, ""],
  [390, ""],
  [360, ""],
  [320, ""],
] as const)
  test(`Select and Done leave every row where it was at ${width} px${address}`, async ({ page }) => {
    await openAccounts(page, address);
    await page.setViewportSize({ width, height: 800 });
    const before = await rowTops(page);
    const at = await select(page).boundingBox();
    await select(page).click();
    await expect(bar(page)).toBeVisible();
    expect(await rowTops(page)).toEqual(before);
    expect(await select(page).boundingBox()).toEqual(at);
    await expect(select(page)).toHaveAttribute("aria-pressed", "true");
    await select(page).click();
    await expect(bar(page)).toHaveCount(0);
    expect(await rowTops(page)).toEqual(before);
  });

test("accounts are turned off together and on again with the keyboard alone, and focus is never lost", async ({
  page,
}) => {
  await openAccounts(page);
  expect(await turnedOff()).toEqual(["claude-team"]);
  await select(page).focus();
  await page.keyboard.press("Enter");
  await expect(select(page)).toBeFocused();
  await tabTo(page, "Select Home", 20);
  await page.keyboard.press("Space");
  await tabTo(page, "Select Work", 4);
  await page.keyboard.press("Space");
  await expect(bar(page)).toContainText("2 selected");
  await tabTo(page, "Turn off", 24);
  await page.keyboard.press("Enter");
  await expect.poll(turnedOff).toEqual(["claude-team", "home-max", "work-max"]);
  await expect(rows(page).and(page.locator('[data-status="off"]'))).toHaveCount(3);
  await expect(action(page, "Turn off")).toBeFocused();

  await page.keyboard.press("Shift+Tab");
  await expect(action(page, "Turn on")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect.poll(turnedOff).toEqual(["claude-team"]);
  await expect(rows(page).and(page.locator('[data-status="off"]'))).toHaveCount(1);
  await expect(action(page, "Turn on")).toBeFocused();

  await tabTo(page, "Done", 5);
  await page.keyboard.press("Enter");
  await expect(bar(page)).toHaveCount(0);
  await expect(select(page)).toBeFocused();
  await expect(select(page)).toBeInViewport();
});

test("Done pressed with the pointer far down the list keeps the list where it is", async ({ page }) => {
  await openAccounts(page);
  await select(page).click();
  await rows(page).last().scrollIntoViewIfNeeded();
  const top = await page.locator(".main").evaluate((main) => main.scrollTop);
  expect(top).toBeGreaterThan(100);
  await action(page, "Done").click();
  await expect(bar(page)).toHaveCount(0);
  await expect(select(page)).toBeFocused();
  await expect(rows(page).last()).toBeInViewport();
});

test("focus goes on to Done once the selected accounts are removed, and to the title when none is left", async ({
  page,
}) => {
  let left = ["one", "two"].map((id) => ({
    id,
    label: id,
    extension: "demo/claude",
    source: "login",
    state: "active",
    refreshable: false,
  }));
  await page.route("**/v0/management/accounts", (route) => route.fulfill({ json: { accounts: left } }));
  await page.route("**/v0/management/accounts/*", (route) => {
    if (route.request().method() !== "DELETE") return route.fallback();
    left = left.filter((a) => !route.request().url().endsWith(`/${a.id}`));
    return route.fulfill({ status: 204 });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await select(page).click();
  const remove = async (id: string) => {
    await pick(page, id).check();
    await action(page, "Remove…").focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: `Remove ${id}?`, exact: true });
    await dialog.getByRole("button", { name: "Remove", exact: true }).focus();
    await page.keyboard.press("Enter");
    await expect(dialog).toHaveCount(0);
  };
  await remove("one");
  await expect(rows(page)).toHaveCount(1);
  await expect(action(page, "Done")).toBeFocused();
  await remove("two");
  await expect(page.getByText("Which accounts do you pay for?")).toBeVisible();
  await expect(bar(page)).toHaveCount(0);
  await expect(page.locator("h1")).toBeFocused();
});

for (const list of ["table", "cards"] as const)
  test(`a press anywhere on an account picks it, and nothing in the list leads away, in ${list}`, async ({
    page,
  }) => {
    await core.mgmt("PATCH", "/appearance", { layout: { list } });
    try {
      await page.setViewportSize({ width: 390, height: 844 });
      await openPanel(page, core);
      await signIn(page, core);
      await goTo(page, "Accounts");
      await select(page).click();
      const work = page
        .locator('[data-part="account-row"], [data-part="account-card"]')
        .filter({ has: pick(page, "Work") });
      await work.evaluate((el) => el.scrollIntoView({ block: "center" }));
      for (const spot of ["Work", "Ultra", "5-hour"]) {
        const box = await work.getByText(spot).first().boundingBox();
        if (!box) throw new Error(`${spot} is not on the page`);
        const checked = await pick(page, "Work").isChecked();
        await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
        await expect(pick(page, "Work")).toBeChecked({ checked: !checked });
      }
      await expect(page).toHaveURL(/#\/accounts$/);
      const through = await bar(page).evaluate((el) => {
        const at = el.getBoundingClientRect();
        let count = 0;
        for (let x = at.left + 8; x < at.right - 8; x += 6)
          for (let y = at.top + 8; y < at.bottom - 8; y += 6)
            if (!el.contains(document.elementFromPoint(x, y))) count++;
        return count;
      });
      expect(through).toBe(0);
      await expect(page.locator(".al-sections").getByRole("link")).toHaveCount(0);
      await expect(page.locator(".al-sections").getByRole("button")).toHaveCount(0);

      await action(page, "Done").click();
      await page.locator(".al-sections").getByRole("link", { name: "Work", exact: true }).click();
      await expect(page).toHaveURL(/#\/accounts\?pick=work-max$/);
    } finally {
      await core.mgmt("PATCH", "/appearance", { layout: { list: "table" } });
    }
  });

test("a tag spans providers, keeps pool status and limits actions to visible matches", async ({ page }) => {
  await openAccounts(page);
  const filter = page.getByRole("combobox", { name: "Tag", exact: true });
  await expect(filter).toHaveCount(0);
  const key = rows(page).filter({ hasText: "Gemini API key" });
  await expect(key).toHaveAttribute("data-status", "kept_aside");
  await select(page).press("Enter");
  for (const name of ["Main", "Work", "Gemini API key"]) await pick(page, name).press("Space");
  await action(page, "Tags…").press("Enter");
  const name = page.getByLabel("Tag name");
  await expect(name).toBeFocused();
  await name.fill("Studio");
  await name.press("Enter");
  await expect(rows(page).filter({ hasText: "Studio" })).toHaveCount(4);
  await page.reload();
  await expect(rows(page)).toHaveCount(14);
  const search = page.getByRole("searchbox", { name: "Find an account" });
  await page.setViewportSize({ width: 320, height: 800 });
  await expect(search).toHaveAttribute("placeholder", /tag/);
  const searchBox = await search.boundingBox();
  const tagBox = await filter.boundingBox();
  if (!searchBox || !tagBox) throw new Error("Missing account filters");
  expect(searchBox.y).toBe(tagBox.y);
  expect(tagBox.x + tagBox.width).toBeLessThanOrEqual(320);
  await search.fill("studio codex");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page)).toContainText("Main");
  await expect(page.getByRole("status").filter({ hasText: "1 account shown" })).toHaveCount(1);
  await search.press("Escape");
  await expect(rows(page)).toHaveCount(14);
  await select(page).press("Enter");
  await pick(page, "Home").press("Space");
  const filterWidth = await filter.evaluate((el) => el.clientWidth);
  await filter.press("Enter");
  expect(await filter.evaluate((el) => el.clientWidth)).toBe(filterWidth);
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(rows(page)).toHaveCount(3);
  await expect(key).toHaveAttribute("data-status", "kept_aside");
  await expect(bar(page)).toContainText("0 selected");
  await action(page, "Select shown").press("Enter");
  await expect(bar(page)).toContainText("3 selected");
  await search.fill("codex main");
  await expect(bar(page)).toContainText("1 selected");
  await action(page, "Turn off").press("Enter");
  await expect.poll(turnedOff).toEqual(["claude-team", "codex-pro"]);
  await action(page, "Turn on").press("Enter");
  await expect.poll(turnedOff).toEqual(["claude-team"]);
});

test("tags count trimmed Unicode characters and never truncate the name", async ({ page }) => {
  await openAccounts(page);
  await select(page).click();
  await pick(page, "Main").press("Space");
  await action(page, "Tags…").click();
  const name = page.getByLabel("Tag name");
  const tag = "🪐".repeat(32);
  await name.fill(`${tag}x`);
  await expect(name).toHaveValue(`${tag}x`);
  await expect(page.getByRole("alert")).toContainText("32 characters");
  await expect(page.getByRole("button", { name: "Add tag" })).toBeDisabled();
  await name.fill(`  ${tag}  `);
  await name.press("Enter");
  await expect.poll(async () => (await listed()).find((a) => a.id === "codex-pro")?.tags).toContain(tag);
});
