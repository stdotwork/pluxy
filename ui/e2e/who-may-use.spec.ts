import { expect, type Page, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

interface Key {
  id: string;
  label?: string;
  ends_at?: string;
  ended?: boolean;
  accounts?: string[];
}
const keysOf = async () => {
  const { body } = await core.mgmt("GET", "/client-keys");
  return (body as { keys: Key[] }).keys;
};
const rulesOf = async (id: string) => {
  const { body } = await core.mgmt("GET", `/accounts/${id}`);
  const { account } = body as { account: { only_for?: string[]; not_for?: string[] } };
  return { only: account.only_for, not: account.not_for };
};
const row = (page: Page, id: string) => page.locator(`[data-part^="route-"][data-account="${id}"]`);
const pickRule = async (page: Page, id: string, item: string) => {
  await row(page, id)
    .getByRole("button", { name: /^Who may use/ })
    .click();
  await page.getByRole("menuitem", { name: item, exact: true }).click();
};
const fits = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth);

test("with a tool picked, an account is kept for it, out of it, and put back", async ({ page }) => {
  const codex = (await keysOf()).find((k) => k.label === "Codex")?.id ?? "";
  const claude = (await keysOf()).find((k) => k.label === "Claude Code")?.id ?? "";
  await openPanel(page, core, "/panel/#/routing?model=claude-demo-sonnet");
  await signIn(page, core);
  await expect(row(page, "work-max")).toBeVisible();
  await expect(page.getByRole("button", { name: /^Who may use/ })).toHaveCount(0);
  await page.getByRole("combobox", { name: "Tool" }).click();
  await page.getByRole("option", { name: /^Codex/ }).click();
  await page.getByRole("combobox", { name: "Model" }).click();
  await page.getByRole("option", { name: /^claude-demo-sonnet/ }).click();

  await pickRule(page, "work-max", "Only for Codex");
  await expect(row(page, "work-max")).toContainText("Only Codex");
  expect(await rulesOf("work-max")).toEqual({ only: [codex], not: undefined });

  await page.getByRole("combobox", { name: "Tool" }).click();
  await page.getByRole("option", { name: /^Claude Code/ }).click();
  await page.getByRole("combobox", { name: "Model" }).click();
  await page.getByRole("option", { name: /^claude-demo-sonnet/ }).click();
  await expect(row(page, "work-max")).toHaveAttribute("data-part", "route-kept");
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await fits(page)).toBe(true);
  await pickRule(page, "work-max", "Let Claude Code use it");
  await expect(row(page, "work-max")).toHaveAttribute("data-part", "route-step");
  expect(await rulesOf("work-max")).toEqual({ only: [codex, claude], not: undefined });

  const path = "/accounts/work-max";
  const changed = await core.mgmt("PATCH", path, { only_for: [claude] });
  expect(changed.status).toBe(200);
  const rejected = page.waitForResponse((r) => r.url().endsWith(path) && r.request().method() === "PATCH");
  await page
    .getByRole("status")
    .filter({ hasText: "Only Codex and Claude Code" })
    .getByRole("button", { name: "Undo" })
    .click();
  expect((await rejected).status()).toBe(409);
  expect((await rulesOf("work-max")).only).toEqual([claude]);
  await expect(row(page, "work-max")).toContainText("Only Claude Code");
  await pickRule(page, "work-max", "Every tool may use it");
  await expect(row(page, "work-max")).toContainText("Only for…");
  expect(await rulesOf("work-max")).toEqual({ only: undefined, not: undefined });
});

test("an account's page keeps it for chosen tools, and changes nothing until one is ticked", async ({
  page,
}) => {
  await openPanel(page, core, "/panel/#/accounts/home-max");
  await signIn(page, core);
  const who = page.locator('[data-part="who-may-use"]');
  await who.getByText("All but some", { exact: true }).click();
  await expect(who).toContainText("nothing changes until then");
  expect(await rulesOf("home-max")).toEqual({ only: undefined, not: undefined });
  await who.getByRole("checkbox", { name: /OpenCode.*key/ }).check();
  const id = (await keysOf()).find((k) => k.label === "OpenCode")?.id ?? "";
  await expect.poll(() => rulesOf("home-max")).toEqual({ only: undefined, not: [id] });
  await page.reload();
  await expect(who).toHaveAttribute("data-rule", "not");
  await who.getByText("Every tool", { exact: true }).click();
  await expect.poll(() => rulesOf("home-max")).toEqual({ only: undefined, not: undefined });
});

test("an account kept from a key that is gone says so on Overview, and one press chooses again", async ({
  page,
}) => {
  await core.mgmt("POST", "/client-keys", { label: "old friend" });
  const gone = (await keysOf()).find((k) => k.label === "old friend")?.id;
  expect((await core.mgmt("PATCH", "/accounts/home-max", { not_for: [gone] })).status).toBe(200);
  await core.mgmt("DELETE", `/client-keys/${gone}`);
  await openPanel(page, core, "/panel/#/");
  await signIn(page, core);
  await page.getByRole("link", { name: /^Choose again for/ }).click();
  const who = page.locator('[data-part="who-may-use"]');
  await expect(who).toContainText("kept from a key that no longer exists here");
  await who.getByRole("button", { name: "Choose again", exact: true }).click();
  await expect(who).toContainText("nothing changes until then");
  await who.getByRole("checkbox", { name: /OpenCode.*key/ }).check();
  const id = (await keysOf()).find((k) => k.label === "OpenCode")?.id ?? "";
  await expect.poll(() => rulesOf("home-max")).toEqual({ only: undefined, not: [id] });
  await expect(who).not.toContainText("no longer exists");
  await core.mgmt("PATCH", "/accounts/home-max", { not_for: null });
});

test("a key for a friend stops working in a day, uses one account, and can be given more time", async ({
  page,
}) => {
  await openPanel(page, core, "/panel/#/tools");
  await signIn(page, core);
  const section = page.locator('section[aria-labelledby="tools-keys"]');
  await section.getByRole("button", { name: "New key", exact: true }).click();
  await section.getByLabel("Name", { exact: true }).fill("sam");
  await section.getByRole("combobox", { name: "Stops working" }).click();
  await page.getByRole("option", { name: "In 1 day", exact: true }).click();
  await section.getByText("Only chosen", { exact: true }).click();
  const make = section.getByRole("button", { name: "Make key", exact: true });
  await expect(make).toBeDisabled();
  await section.getByRole("checkbox", { name: "Side project" }).check();
  await make.click();
  const line = section.locator('[data-part="tool-key"]', { hasText: "sam" });
  await expect(line).toContainText("Works until");
  await expect(line).toContainText("1 account");
  const made = (await keysOf()).find((k) => k.label === "sam");
  expect(made?.accounts).toEqual(["side-pro"]);
  expect(Math.abs(Date.parse(made?.ends_at ?? "") - Date.now() - 86_400_000)).toBeLessThan(60_000);

  await core.mgmt("PATCH", `/client-keys/${made?.id}`, {
    ends_at: new Date(Date.now() - 1000).toISOString(),
  });
  await page.reload();
  await expect(line).toContainText("Ended");
  await line.locator('button[aria-haspopup="menu"]').click();
  await line.getByRole("menuitem", { name: "Give it more time…" }).click();
  await line.getByRole("combobox", { name: "Stops working" }).click();
  await page.getByRole("option", { name: "In 1 week", exact: true }).click();
  await line.getByRole("button", { name: "Save", exact: true }).click();
  await expect(line).toContainText("Works until");
  const later = (await keysOf()).find((k) => k.label === "sam");
  expect(later?.ended).toBeFalsy();
  expect(later?.accounts).toEqual(["side-pro"]);
});

test("an older Every tool choice cannot erase a newer restriction, even on retry", async ({ page }) => {
  const path = "/accounts/home-max";
  const keys = await keysOf();
  const codex = keys.find((k) => k.label === "Codex")?.id;
  const claude = keys.find((k) => k.label === "Claude Code")?.id;
  if (!codex || !claude) throw new Error("missing tool keys");
  const restrict = async (only_for: string[]) =>
    expect((await core.mgmt("PATCH", path, { only_for })).status).toBe(200);
  await restrict([codex, claude]);
  await openPanel(page, core, "/panel/#/accounts/home-max");
  await signIn(page, core);
  const who = page.locator('[data-part="who-may-use"]');
  const every = who.getByText("Every tool", { exact: true });
  await expect(every).toBeVisible();
  await page.route(
    `**/v0/management${path}`,
    async (route) => {
      if (route.request().method() === "PATCH") await restrict([codex]);
      await route.continue();
    },
    { times: 1 },
  );
  const save = page.waitForResponse((r) => r.url().endsWith(path) && r.request().method() === "PATCH");
  await every.click();
  expect((await save).status()).toBe(409);
  await expect(who).toHaveAttribute("data-rule", "every");
  await expect(who).toContainText("Only Codex");
  expect((await rulesOf("home-max")).only).toEqual([codex]);
  await restrict([claude]);
  await who.getByRole("button", { name: "Save my rule" }).click();
  await expect(who).toContainText("Only Claude Code");
  await who.getByRole("button", { name: "Use saved rule" }).click();
  await expect(who).toHaveAttribute("data-rule", "only");
  expect((await rulesOf("home-max")).only).toEqual([claude]);
  await every.click();
  await expect.poll(() => rulesOf("home-max")).toEqual({ only: undefined, not: undefined });
});
