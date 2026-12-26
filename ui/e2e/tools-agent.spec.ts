import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, pageTitle, signIn, useCore } from "./support";

test.setTimeout(300_000);
const core = useCore({ tools: "claude" });
test.use({ trace: "off", screenshot: "off", video: "off" });

test.beforeEach(async ({ page }) => {
  await openPanel(page, core, "/panel/#/tools");
  await signIn(page, core);
  await goTo(page, "Tools");
});

const row = (page: Page, tool: string) => page.locator('[data-part="tool-row"]').filter({ hasText: tool });
const hint =
  "Claude Code's agent can ask pluxy about quota, models, routes and failed requests. These checks run without asking and can't change your settings.";

function pluxyServer(): unknown {
  const file = join(dirname(core.config), "home", ".claude.json");
  if (!existsSync(file)) return undefined;
  const user = JSON.parse(readFileSync(file, "utf8")) as { mcpServers?: Record<string, unknown> };
  return user.mcpServers?.pluxy;
}

interface Client {
  id: string;
  state?: string;
  agent_tools?: string;
  connected_by_pluxy?: boolean;
}

async function claudeCode(): Promise<Client | undefined> {
  const r = await core.mgmt<{ found: { clients: Client[] } }>("GET", "/setup");
  return r.body.found.clients.find((c) => c.id === "claude-code");
}

async function agentTools(): Promise<string | undefined> {
  return (await claudeCode())?.agent_tools;
}

async function openToolPage(page: Page) {
  await row(page, "Claude Code").getByRole("link", { name: "Claude Code", exact: true }).click();
  await expect(pageTitle(page)).toHaveText("Claude Code");
  return page.getByRole("region", { name: "Agent tools" });
}

async function disconnect(page: Page) {
  await goTo(page, "Tools");
  const claude = row(page, "Claude Code");
  await claude.getByRole("button", { name: "Disconnect", exact: true }).click();
  await expect(claude.locator(".tools-row-status")).toHaveText("Not connected", { timeout: 60_000 });
  expect(pluxyServer()).toBeUndefined();
}

test("Connect adds agent tools by default, the switch takes them out and puts them back, and a change made elsewhere shows on the open page", async ({
  page,
}) => {
  const claude = row(page, "Claude Code");
  await claude.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(claude).toContainText("Connected. Start Claude Code again so it reads the new settings.", {
    timeout: 60_000,
  });

  const section = await openToolPage(page);
  const turned = section.getByRole("switch", { name: "Agent tools" });
  await expect(turned).toBeChecked();
  expect(await agentTools()).toBe("on");
  expect(pluxyServer()).toMatchObject({ type: "stdio", args: expect.arrayContaining(["mcp"]) });
  expect(JSON.stringify(pluxyServer())).not.toContain(core.key);
  const connected = (await claudeCode())?.state;

  await turned.click();
  await expect(section).toContainText("Agent tools are off. Start Claude Code again so it reads the change.");
  await expect(turned).not.toBeChecked();
  expect(await agentTools()).toBe("off");
  expect(pluxyServer()).toBeUndefined();
  expect(await claudeCode()).toMatchObject({ state: connected, connected_by_pluxy: true });

  await turned.click();
  await expect(section).toContainText("Agent tools are on. Start Claude Code again so it reads the change.");
  await expect(turned).toBeChecked();
  expect(await agentTools()).toBe("on");
  expect(pluxyServer()).toMatchObject({ type: "stdio" });

  const elsewhere = await core.mgmt("POST", "/setup/clients/claude-code/agent-tools", { on: false });
  expect(elsewhere.status).toBe(200);
  await expect(turned).not.toBeChecked();
  await expect(section).not.toContainText("Agent tools are on.");
  const back = await core.mgmt("POST", "/setup/clients/claude-code/agent-tools", { on: true });
  expect(back.status).toBe(200);
  await expect(turned).toBeChecked();

  await disconnect(page);
});

test("unticking Agent tools before Connect connects the tool without them", async ({ page }) => {
  const section = await openToolPage(page);
  const box = section.getByRole("checkbox", { name: "Agent tools" });
  await expect(box).toBeChecked();
  await expect(box).toHaveAccessibleDescription(`Add when connecting ${hint}`);
  await box.uncheck();
  await page
    .locator('[data-part="tool-actions"]')
    .getByRole("button", { name: "Connect", exact: true })
    .click();
  await expect(section.getByRole("switch", { name: "Agent tools" })).toBeVisible({ timeout: 60_000 });
  await expect(section.getByRole("switch", { name: "Agent tools" })).not.toBeChecked();
  expect(await agentTools()).toBe("off");
  expect(pluxyServer()).toBeUndefined();
  await disconnect(page);
});

test("the tool's page explains agent tools and turns them off and on", async ({ page }) => {
  await row(page, "Claude Code").getByRole("button", { name: "Connect", exact: true }).click();
  await expect(row(page, "Claude Code")).toContainText("Connected.", { timeout: 60_000 });
  const section = await openToolPage(page);
  await expect(section).toContainText(hint);
  const turned = section.getByRole("switch", { name: "Agent tools" });
  await expect(turned).toBeChecked();
  const save = Promise.withResolvers<void>();
  let changes = 0;
  await page.route("**/setup/clients/claude-code/agent-tools", async (route) => {
    changes++;
    await save.promise;
    await route.continue();
  });
  try {
    await turned.press("Space");
    await expect(turned).toHaveAttribute("aria-busy", "true");
    await expect(turned).toBeFocused();
    await page.keyboard.press("Space");
    await expect(turned).not.toBeChecked();
  } finally {
    save.resolve();
  }
  await expect(section).toContainText("Agent tools are off.");
  expect(changes).toBe(1);
  await expect(turned).toBeFocused();
  expect(await agentTools()).toBe("off");
  expect(pluxyServer()).toBeUndefined();
  await page.keyboard.press("Space");
  await expect(section).toContainText("Agent tools are on.");
  await expect(turned).toBeFocused();
  expect(await agentTools()).toBe("on");
  expect(pluxyServer()).toMatchObject({ type: "stdio" });
  await goTo(page, "Tools");
  await disconnect(page);
});

test("agent tools work both ways for an external connection without replacing its settings", async ({
  page,
}) => {
  const install = await core.mgmt("POST", "/setup/apply", { picks: ["pluxy/claude-code"] });
  expect(install.body).toMatchObject({ results: [{ status: "done" }] });
  const home = join(dirname(core.config), "home");
  const settings = join(home, ".claude", "settings.json");
  mkdirSync(dirname(settings), { recursive: true });
  const byTheApp = `${JSON.stringify(
    {
      model: "fake-model",
      env: {
        ANTHROPIC_BASE_URL: core.base,
        ANTHROPIC_AUTH_TOKEN: "sk-from-the-app",
        CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: "1",
        CLAUDE_CODE_AUTO_MODE_SERVER: "0",
      },
    },
    null,
    2,
  )}\n`;
  writeFileSync(settings, byTheApp);
  const section = await openToolPage(page);
  const turned = section.getByRole("switch", { name: "Agent tools" });
  await expect(page.getByRole("region", { name: "Current settings" })).toContainText("fake-model");
  await expect(turned).toBeVisible();
  await expect(turned).not.toBeChecked();
  await turned.press("Space");
  await expect(section).toContainText("Agent tools are on.");
  await expect(turned).toBeFocused();
  await expect(turned).toBeChecked();
  expect(await claudeCode()).toMatchObject({ state: "configured", agent_tools: "on" });
  expect((await claudeCode())?.connected_by_pluxy).toBeFalsy();
  expect(pluxyServer()).toMatchObject({ type: "stdio", args: expect.arrayContaining(["mcp"]) });

  await page.keyboard.press("Space");
  await expect(section).toContainText("Agent tools are off. Start Claude Code again so it reads the change.");
  expect(await agentTools()).toBe("off");
  expect(pluxyServer()).toBeUndefined();
  expect(readFileSync(settings, "utf8")).toBe(byTheApp);

  expect((await core.mgmt("POST", "/setup/clients/claude-code/agent-tools", { on: true })).status).toBe(200);
  await expect(turned).toBeChecked({ timeout: 30_000 });
  const gone = await core.mgmt<{
    client: { state?: string; agent_tools?: string; connected_by_pluxy?: boolean };
  }>("POST", "/setup/clients/claude-code/disconnect");
  expect(gone.status).toBe(200);
  expect(gone.body.client).toMatchObject({ state: "configured", agent_tools: "off" });
  expect(gone.body.client.connected_by_pluxy).toBeFalsy();
  expect(pluxyServer()).toBeUndefined();
  expect(readFileSync(settings, "utf8")).toBe(byTheApp);
  await expect(turned).toBeVisible();
  await expect(turned).not.toBeChecked();
  await goTo(page, "Tools");
  await expect(
    row(page, "Claude Code").getByRole("link", { name: "Claude Code" }),
  ).toHaveAccessibleDescription(/Agent tools off/);
});
