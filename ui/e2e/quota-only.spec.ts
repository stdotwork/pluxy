import { expect, type Page, test } from "@playwright/test";
import { accountRow, goTo, openAccount, openPanel, signIn, useCore } from "./support";

const core = useCore();

interface Listed {
  id: string;
  extension?: string;
  quota_only?: boolean;
}

async function addAlpha(id: string, quotaOnly: boolean) {
  const r = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "ak-Qo7Lm2Xv9Rt4Wd1", label: id },
    quota_only: quotaOnly,
  });
  expect(r.status).toBe(202);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${r.body.login.id}`)).body.login.state,
    )
    .toBe("done");
}

const listed = async () => (await core.mgmt<{ accounts: Listed[] }>("GET", "/accounts")).body.accounts;
const quotaOnlyOf = async (id: string) => (await listed()).find((a) => a.id === id)?.quota_only ?? false;
const alphaInPool = async () =>
  (await listed()).filter((a) => a.extension === "test/alpha" && !a.quota_only).length;

const chip = (scope: ReturnType<Page["locator"]>) =>
  scope.locator('[data-part="state-chip"]', { hasText: "Quota only" });

const alphaPool = (page: Page, pool: "main" | "quota") =>
  page
    .locator('[data-part="account-provider"]')
    .filter({ has: page.getByRole("heading", { name: "Alpha", exact: true }) })
    .locator(`[data-part="account-pool"][data-pool="${pool}"]`);

test("a quota-only account shows its quota with a chip, stays out of the pool, and its page switches it", async ({
  page,
}) => {
  await addAlpha("watch-1", true);
  expect(await quotaOnlyOf("watch-1")).toBe(true);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const row = accountRow(page, "watch-1");
  await expect(row).toHaveAttribute("data-status", "quota_only");
  await expect(row).toHaveAttribute("data-group", "aside");
  await expect(chip(row)).toHaveCount(1);
  await expect(accountRow(alphaPool(page, "quota"), "watch-1")).toHaveCount(1);
  await expect(accountRow(alphaPool(page, "main"), "watch-1")).toHaveCount(0);
  await expect(row.locator('[data-part="account-window"]')).toHaveCount(2);
  await expect(chip(accountRow(page, "alpha-1"))).toHaveCount(0);
  await expect(row.locator('[data-part="account-status"]')).toHaveAttribute(
    "title",
    "pluxy shows its quota and sends it no requests.",
  );

  const pooled = await alphaInPool();
  await expect(alphaPool(page, "main").locator('[data-part="account-row"]')).toHaveCount(pooled);

  await openAccount(page, "watch-1");
  const opening = page.locator('[data-part="account-opening"]');
  await expect(chip(opening)).toHaveCount(1);
  const use = page.locator('[data-part="account-use"]');
  await expect(use.getByRole("radio", { name: "Only show its quota" })).toBeChecked();
  await use.getByText("Use for requests", { exact: true }).click();
  await expect.poll(() => quotaOnlyOf("watch-1")).toBe(false);
  await expect(chip(opening)).toHaveCount(0);
  await page.locator('[data-part="account-more"] summary').click();
  await expect(
    page.locator('[data-part="account-use"]').getByRole("radio", { name: "Use for requests" }),
  ).toBeChecked();

  await goTo(page, "Accounts");
  await expect(alphaPool(page, "main").locator('[data-part="account-row"]')).toHaveCount(pooled + 1);
  await expect(accountRow(alphaPool(page, "main"), "watch-1")).toHaveCount(1);
  await expect(chip(accountRow(page, "watch-1"))).toHaveCount(0);
});

test("a quota-only account's row has Use for requests, which puts it back in the pool", async ({ page }) => {
  await addAlpha("watch-3", true);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const pooled = await alphaInPool();
  await expect(accountRow(alphaPool(page, "quota"), "watch-3")).toHaveCount(1);
  await accountRow(page, "watch-3")
    .getByRole("button", { name: "Use for requests: watch-3", exact: true })
    .click();
  await expect.poll(() => quotaOnlyOf("watch-3")).toBe(false);
  await expect(accountRow(alphaPool(page, "main"), "watch-3")).toHaveCount(1);
  await expect(alphaPool(page, "main").locator('[data-part="account-row"]')).toHaveCount(pooled + 1);
  await expect(chip(accountRow(page, "watch-3"))).toHaveCount(0);
});

test("Home's provider stays serving with a quota-only account beside its pool, and the accounts show their meters", async ({
  page,
}) => {
  await addAlpha("watch-2", true);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Overview");
  const alpha = page
    .locator('[data-part="home-provider"]')
    .filter({ has: page.locator(".hm-name", { hasText: "Alpha" }) });
  await expect(alpha).toHaveAttribute("data-state", "ok");
  await expect(
    page.locator('[data-part="home-account"]').first().locator('[data-part="meter"]').first(),
  ).toBeVisible();
});

test("Add an account offers Only show its quota, unticked, and a ticked box adds the account as quota only", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Add an account");
  await page.locator('[data-part="provider-tile"][data-extension="test/alpha"]').click();
  const box = page.getByLabel("Only show its quota", { exact: true });
  await expect(box).not.toBeChecked();
  await box.check();
  const started = page.waitForRequest(
    (r) => r.method() === "POST" && r.url().endsWith("/v0/management/accounts"),
  );
  await page
    .locator('[data-extension="test/alpha"] [data-part="method"]')
    .filter({ hasText: "Test API key" })
    .getByRole("button", { name: "Start" })
    .click();
  await page.getByLabel("API key", { exact: true }).fill("test-good-key");
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  const body = (await started).postDataJSON();
  expect(body).toEqual({
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "test-good-key" },
    quota_only: true,
  });
  await expect(page.getByRole("status").filter({ hasText: "Added" })).toBeVisible();
  await expect
    .poll(async () =>
      (await listed()).filter((a) => a.extension === "test/alpha" && a.quota_only).map((a) => a.id),
    )
    .toContainEqual(expect.stringMatching(/^acc_[0-9a-f]{8}$/));
});
