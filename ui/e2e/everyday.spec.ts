import { readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, type Locator, type Page, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import type { Outage } from "../kit/api/outages";
import type { SetupClient } from "../kit/api/setup";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true, tools: "claude,codex" });

const CLAUDE = "claude-demo-sonnet";
const down = () => join(dirname(core.config), "down-claude");

const account = async (id: string) =>
  (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts.find((a) => a.id === id);
const outages = async () => (await core.mgmt<{ outages: Outage[] }>("GET", "/outages")).body.outages;
const claudeCode = async () =>
  (await core.mgmt<{ found: { clients: SetupClient[] } }>("GET", "/setup")).body.found.clients.find(
    (c) => c.id === "claude-code",
  );

async function ask(model: string) {
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
  });
  return r.status;
}

async function covered(control: Locator) {
  return control.evaluate((el) => {
    const box = el.getBoundingClientRect();
    const top = document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2);
    return !(top && (el.contains(top) || top.contains(el)));
  });
}

async function resetJustAfterMidnight(page: Page) {
  const at = new Date();
  at.setHours(24, 11, 0, 0);
  await page.route(/\/v0\/management\/accounts$/, async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as { accounts: Account[] };
    for (const a of body.accounts)
      for (const limit of a.quota?.quota?.limits ?? []) limit.resets_at = Math.floor(at.getTime() / 1000);
    await route.fulfill({ response, json: body });
  });
  await page.reload();
}

test("the model list stays inside a short window when scrolled to the last option", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 480 });
  await openPanel(page, core, "/panel/#/tools/opencode");
  await signIn(page, core);
  await page.locator('[data-part="tool-by-hand"] summary').click();
  const picker = page.locator('[data-part="tool-steps"]').getByRole("combobox");
  await picker.evaluate((el) => el.scrollIntoView({ block: "center" }));
  await picker.press("Home");
  const list = page.getByRole("listbox");
  await expect(list).toBeVisible();
  await list.evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  const last = list.getByRole("option").last();
  await expect(last).toBeInViewport({ ratio: 1 });
  const model = await last.locator(".b-select-label").innerText();
  await last.click();
  await expect(picker).toHaveText(model);
});

const ways = [
  { way: "desktop", viewport: { width: 1440, height: 900 }, keyboard: false },
  { way: "phone", viewport: { width: 390, height: 844 }, keyboard: false },
  { way: "keyboard", viewport: { width: 1280, height: 800 }, keyboard: true },
] as const;

for (const { way, viewport, keyboard } of ways) {
  const press = async (page: Page, control: Locator) => {
    if (!keyboard) return control.click();
    await tabTo(page, control);
    await page.keyboard.press("Enter");
  };

  test.describe(way, () => {
    test.use({ viewport, hasTouch: way === "phone" });

    test.beforeEach(async ({ page }) => {
      await openPanel(page, core);
      await signIn(page, core);
    });

    test(`${way}: an account is turned off until tomorrow, and the notice covers no button`, async ({
      page,
    }) => {
      await resetJustAfterMidnight(page);
      await goTo(page, "Accounts");
      const row = page.locator('[data-part="account-row"]').filter({ hasText: "Work" }).first();
      if (way === "phone") await press(page, row.getByRole("button", { name: /^More/ }));
      else await press(page, row.getByRole("button", { name: /^Turn off/ }));
      const choice = page.getByRole("menuitem", { name: /until tomorrow$/i });
      await expect(choice).toBeVisible();
      await expect(page.getByRole("menuitem", { name: /until its limit resets/i })).toBeVisible();
      if (keyboard) await page.keyboard.press("Enter");
      else await choice.click();
      const notice = page.getByRole("region", { name: "Notifications" }).getByRole("status");
      await expect(notice).toContainText("On again by itself");
      await expect(row).toContainText(/Off until/);
      const until = new Date((await account("work-max"))?.disabled_until ?? 0);
      const midnight = new Date();
      midnight.setHours(24, 0, 0, 0);
      expect(until.getTime()).toBe(midnight.getTime());
      const buttons = page.locator("main button:visible, nav button:visible, nav a:visible");
      for (const button of await buttons.all()) {
        if (await button.evaluate((el) => !!el.closest("[inert]"))) continue;
        await button.evaluate((el) => el.scrollIntoView({ block: "nearest" }));
        expect(await covered(button), await button.innerText()).toBe(false);
      }
      await press(page, notice.getByRole("button", { name: "Undo", exact: true }));
      await expect.poll(async () => (await account("work-max"))?.disabled ?? false).toBe(false);
    });

    test(`${way}: Home says Claude is failing, and another model answers until it recovers`, async ({
      page,
    }) => {
      await goTo(page, "Overview");
      const line = page.locator('[data-part="home-outage"]');
      expect(await ask("gpt-demo-mini")).toBe(200);
      await expect(line).toHaveCount(0);
      writeFileSync(down(), "");
      try {
        await expect
          .poll(async () => ((await ask(CLAUDE)) === 200 ? -1 : (await outages()).length), {
            timeout: 60_000,
            intervals: [500],
          })
          .toBe(1);
        expect(await ask("gpt-demo-mini")).toBe(200);
        await expect(line).toContainText("Claude is failing");
        await expect(line).toContainText(/\d+ requests failed since .*Your other providers work/);
        await expect(line).toHaveCount(1);
        await expect(page.locator('[data-part="home-failing"], [data-part="home-out"]')).toHaveCount(0);
        await press(page, line.getByRole("button", { name: /^Send Claude/ }));
        const choice = page.getByRole("menuitem").first();
        await expect(choice).toBeVisible();
        if (keyboard) await page.keyboard.press("Enter");
        else await choice.click();
        await expect(line).toContainText("answers its requests until Claude recovers");
        expect(await ask(CLAUDE)).toBe(200);
        await press(page, line.getByRole("button", { name: /to it again$/ }));
        await expect(line).toContainText("Your other providers work");
        const model = (await outages())[0]?.stand_ins?.[0]?.model;
        expect((await core.mgmt("PUT", "/outages/demo/claude/stand-in", { model })).status).toBe(204);
        await expect(line).toContainText("answers its requests");
      } finally {
        rmSync(down());
      }
      await expect
        .poll(async () => ((await ask(CLAUDE)) === 200 ? (await outages()).length : -1), {
          timeout: 60_000,
          intervals: [500],
        })
        .toBe(0);
      await expect(line).toHaveCount(0);
      await expect(page.getByRole("region", { name: "Notifications" })).toContainText(
        "Claude is answering again",
      );
    });

    test(`${way}: Home shows a tool whose settings broke, and puts it right`, async ({ page }) => {
      expect((await core.mgmt("POST", "/setup/clients/claude-code/connect", {})).status).toBe(200);
      const file = join(dirname(core.config), "home", ".claude", "settings.json");
      const good = readFileSync(file, "utf8");
      const line = page.locator('[data-part="home-broken-tool"]');
      try {
        writeFileSync(file, good.replace("{", "{,"));
        await goTo(page, "Overview");
        await page.reload();
        await expect(line).toContainText("can't read its settings file");
        await expect(line).toBeInViewport();
        await press(page, line.getByRole("button", { name: /^Check/ }));
        await expect(line).toContainText("Still not readable");
        const check = line.getByRole("button", { name: /^Check/ });
        if (keyboard) await tabTo(page, check);
        writeFileSync(file, good);
        if (keyboard) await page.keyboard.press("Enter");
        else await check.click();
        await expect(line).toHaveCount(0);

        writeFileSync(file, "{}\n");
        await page.reload();
        await expect(line).toContainText("no longer uses pluxy");
        await press(page, line.getByRole("button", { name: /^Connect/ }));
        await expect(line).toHaveCount(0);
        await expect(page.getByRole("region", { name: "Notifications" })).toContainText(
          "Claude Code uses pluxy again",
        );
        expect((await claudeCode())?.state).toBe("configured");
      } finally {
        await core.mgmt("POST", "/setup/clients/claude-code/disconnect");
      }
    });
  });
}

async function tabTo(page: Page, control: Locator) {
  await expect(control).toBeVisible();
  for (let presses = 0; presses < 150; presses++) {
    if (await control.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press("Tab");
  }
  throw new Error("the keyboard does not reach the control");
}
