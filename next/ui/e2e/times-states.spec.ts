import { expect, test } from "@playwright/test";
import { accountRow, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

const NOW = "2026-11-24T15:30:00Z";
const login = { source: "login", refreshable: false, extension: "test/alpha", kind: "oauth" };
const accounts = [
  { ...login, id: "relogin-1", state: "reauth_required", created_at: "2026-11-24T15:24:30Z" },
  {
    ...login,
    id: "used-up-1",
    state: "active",
    health: { state: "exhausted", until: "2026-11-24T17:34:50Z", why: "the weekly limit ran out" },
  },
  { ...login, id: "off-1", state: "active", disabled: true, health: { state: "disabled" } },
  { ...login, id: "fine-1", state: "active", health: { state: "ok" } },
];

test.beforeEach(async ({ page }) => {
  await page.clock.install({ time: new Date(NOW) });
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({ json: { accounts } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
});

test("a state shows in plain words, and core's own word for it nowhere", async ({ page }) => {
  const states = {
    "relogin-1": ["signed_out", "Needs sign-in"],
    "used-up-1": ["exhausted", "Limit used up"],
    "off-1": ["off", "Turned off"],
    "fine-1": ["serving", "Serving"],
  };
  for (const [id, [status, words]] of Object.entries(states)) {
    const row = accountRow(page, id);
    await expect(row).toHaveAttribute("data-status", status ?? "");
    await expect(row).toContainText(words ?? "");
  }
  for (const id of ["relogin-1", "used-up-1", "off-1"])
    await expect(accountRow(page, id).locator('[data-part="state-chip"]')).toHaveText(
      states[id as keyof typeof states][1] ?? "",
    );
  await expect(page.getByRole("main")).not.toContainText(/reauth_required|needs_login/);
});

test("a time reads by its distance, keeps the exact time as its title and stays current", async ({
  page,
}) => {
  await accountRow(page, "relogin-1").getByRole("link", { name: "relogin-1", exact: true }).click();
  await page.locator('[data-part="account-more"] summary').click();
  const added = page.locator('[data-part="account-more"] time[datetime="2026-11-24T15:24:30Z"]');
  await expect(added).toHaveText("5m ago");
  await expect(added).toHaveAttribute("title", /\d{4}.*\d:24:30/);
  await added.evaluate((el) => {
    (el as HTMLElement).dataset.same = "yes";
  });
  await page.clock.fastForward("01:00:00");
  await expect(added).toHaveText("1h ago");
  await expect(added).toHaveAttribute("data-same", "yes");
});

test("an account that gets no requests says why on its page, with the control that fixes it", async ({
  page,
}) => {
  const callout = page.locator('[data-part="account-callout"]');
  await accountRow(page, "relogin-1").getByRole("link", { name: "relogin-1", exact: true }).click();
  await expect(callout).toContainText("Alpha ended its sign-in.");
  await expect(page.getByRole("region", { name: "Sign in again", exact: true })).toHaveCount(0);
  await callout.getByRole("link", { name: "Sign in again: relogin-1", exact: true }).click();
  await expect(page.getByRole("region", { name: "Sign in again", exact: true })).toBeVisible();

  await page.goto(`${core.base}/panel/#/accounts/used-up-1`);
  await expect(callout).toContainText(/Its limit is used up\. Back at \d{1,2}:\d\d(?:\s?[AP]M)?, in 2h 5m\./);
  await expect(page.getByRole("region", { name: "Sign in again", exact: true })).toHaveCount(0);

  await page.goto(`${core.base}/panel/#/accounts/off-1`);
  await expect(callout).toContainText("You turned it off.");
  await expect(callout.getByRole("button", { name: "Turn on: off-1", exact: true })).toBeVisible();
});
