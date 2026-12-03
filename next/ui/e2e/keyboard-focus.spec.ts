import { expect, type Page, test } from "@playwright/test";
import { goTo, openAccount as openAccountPage, openPanel, signIn, useCore } from "./support";

const core = useCore();

async function addAccount(id: string) {
  const r = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "ak-keyboard-focus-test", label: id },
  });
  expect(r.status).toBe(202);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${r.body.login.id}`)).body.login.state,
    )
    .toBe("done");
}

test.beforeAll(async () => {
  await addAccount("kb-one");
  await addAccount("kb-two");
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "fake-model", messages: [{ role: "user", content: "hi" }] }),
  });
  expect(r.status).toBe(200);
  await r.arrayBuffer();
});

async function openAccounts(page: Page) {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await expect(page.getByRole("link", { name: "kb-one", exact: true })).toBeVisible();
}

async function openAccount(page: Page, id: string) {
  await openPanel(page, core);
  await signIn(page, core);
  await openAccountPage(page, id);
}

async function openMore(page: Page) {
  await page.locator('[data-part="account-more"] summary').click();
  await expect(page.locator('[data-part="account-more"]')).toHaveJSProperty("open", true);
}

const focused = (page: Page) =>
  page.evaluate(() => {
    const el = document.activeElement;
    if (!el) return "nothing";
    const name = el.getAttribute("aria-label") ?? el.textContent?.trim().slice(0, 40) ?? "";
    return `${el.tagName.toLowerCase()} "${name}"`;
  });

test("the first Tab stop is a link that skips to the main content", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.keyboard.press("Tab");
  const skip = page.getByRole("link", { name: "Skip to main content", exact: true });
  await expect(skip, `focus is on ${await focused(page)}`).toBeFocused();
  await expect(skip).toBeInViewport();
  await page.keyboard.press("Enter");
  await expect(page.locator("main")).toBeFocused();
  await page.keyboard.press("Tab");
  expect(await page.evaluate(() => document.activeElement?.closest("nav") !== null)).toBe(false);
  expect(await page.evaluate(() => document.activeElement?.closest("main") !== null)).toBe(true);
});

test("Tab goes through the frame in reading order: the places, the extension pages, the core's row, Settings, the sidebar's width, the header, then the page", async ({
  page,
}) => {
  await openPanel(page, core, "/panel/#/accounts");
  await signIn(page, core);
  await expect(page.getByRole("heading", { level: 1, name: "Accounts" })).toBeVisible();
  const host = new URL(core.base).host;
  const stops: string[] = [];
  for (let i = 0; i < 20; i++) {
    await page.keyboard.press("Tab");
    const stop = await page.evaluate(() => {
      const el = document.activeElement;
      if (!el || el.closest("main")) return null;
      const label = el instanceof HTMLInputElement ? el.labels?.[0]?.textContent?.trim() : undefined;
      return el.getAttribute("aria-label") ?? label ?? el.textContent?.trim() ?? "";
    });
    if (stop === null) break;
    stops.push(stop);
  }
  expect(stops).toEqual([
    "Skip to main content",
    "pluxy",
    "Search",
    "Home",
    "Accounts",
    "Usage",
    "Requests",
    "Tools",
    "Extensions",
    "Alpha usage",
    "Hostile",
    `Running, ${host}`,
    "Settings",
    "Sidebar width",
    "List",
    "Add an account",
  ]);
  expect(await page.evaluate(() => document.activeElement?.closest("main") !== null)).toBe(true);
});

test("Escape closes Rename and focus returns to the button that opened it", async ({ page }) => {
  await openAccount(page, "kb-one");
  const rename = page.getByRole("button", { name: "Rename", exact: true });
  await rename.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Rename kb-one", exact: true });
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(rename, `focus is on ${await focused(page)}`).toBeFocused();
});

test("closing the Edit settings dialog returns focus to Edit settings", async ({ page }) => {
  await openAccount(page, "kb-one");
  await openMore(page);
  const edit = page.getByRole("button", { name: "Edit settings", exact: true });
  await edit.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Edit kb-one", exact: true });
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(edit, `focus is on ${await focused(page)}`).toBeFocused();

  await page.keyboard.press("Enter");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "Close", exact: true }).focus();
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(edit, `focus is on ${await focused(page)}`).toBeFocused();
});

test("closing an account's remove question returns focus to Remove…", async ({ page }) => {
  await openAccount(page, "kb-two");
  await openMore(page);
  const remove = page.getByRole("button", { name: "Remove…", exact: true });
  await remove.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Remove kb-two?", exact: true });
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(remove, `focus is on ${await focused(page)}`).toBeFocused();

  await page.keyboard.press("Enter");
  await dialog.getByRole("button", { name: "Cancel", exact: true }).focus();
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(remove, `focus is on ${await focused(page)}`).toBeFocused();
});

test("closing Select's remove question returns focus to Remove…", async ({ page }) => {
  await openAccounts(page);
  await page.getByRole("button", { name: "Select", exact: true }).click();
  await page.getByRole("checkbox", { name: "Select kb-one", exact: true }).check();
  const del = page.getByRole("toolbar").getByRole("button", { name: "Remove…", exact: true });
  await del.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Remove kb-one?", exact: true });
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(del, `focus is on ${await focused(page)}`).toBeFocused();
});

// Focus may reach the browser's own controls (the document's body) when it leaves the first or last
// control, which the platform does for any modal dialog.
test("Tab and Shift+Tab never reach the page behind an open dialog", async ({ page }) => {
  await openAccount(page, "kb-one");
  await openMore(page);
  await page.getByRole("button", { name: "Edit settings", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Edit kb-one", exact: true });
  await expect(dialog).toBeVisible();
  const outside: string[] = [];
  for (const key of ["Tab", "Shift+Tab"]) {
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press(key);
      const inside = await page.evaluate(
        () => document.activeElement === document.body || document.activeElement?.closest("dialog") !== null,
      );
      if (!inside) outside.push(`${key} ${i + 1}: ${await focused(page)}`);
    }
  }
  expect(outside).toEqual([]);
});

test("a page change moves focus to the page heading and announces the title", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  const link = page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Requests", exact: true });
  await link.focus();
  await page.keyboard.press("Enter");
  const heading = page.getByRole("heading", { level: 1, name: "Requests", exact: true });
  await expect(heading).toBeVisible();
  await expect(heading, `focus is on ${await focused(page)}`).toBeFocused();
  await expect(page.locator('[data-part="page-announcer"]')).toHaveText("Requests · pluxy");
  await expect(page).toHaveTitle(/^Requests · /);

  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Accounts", exact: true })
    .click();
  await expect(page.getByRole("heading", { level: 1, name: "Accounts", exact: true })).toBeFocused();
  await expect(page.locator('[data-part="page-announcer"]')).toHaveText("Accounts · pluxy");
  await expect(page.locator('[data-part="page-announcer"]')).toHaveAttribute("aria-live", "polite");
});

test("Settings opens over the frame, Tab stays in it, and Escape closes it with focus back on the place", async ({
  page,
}) => {
  await openPanel(page, core, "/panel/#/accounts");
  await signIn(page, core);
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Settings", exact: true })
    .press("Enter");
  const settings = page.getByRole("dialog", { name: "General" });
  await expect(settings.getByRole("heading", { level: 1, name: "General" })).toBeFocused();
  for (let i = 0; i < 40; i++) {
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(() => document.activeElement?.closest(".frame") ?? null),
      `Tab ${i + 1} reached the frame behind Settings`,
    ).toBeNull();
  }
  await settings.getByRole("button", { name: "Close settings", exact: true }).focus();
  await page.keyboard.press("Escape");
  await expect(settings).toHaveCount(0);
  await expect(page).toHaveURL(/#\/accounts$/);
  await expect(page.getByRole("heading", { level: 1, name: "Accounts", exact: true })).toBeFocused();
});

test("opening the panel is not a page change, so it moves no focus", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.keyboard.press("Tab");
  await expect(page.getByRole("link", { name: "Skip to main content", exact: true })).toBeFocused();
});

test("Home's quota switch and pooled bars take focus, and the log text scrolls from the keyboard", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Home");
  const views = page.getByRole("group", { name: "Show quota" });
  const byProvider = views.getByRole("radio", { name: "By provider", exact: true });
  await byProvider.focus();
  await expect(byProvider).toBeFocused();
  await page.keyboard.press("ArrowRight");
  await expect(views.getByRole("radio", { name: "By account", exact: true })).toBeChecked();
  await expect(page.locator('[data-part="home-quota"]')).toHaveAttribute("data-view", "account");
  await byProvider.check();
  const segment = page.locator('[data-part="home-quota"] [data-part="pool-segment"]').first();
  await segment.focus();
  await expect(segment).toBeFocused();
  await expect(segment).toHaveAccessibleName(/: \d+% left$/);

  await goTo(page, "Logs");
  const coreLog = page.getByRole("region", { name: "pluxy's log", exact: true });
  await expect(coreLog.locator('[data-part="log-line"]').first()).toBeVisible();
  await expect(coreLog).toHaveAttribute("tabindex", "0");
  await coreLog.focus();
  await expect(coreLog).toBeFocused();
});
