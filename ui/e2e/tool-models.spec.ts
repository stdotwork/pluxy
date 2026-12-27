import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

test.setTimeout(300_000);
const core = useCore();
test.use({ trace: "off", screenshot: "off", video: "off" });

const ASKED = "claude-opus-5-5";
const LOGIN = "tool-models-login";

async function addLoginAccount() {
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id: LOGIN,
    models: ["alpha-model"],
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "tool-models-key", label: LOGIN },
  });
  expect(started.status).toBe(202);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`)).body.login
          .state,
    )
    .toBe("done");
}

test.beforeEach(async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
});

test("the steps under a tool name a model pluxy serves, and picking another changes the text", async ({
  page,
}) => {
  const served = await core.mgmt<{ models: { id: string }[] }>("GET", "/models");
  const names = served.body.models.map((m) => m.id);
  expect(names.length).toBeGreaterThan(1);
  await goTo(page, "Tools");
  const claude = page.locator('[data-part="tool-row"]').filter({ hasText: "Claude Code" });
  await expect(claude).toBeAttached();
  if (await claude.isHidden()) {
    await page.getByText(/^Not found \(/).click();
  }
  await claude.getByRole("link", { name: "Claude Code", exact: true }).click();
  const toolPage = page.locator('[data-part="tool-page"]');
  await expect(toolPage).toBeVisible();
  const byHand = toolPage.locator('[data-part="tool-by-hand"] summary');
  if ((await byHand.count()) > 0) {
    await byHand.click();
  }
  const steps = toolPage.locator('[data-part="tool-steps"]');
  const picker = steps.getByRole("combobox", { name: "Model Claude Code starts with", exact: true });
  const chosen = (await picker.locator(".b-select-value").textContent())?.trim() ?? "";
  expect(names).toContain(chosen);
  await expect(steps.locator("pre")).toContainText(`"model": "${chosen}"`);
  await expect(steps.locator("pre")).toContainText(`"ANTHROPIC_DEFAULT_HAIKU_MODEL": "${chosen}"`);
  await expect(steps.locator("pre")).not.toContainText("<model-id>");
  const other = names.find((n) => n !== chosen && n !== "");
  if (!other) throw new Error("the demo serves one model");
  await picker.click();
  await page
    .getByRole("option")
    .filter({ has: page.getByText(other, { exact: true }) })
    .click();
  await expect(picker.locator(".b-select-value")).toHaveText(other);
  await expect(steps.locator("pre")).toContainText(`"model": "${other}"`);
  await expect(steps.locator("pre")).not.toContainText(`"model": "${chosen}"`);
  const connect = toolPage.getByRole("button", { name: "Connect", exact: true });
  if ((await connect.count()) > 0) {
    await connect.click();
    await expect(toolPage).toContainText("Connected. Start Claude Code again so it reads the new settings.");
    const written = readFileSync(join(dirname(core.config), "home", ".claude", "settings.json"), "utf8");
    const settings = JSON.parse(written);
    expect(settings.model).toBe(other);
    for (const role of ["OPUS", "SONNET", "HAIKU"]) {
      expect(names).toContain(settings.env[`ANTHROPIC_DEFAULT_${role}_MODEL`]);
    }
    expect(written).not.toContain("<model-id>");
    await toolPage.getByRole("button", { name: "Disconnect", exact: true }).click();
    await expect(toolPage).toContainText("Disconnected.");
  }
});

test("a request for a model no account serves says what is served and leads to an alias", async ({
  page,
}) => {
  await addLoginAccount();
  const asked = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: ASKED, messages: [{ role: "user", content: "hi" }] }),
  });
  expect(asked.status).toBe(404);
  const body = (await asked.json()) as { error: { message: string } };
  expect(body.error.message).toContain(`no account serves model "${ASKED}". pluxy serves: `);
  expect(body.error.message).toContain("add a model alias to an account");

  await goTo(page, "Requests");
  const request = page.locator(".activity-request").filter({ hasText: ASKED }).first();
  await expect(request).toContainText("Model not served");
  await request.getByRole("button", { expanded: false }).click();
  const pane = page.locator('[data-part="detail"]');
  await expect(pane).toContainText(`No account serves ${ASKED}.`);
  await expect(pane).toContainText("These accounts serve:");
  await expect(pane).toContainText("add a model alias to an account");
  await expect(pane.getByRole("link", { name: "Tools", exact: true })).toHaveAttribute("href", "#/tools");

  await expect(pane.getByRole("link", { name: "Open alpha-1", exact: true })).toBeVisible();
  await pane.getByRole("link", { name: `Add an alias on ${LOGIN}`, exact: true }).click();
  const form = page.getByRole("dialog", { name: /^Edit /, exact: false });
  const aliases = form.getByRole("group", { name: "Account model aliases", exact: true });
  await expect(aliases.getByLabel("Alias", { exact: true })).toHaveValue(ASKED);
  await expect(aliases.getByLabel("Model name", { exact: true })).toHaveValue("");
  await expect(aliases.getByLabel("Model name", { exact: true })).toBeFocused();
  await expect(aliases).toContainText("A request for the Alias goes to the Model name.");
  await form.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("button", { name: "Discard changes", exact: true }).click();
  await expect(form).toHaveCount(0);
  expect(page.url()).not.toContain("alias=");
  await page.getByRole("button", { name: "Edit settings", exact: true }).click();
  await expect(aliases).toBeVisible();
  await expect(aliases.getByLabel("Alias", { exact: true })).toHaveCount(0);
});
