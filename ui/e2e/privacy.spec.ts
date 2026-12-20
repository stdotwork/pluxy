import { randomUUID } from "node:crypto";
import { expect, type Page, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import { accountRow, closeSettings, goTo, openPanel, pageTitle, signIn, useCore } from "./support";

const core = useCore();

const AMP = "$&abcdefghijk-project-77";
const AT = "@x";
const EMAIL = "alice.smith@example.com";
const EMAIL_ID = "alice_smith_example_com";
const IMPORTED = "bob.jones+work@example.com";
const IMPORTED_ID = "claude-bob.jones-work-example.com";
const IMPORTED_MASKED = "bo***@e***.com";
const TWINS = ["aaaa_example_com", "aabb_example_com"];
const TWIN = "aaaa@example.com";
const TWIN_MASKED = "a***@e***.com";
const AMP_MASKED = "$&***77";
const AT_MASKED = "***";
const EMAIL_MASKED = "al***@e***.com";
const RAW = ["abcdefghijk", "alice.smith", "alice_smith", "bob.jones", "example.com", AT];

const keyCanary = `privacy-key-${randomUUID()}`;
let trace = "";

async function addAccount(id: string, label: string, priority?: number) {
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    priority,
    extension: "test/local",
    method: "api_key",
    input: { api_key: keyCanary, label },
  });
  expect(started.status).toBe(202);
  await expect
    .poll(async () => {
      const r = await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`);
      return r.body.login.state;
    })
    .toBe("done");
}

test.beforeAll(async () => {
  expect((await core.mgmt("PATCH", "/settings", { logs: { to_file: true } })).status).toBe(200);
  await addAccount("privacy-amp", AMP);
  await addAccount("privacy-at", AT);
  await addAccount(EMAIL_ID, EMAIL);
  expect((await core.mgmt("PATCH", `/accounts/${EMAIL_ID}`, { headers: { "X-User": EMAIL } })).status).toBe(
    200,
  );
  await addAccount(IMPORTED_ID, IMPORTED);
  for (const id of TWINS) await addAccount(id, id.replace("_example_com", "@example.com"), 900);
  const accounts = (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts;
  expect(accounts.find((a) => a.id === "privacy-amp")?.label).toBe(AMP);
  expect(accounts.find((a) => a.id === "privacy-at")?.label).toBe(AT);
  expect(accounts.find((a) => a.id === EMAIL_ID)?.label).toBe(EMAIL);
  const failed = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({
      model: "server-error",
      messages: [{ role: "user", content: `ask ${EMAIL} about ${AMP}` }],
    }),
  });
  expect(failed.status).toBe(500);
  trace = failed.headers.get("X-CPA-TRACE-ID") as string;
  expect(trace).toBeTruthy();
  await failed.text();
});

const hidden = (page: Page) => page.getByRole("button", { name: "Names hidden", exact: true });

async function hideNames(page: Page, on: boolean) {
  await goTo(page, "General");
  const hide = page.getByRole("switch", { name: "Hide names" });
  if (on) await hide.check();
  else await hide.uncheck();
  await closeSettings(page);
}

const names = (page: Page) =>
  page.evaluate(() =>
    [...document.querySelectorAll("[title], [aria-label]")].flatMap((el) =>
      ["title", "aria-label"].map((a) => el.getAttribute(a) ?? ""),
    ),
  );

const shown = async (page: Page) =>
  // biome-ignore lint/performance/useDomNodeTextContent: the rendered text is what the person sees
  `${await page.locator("body").innerText()}\n${(await names(page)).join("\n")}`;

async function expectMasked(page: Page) {
  const all = await shown(page);
  for (const raw of RAW) expect(all, `"${raw}" is shown while masking`).not.toContain(raw);
}

async function fakeModelAccounts(page: Page) {
  const row = page.locator('[data-part="model-row"]').filter({ hasText: "fake-model" });
  await row.getByRole("button", { name: /^Show \d+ more accounts?$/ }).click();
  return page.getByRole("dialog", { name: "Accounts that serve fake-model" });
}

async function accountRows(page: Page) {
  await goTo(page, "Accounts");
  await expect(page.locator('[data-part="account-row"]').first()).toBeVisible();
}

test("privacy mode masks identities, survives a reload, reaches extension pages and reveals again", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);

  await expect(hidden(page)).toHaveCount(0);
  await goTo(page, "General");
  await expect(page.getByRole("switch", { name: "Hide names" })).not.toBeChecked();
  await accountRows(page);
  await expect(accountRow(page, "privacy-amp")).toContainText(AMP);
  await expect(accountRow(page, "privacy-at")).toContainText(AT);
  await expect(accountRow(page, EMAIL_ID)).toContainText(EMAIL);
  const before = await shown(page);
  for (const raw of RAW.filter((r) => r !== "alice_smith")) expect(before).toContain(raw);
  expect((await names(page)).some((n) => n.includes(EMAIL))).toBe(true);

  await hideNames(page, true);
  await expect(hidden(page)).toHaveAttribute("aria-pressed", "true");
  await expect(hidden(page)).toHaveAttribute("title", "Show names again");
  await accountRows(page);
  await expect(accountRow(page, "privacy-amp")).toContainText(AMP_MASKED);
  await expect(accountRow(page, "privacy-at")).toContainText(AT_MASKED);
  await expect(
    accountRow(page, EMAIL_ID).getByRole("link", { name: EMAIL_MASKED, exact: true }),
  ).toBeVisible();
  await expectMasked(page);
  await page.getByRole("button", { name: "Select", exact: true }).click();
  await expect(page.getByRole("checkbox", { name: `Select ${EMAIL_MASKED}`, exact: true })).toBeVisible();
  await expectMasked(page);
  await page.getByRole("button", { name: "Done", exact: true }).click();
  await accountRow(page, EMAIL_ID).getByRole("link", { name: EMAIL_MASKED, exact: true }).click();
  await expect(pageTitle(page)).toHaveText(EMAIL_MASKED);
  await expectMasked(page);
  await page.locator('[data-part="account-more"] summary').click();
  await expect(page.locator('[data-part="account-settings"]')).toContainText(`X-User: ${EMAIL_MASKED}`);
  await expectMasked(page);
  await goTo(page, "Accounts");
  await page.getByPlaceholder("Find an account").fill("alice.smith");
  await expect(page.locator('[data-part="account-row"]')).toHaveCount(1);
  await page.getByPlaceholder("Find an account").fill("");

  await page.goto(`${core.base}/panel/#/settings/logging/log`);
  const coreLog = page.getByRole("region", { name: "pluxy's log", exact: true });
  await expect(coreLog).toContainText(`account "${EMAIL_MASKED}" ("${EMAIL_MASKED}") added`);
  await page.getByRole("tab", { name: "Failed requests", exact: true }).click();
  await page.locator('[data-part="item"]').filter({ hasText: trace }).getByRole("button").click();
  const detail = page.getByRole("complementary", { name: `Details: ${trace}` });
  await expect(detail).toContainText(`ask ${EMAIL_MASKED} about ${AMP_MASKED}`);
  await expectMasked(page);

  await goTo(page, "Order & fallbacks");
  const twinDown = page.getByRole("button", { name: `Move ${TWIN_MASKED} down a group`, exact: true });
  await expect(twinDown).toHaveCount(2);
  await twinDown.nth(1).focus();
  await page.keyboard.press("Enter");
  await expect
    .poll(async () => {
      const all = (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts;
      return all.filter((a) => TWINS.includes(a.id) && (a.priority ?? 0) < 900).length;
    })
    .toBe(1);
  await expect
    .poll(() =>
      page.evaluate(() => {
        const active = document.activeElement;
        const groups = [...(active?.closest("section")?.querySelectorAll('[data-part="tier"]') ?? [])];
        return {
          tier: groups.indexOf(active?.closest('[data-part="tier"]') as Element),
          name: active?.getAttribute("aria-label"),
        };
      }),
    )
    .toEqual({ tier: 1, name: `Move ${TWIN_MASKED} down a group` });
  await expectMasked(page);

  await goTo(page, "Models");
  await expect((await fakeModelAccounts(page)).getByText(IMPORTED_MASKED, { exact: true })).toBeVisible();
  await expectMasked(page);
  await page.keyboard.press("Escape");

  await goTo(page, "Alpha usage");
  const frame = page.frameLocator('iframe[title="Alpha usage"]');
  await expect(frame.locator("#state")).toHaveText("connected as test/alpha, page usage");
  await expect(frame.locator("html")).toHaveAttribute("data-privacy", "on");

  await page.reload();
  await expect(hidden(page)).toHaveAttribute("aria-pressed", "true");
  await expect(frame.locator("html")).toHaveAttribute("data-privacy", "on");
  await accountRows(page);
  await expect(accountRow(page, "privacy-amp")).toContainText(AMP_MASKED);
  await expectMasked(page);

  await goTo(page, "Alpha usage");
  await expect(frame.locator("html")).toHaveAttribute("data-privacy", "on");
  await hidden(page).click();
  await expect(hidden(page)).toHaveCount(0);
  await expect(frame.locator("html")).toHaveAttribute("data-privacy", "off");
  await accountRows(page);
  await expect(accountRow(page, "privacy-amp")).toContainText(AMP);
  await expect(accountRow(page, EMAIL_ID)).toContainText(EMAIL);
  await page.reload();
  await expect(hidden(page)).toHaveCount(0);
  await goTo(page, "Models");
  await expect((await fakeModelAccounts(page)).getByText(IMPORTED, { exact: true })).toBeVisible();

  expect(await page.content()).not.toContain(keyCanary);
  expect(await page.content()).not.toContain(core.key);
});

test("the panel's other tabs follow hiding names", async ({ page, context }) => {
  await openPanel(page, core);
  await signIn(page, core);
  const other = await context.newPage();
  await openPanel(other, core);
  await signIn(other, core);
  await expect(hidden(other)).toHaveCount(0);
  await hideNames(page, true);
  await expect(hidden(other)).toHaveAttribute("aria-pressed", "true");
  await goTo(other, "Accounts");
  await expect(other.getByRole("link", { name: EMAIL_MASKED, exact: true })).toBeVisible();
  await hidden(page).click();
  await expect(hidden(other)).toHaveCount(0);
  await expect(other.getByRole("link", { name: EMAIL, exact: true })).toBeVisible();
});

test("Home hides account names and the failed request's names while names are hidden", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Home");
  const exactly = (name: string) => new RegExp(`^${name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`);
  const inQuota = (name: string) =>
    page
      .locator('[data-part="home-quota"]')
      .getByRole("button", { name: exactly(`${name}: `) })
      .first();
  const inWeek = (name: string) =>
    page
      .getByRole("region", { name: "Requests by account", exact: true })
      .getByRole("link", { name: exactly(name) });
  await expect(inQuota(EMAIL)).toBeVisible();
  await expect(inWeek(TWIN)).toBeVisible();
  await expect(page.getByRole("link", { name: /server-error/ }).first()).toBeVisible();
  await hideNames(page, true);
  await goTo(page, "Home");
  await expect(hidden(page)).toHaveAttribute("aria-pressed", "true");
  await expect(inQuota(EMAIL_MASKED)).toBeVisible();
  await expect(inWeek(TWIN_MASKED)).toBeVisible();
  await expect(inQuota(EMAIL)).toHaveCount(0);
  await expect(inWeek(TWIN)).toHaveCount(0);
  await expectMasked(page);
  await hidden(page).click();
  await expect(inQuota(EMAIL)).toBeVisible();
  await expect(inWeek(TWIN)).toBeVisible();
});

test("with names hidden, Requests and Logs say that a saved file holds the real text", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  const requests = page.getByText("Names are hidden on screen only. The saved file has them.");
  const logs = page.getByText("A download has the log as pluxy wrote it.");
  await page.goto(`${core.base}/panel/#/requests`);
  const save = page.getByRole("button", { name: "Save as spreadsheet", exact: true });
  await expect(save).toBeVisible();
  await expect(requests).toHaveCount(0);
  await hideNames(page, true);
  await page.goto(`${core.base}/panel/#/requests`);
  await expect(requests).toHaveCount(0);
  const download = page.waitForEvent("download");
  await save.click();
  await download;
  await expect(requests).toBeVisible();
  await page.goto(`${core.base}/panel/#/settings/logging/log`);
  await expect(logs).toBeVisible();
  await hidden(page).click();
  await expect(logs).toHaveCount(0);
});
