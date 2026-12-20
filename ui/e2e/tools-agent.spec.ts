import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

test.setTimeout(300_000);
const core = useCore({ tools: "claude" });
test.use({ trace: "off", screenshot: "off", video: "off" });

test.beforeEach(async ({ page }) => {
  await openPanel(page, core, "/panel/#/tools");
  await signIn(page, core);
  await goTo(page, "Tools");
});

const row = (page: Page, tool: string) => page.locator('[data-part="tool-row"]').filter({ hasText: tool });

function pluxyServer(): unknown {
  const file = join(dirname(core.config), "home", ".claude.json");
  if (!existsSync(file)) return undefined;
  const user = JSON.parse(readFileSync(file, "utf8")) as { mcpServers?: Record<string, unknown> };
  return user.mcpServers?.pluxy;
}

async function agentTools(): Promise<string | undefined> {
  const r = await core.mgmt<{ found: { clients: { id: string; agent_tools?: string }[] } }>("GET", "/setup");
  return r.body.found.clients.find((c) => c.id === "claude-code")?.agent_tools;
}

async function disconnect(page: Page) {
  const claude = row(page, "Claude Code");
  await claude.getByRole("button", { name: "Disconnect", exact: true }).click();
  await expect(claude.locator(".tools-row-status")).toHaveText("Not connected", { timeout: 60_000 });
  expect(pluxyServer()).toBeUndefined();
}

test("Connect adds agent tools by default, the switch takes them out and puts them back, and a change made elsewhere shows on the open page", async ({
  page,
}) => {
  const claude = row(page, "Claude Code");
  const box = claude.getByRole("checkbox", { name: "Agent tools" });
  await expect(box).toBeChecked();
  const about =
    "Agent tools let a tool's agent ask pluxy about quota, models, routes and failed requests. No key goes in its files.";
  await expect(page.locator('[data-part="tool-agent-about"]')).toHaveText(about);
  await expect(box).toHaveAccessibleDescription(about);
  await claude.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(claude).toContainText("Connected. Start Claude Code again so it reads the new settings.", {
    timeout: 60_000,
  });

  const turned = claude.getByRole("switch", { name: "Agent tools" });
  await expect(turned).toBeChecked();
  expect(await agentTools()).toBe("on");
  expect(pluxyServer()).toMatchObject({ type: "stdio", args: expect.arrayContaining(["mcp"]) });
  expect(JSON.stringify(pluxyServer())).not.toContain(core.key);

  await turned.click();
  await expect(claude).toContainText("Agent tools are off. Start Claude Code again so it reads the change.");
  await expect(turned).not.toBeChecked();
  expect(await agentTools()).toBe("off");
  expect(pluxyServer()).toBeUndefined();
  await expect(claude.locator(".tools-row-status")).toHaveText("Connected");

  await turned.click();
  await expect(claude).toContainText("Agent tools are on. Start Claude Code again so it reads the change.");
  await expect(turned).toBeChecked();
  expect(await agentTools()).toBe("on");
  expect(pluxyServer()).toMatchObject({ type: "stdio" });

  const elsewhere = await core.mgmt("POST", "/setup/clients/claude-code/agent-tools", { on: false });
  expect(elsewhere.status).toBe(200);
  await expect(turned).not.toBeChecked();
  const back = await core.mgmt("POST", "/setup/clients/claude-code/agent-tools", { on: true });
  expect(back.status).toBe(200);
  await expect(turned).toBeChecked();

  await disconnect(page);
});

test("unticking Agent tools before Connect connects the tool without them", async ({ page }) => {
  const claude = row(page, "Claude Code");
  await claude.getByRole("checkbox", { name: "Agent tools" }).uncheck();
  await claude.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(claude).toContainText("Connected. Start Claude Code again so it reads the new settings.", {
    timeout: 60_000,
  });
  await expect(claude.getByRole("switch", { name: "Agent tools" })).not.toBeChecked();
  expect(await agentTools()).toBe("off");
  expect(pluxyServer()).toBeUndefined();
  await disconnect(page);
});

test("the tool's page explains agent tools and turns them off and on", async ({ page }) => {
  await row(page, "Claude Code").getByRole("button", { name: "Connect", exact: true }).click();
  await expect(row(page, "Claude Code")).toContainText("Connected.", { timeout: 60_000 });
  await row(page, "Claude Code").getByRole("link", { name: "Claude Code", exact: true }).click();
  const section = page.getByRole("region", { name: "Agent tools" });
  await expect(section).toContainText("pluxy adds itself to Claude Code as an MCP server");
  await expect(section).toContainText(
    "Only the command that starts pluxy goes in Claude Code's files, never a key.",
  );
  const turned = section.getByRole("switch", { name: "Agent tools" });
  await expect(turned).toBeChecked();
  await turned.click();
  await expect(section).toContainText("Agent tools are off.");
  expect(await agentTools()).toBe("off");
  expect(pluxyServer()).toBeUndefined();
  await turned.click();
  await expect(section).toContainText("Agent tools are on.");
  expect(await agentTools()).toBe("on");
  expect(pluxyServer()).toMatchObject({ type: "stdio" });
  await goTo(page, "Tools");
  await disconnect(page);
});

test("a tool set up outside pluxy's Connect, as the desktop app sets it up, gets agent tools through core, and the open page follows", async ({
  page,
}) => {
  const home = join(dirname(core.config), "home");
  const settings = join(home, ".claude", "settings.json");
  mkdirSync(dirname(settings), { recursive: true });
  const byTheApp = `${JSON.stringify(
    {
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
  const claude = row(page, "Claude Code");
  await expect(claude.getByRole("switch", { name: "Agent tools" })).toHaveCount(0);

  const on = await core.mgmt<{ client: { agent_tools?: string; connected_by_pluxy?: boolean } }>(
    "POST",
    "/setup/clients/claude-code/agent-tools",
    { on: true },
  );
  expect(on.status).toBe(200);
  expect(on.body.client).toMatchObject({ agent_tools: "on" });
  expect(on.body.client.connected_by_pluxy).toBeFalsy();
  const turned = claude.getByRole("switch", { name: "Agent tools" });
  await expect(turned).toBeChecked({ timeout: 30_000 });
  expect(pluxyServer()).toMatchObject({ type: "stdio", args: expect.arrayContaining(["mcp"]) });

  await turned.click();
  await expect(claude).toContainText("Agent tools are off. Start Claude Code again so it reads the change.");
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
  await expect(claude.getByRole("switch", { name: "Agent tools" })).toHaveCount(0);
});
