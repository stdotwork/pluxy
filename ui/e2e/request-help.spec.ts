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
