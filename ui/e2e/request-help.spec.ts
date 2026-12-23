import { expect, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

test("an unserved model names the provider when two accounts share a label", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await openPanel(page, core, "/panel/#/requests?failed=1");
  await signIn(page, core);
  const request = page.locator(".activity-request").filter({ hasText: "Model not served" }).first();
  await request.getByRole("button", { expanded: false }).click();
  const detail = page.locator('[data-part="detail"]');
  await expect(detail).toContainText("These accounts serve:");
  for (const [provider, id] of [
    ["Antigravity", "ag-pro"],
    ["ChatGPT (Codex)", "codex-plus"],
  ]) {
    const link = detail.getByRole("link", { name: `Add an alias on Spare · ${provider}`, exact: true });
    await expect.soft(link).toHaveAttribute("href", `#/accounts/${id}?alias=gpt-demo-ultra`);
  }
  await expect(detail.getByRole("link", { name: "Add an alias on Studio", exact: true })).toBeVisible();
  const table = page.locator('[data-part="requests-table"]');
  await expect
    .poll(async () => {
      const end = await table.evaluate((el) => el.getBoundingClientRect().right);
      const start = await detail.evaluate((el) => el.getBoundingClientRect().left);
      return start - end;
    })
    .toBeGreaterThanOrEqual(0);
});

test("a successful request states the provider once and keeps the model readable beside details", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await openPanel(page, core, "/panel/#/requests");
  await signIn(page, core);
  const requests = page.locator('[data-part="request-row"]');
  const spare = requests.filter({ hasText: "gpt-demo-large" }).filter({ hasText: "Spare" }).first();
  await spare.getByRole("button", { expanded: false }).click();
  const detail = page.locator('[data-part="detail"]');
  await expect(detail).toBeVisible();
  await expect.soft(detail.locator(".request-chips .request-account-name")).toHaveText("Spare");
  await expect.soft(detail.locator(".request-story")).not.toContainText("Spare · ChatGPT (Codex)");
  const claude = requests.filter({ hasText: "claude-demo-sonnet" }).first();
  await expect(claude).toBeVisible();
  await expect
    .poll(() =>
      claude
        .locator(".req-source, .req-model-name")
        .evaluateAll((cells) => cells.map((cell) => cell.scrollWidth <= cell.clientWidth + 1)),
    )
    .toEqual([true, true]);
});

test("a repeated request opened from its address on a phone takes focus in the pane and hands it back to its row", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core, "/panel/#/requests");
  await signIn(page, core);
  await page.locator('[data-part="request-run"] .req-open').first().click();
  const trace = await page.locator("[data-in-run]").nth(1).getAttribute("data-trace");
  if (!trace) throw new Error("the pool has no traced request");
  await page.goto(`${core.base}/panel/#/requests?trace=${trace}`);
  await page.reload();
  const detail = page.locator('[data-part="detail"]');
  await expect(detail).toBeVisible();
  await expect(detail).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(detail).toHaveCount(0);
  await expect(page.locator(`[data-trace="${trace}"] .req-open`)).toBeFocused();
});

test("the details step through the requests in the order they are listed, opening the rows they reach", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await openPanel(page, core, "/panel/#/requests");
  await signIn(page, core);
  const runs = page.locator('[data-part="request-run"]');
  const inRun = page.locator("[data-in-run]");
  const detail = page.locator('[data-part="detail"]');
  const run = runs.first().getByRole("button");
  await run.click();
  await expect(run).toHaveAttribute("aria-expanded", "true");
  await expect(detail).toHaveCount(0);
  const count = await inRun.count();
  expect(count).toBeGreaterThan(1);
  const last = inRun.nth(count - 1).getByRole("button");
  await last.click();
  await expect(detail).toBeVisible();
  await expect(last).toHaveAttribute("aria-expanded", "true");
  await run.click();
  await expect(run).toHaveAttribute("aria-expanded", "false");
  await expect(inRun).toHaveCount(0);
  await expect(detail).toHaveCount(0);

  await run.click();
  await inRun.first().getByRole("button").click();
  await detail.focus();
  await page.keyboard.press("ArrowDown");
  await expect(inRun.nth(1).getByRole("button")).toHaveAttribute("aria-expanded", "true");
});
