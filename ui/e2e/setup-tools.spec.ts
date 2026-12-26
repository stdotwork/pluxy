import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ firstRun: true });

test("a tool connected on another page shows as connected when Setup is opened again", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await expect(page.getByRole("heading", { level: 1, name: "Set up pluxy" })).toBeVisible();
  const tools = page.locator('[data-part="setup-rail"] li[data-step="tools"]');
  await expect(tools).toHaveAttribute("data-state", "todo");

  await page.evaluate(() => {
    location.hash = "#/tools";
  });
  await expect(page.getByRole("heading", { level: 1, name: "Tools" })).toBeVisible();
  const settings = join(dirname(core.config), "home", ".claude", "settings.json");
  mkdirSync(dirname(settings), { recursive: true });
  writeFileSync(
    settings,
    JSON.stringify({
      env: {
        ANTHROPIC_BASE_URL: core.base,
        ANTHROPIC_AUTH_TOKEN: core.clientKey,
        CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: "1",
        CLAUDE_CODE_AUTO_MODE_SERVER: "0",
      },
    }),
  );
  const addOn = await core.mgmt("POST", "/packages", {
    id: "pluxy/claude-code",
    registry: "bundled",
    enable: true,
  });
  expect(addOn.status).toBe(200);

  await page.evaluate(() => {
    location.hash = "#/setup";
  });
  await expect(page.getByRole("heading", { level: 1, name: "Set up pluxy" })).toBeVisible();
  await expect(tools).toHaveAttribute("data-state", "done");
  await tools.getByRole("button").click();
  const row = page
    .locator('[data-part="setup-step"][data-step="tools"]')
    .locator('[data-part="tool-row"]')
    .filter({ hasText: "Claude Code" });
  await expect(row).toHaveAttribute("data-state", "configured");
});

test("Set up another tool by hand leaves Setup with a way back, and the way back is gone once Setup is finished", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await expect(page.getByRole("heading", { level: 1, name: "Set up pluxy" })).toBeVisible();
  await page.locator('[data-part="setup-rail"] li[data-step="tools"] button').click();
  await page.getByRole("link", { name: "Set up another tool by hand" }).click();
  const strip = page.locator('[data-part="back-to-setup"]');
  await expect(strip).toContainText("You are in the middle of setting up pluxy.");
  await strip.getByRole("link", { name: "Back to setup" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Set up pluxy" })).toBeVisible();
  await page.locator('[data-part="setup-rail"] li[data-step="done"] button').click();
  await page.getByRole("button", { name: "Go to Overview", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  await expect(strip).toHaveCount(0);
});
