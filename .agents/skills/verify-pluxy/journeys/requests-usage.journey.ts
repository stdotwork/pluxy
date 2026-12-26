import { readFileSync } from "node:fs";
import { join } from "node:path";
import { type Journey, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, expect, step, core } = j;
  const go = async (hash: string) => {
    await page.goto(`${core.base}/panel/#/${hash}`);
    await expect(page.getByRole("heading", { level: 1 }).first()).toBeVisible();
  };
  const rows = page.locator('[data-part="request-row"]');
  const reasons = page.getByRole("region", { name: "Why they failed" });
  await step("sign-in", () => signIn(j));

  await step("requests", async () => {
    await go("requests");
    await expect(rows.first()).toBeVisible();
    await expect(page.locator('[data-part="request-source"]').first()).toBeVisible();
    j.note(`first row: ${(await rows.first().innerText()).replace(/\s+/g, " ")}`);
  });

  await step("failed-reasons", async () => {
    await go("requests?failed=1");
    await expect(reasons).toBeVisible();
    j.note(`reasons: ${(await reasons.innerText()).replace(/\s+/g, " ")}`);
  });

  await step("one-reason", async () => {
    const chip = reasons.locator("[data-reason]:not([data-reason=auth])").first();
    const label = (await chip.locator(".cause-name").innerText()).trim();
    await expect(chip).toHaveAttribute("aria-pressed", "false");
    await expect
      .poll(async () => new Set(await rows.locator('[data-result="failed"]').allInnerTexts()).size)
      .toBeGreaterThan(1);
    await chip.click();
    await expect(chip).toHaveAttribute("aria-pressed", "true");
    const reason = new URL(page.url().replace("#/", "")).searchParams.get("reason");
    expect(reason).toBe(await chip.getAttribute("data-reason"));
    await expect(rows.first()).toBeVisible();
    await expect
      .poll(async () => [...new Set(await rows.locator('[data-result="failed"]').allInnerTexts())])
      .toEqual([label]);
    const fromCore = await core.mgmt("GET", `/usage/events?before=0&limit=1000&failed=true`);
    const shown = await rows.count();
    const words = await rows.locator('[data-result="failed"]').allInnerTexts();
    j.note(
      `reason ${reason} (${label}): ${shown} rows, words ${[...new Set(words)].join(", ")}; core has ${fromCore.body.events.length} failed`,
    );
    expect(shown).toBeGreaterThan(0);
    expect([...new Set(words)]).toEqual([label]);
    const pressed = await chip.evaluate((el) => getComputedStyle(el).backgroundColor);
    const every = await reasons
      .locator("[data-reason][aria-pressed=false]")
      .first()
      .evaluate((el) => getComputedStyle(el).backgroundColor);
    j.note(`pressed chip background ${pressed}, unpressed ${every}`);
    expect(pressed).not.toBe(every);
    for (let i = 0; i < 6 && (await page.getByRole("button", { name: "Show older" }).count()) > 0; i++)
      await page.getByRole("button", { name: "Show older" }).click();
    await expect(page.getByText(/^That is every matching request pluxy keeps, back to /)).toBeVisible();
  });

  await step("row-detail", async () => {
    await go("requests");
    const priced = rows.filter({ has: page.locator('[data-cost="subscription"]') }).first();
    await priced.click();
    const detail = page.locator('[data-part="detail"]');
    await expect(detail.getByText(/^first\stoken /)).toBeVisible();
    await expect(detail.getByText("subscription", { exact: true })).toBeVisible();
    j.note(`detail: ${(await detail.innerText()).replace(/\s+/g, " ")}`);
  });

  await step("extension-row", async () => {
    await page.keyboard.press("Escape");
    const fromExtension = rows.filter({
      has: page.locator('[data-part="request-source"]').getByText("Alpha", { exact: true }),
    });
    for (let i = 0; i < 6 && (await fromExtension.count()) === 0; i++) {
      const older = page.getByRole("button", { name: "Show older" });
      if ((await older.count()) === 0) break;
      await older.click();
    }
    await fromExtension.first().click();
    const detail = page.locator('[data-part="detail"]');
    await expect(detail.getByRole("link", { name: /, an extension$/ })).toHaveAttribute(
      "href",
      /^#\/extensions\//,
    );
    j.note(`extension detail: ${(await detail.innerText()).replace(/\s+/g, " ")}`);
  });

  await step("cached-tokens", async () => {
    await page.keyboard.press("Escape");
    await go("requests");
    const detail = page.locator('[data-part="detail"]');
    for (let i = 0; i < 40; i++) {
      await rows.nth(i).click();
      if ((await detail.getByText(/ cached$/).count()) > 0) break;
    }
    await expect(detail.getByText(/ cached$/)).toBeVisible();
  });

  await step("usage", async () => {
    await go("usage");
    const tiles = page.locator('[data-part="usage-tiles"]');
    await expect(tiles.getByText("Paid per use", { exact: true })).toBeVisible();
    j.note(`tiles: ${(await tiles.innerText()).replace(/\s+/g, " ")}`);
    const u = await core.mgmt(
      "GET",
      `/usage?since=${encodeURIComponent(new Date(Date.now() - 6 * 864e5).toISOString())}`,
    );
    j.note(
      `core totals: requests ${u.body.total_requests}, cost ${u.body.cost_usd}, subscription ${u.body.subscription_cost_usd}, unpriced ${u.body.unpriced_requests}`,
    );
  });

  await step("usage-spend-chart", async () => {
    await page.getByRole("radio", { name: /^Covered by plans/ }).check();
    await expect(page.getByRole("heading", { name: "Covered by plans by tool" })).toBeVisible();
    await expect(page.locator('[data-part="usage-paid"]')).toBeVisible();
  });

  await step("breakdown-adds-up", async () => {
    const table = page.locator('[data-part="usage-breakdown"]');
    const counts = (await table.locator("tbody tr td[data-label='Requests']").allInnerTexts()).map((s) =>
      Number(s.replace(/,/g, "")),
    );
    const total = Number(
      ((await page.locator('[data-metric="requests"] .usage-tile-value').innerText()) || "0").replace(
        /,/g,
        "",
      ),
    );
    j.note(
      `breakdown rows ${counts.join(" + ")} = ${counts.reduce((a, b) => a + b, 0)}, total tile ${total}`,
    );
    expect(counts.reduce((a, b) => a + b, 0)).toBe(total);
  });

  await step("history-save-and-add", async () => {
    const history = page.locator('[data-part="usage-history"]');
    await history.scrollIntoViewIfNeeded();
    await history.locator("summary").click();
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      history.getByRole("button", { name: "Save history" }).click(),
    ]);
    const file = join(j.out, download.suggestedFilename());
    await download.saveAs(file);
    const lines = readFileSync(file, "utf8").trim().split("\n");
    j.note(`saved ${download.suggestedFilename()}: ${lines.length} lines`);
    await history.locator('input[type="file"]').setInputFiles(file);
    await expect(history.getByText(/^Added 0 requests\./)).toBeVisible({ timeout: 30_000 });
    j.note(`added back: ${(await history.innerText()).replace(/\s+/g, " ")}`);
    await page.getByRole("radio", { name: "30 days" }).check();
    await expect(page.getByRole("radio", { name: "30 days" })).toBeChecked();
    await expect(history.getByText(/^Added 0 requests\./)).toBeVisible();
  });
}
