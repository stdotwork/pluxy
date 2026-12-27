import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, type Locator, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

test.setTimeout(300_000);
const core = useCore({ firstRun: true });
test.use({ trace: "off", screenshot: "off", video: "off" });

test.beforeEach(async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await openPanel(page, core, "/panel/#/tools");
  await signIn(page, core);
  await goTo(page, "Tools");
});

const row = (page: Page, tool: string) => page.locator('[data-part="tool-row"]').filter({ hasText: tool });
const keys = (page: Page) => page.getByRole("region", { name: "Keys", exact: true });
const keyRow = (page: Page, name: string) => page.locator('[data-part="tool-key"]').filter({ hasText: name });
const openKeyMenu = async (item: Locator) => {
  await item.locator('button[aria-haspopup="menu"]').click();
};

async function forgetMadeKeys() {
  const all = await core.mgmt<{ keys: { id: string }[] }>("GET", "/client-keys");
  for (const key of all.body.keys.slice(1)) await core.mgmt("DELETE", `/client-keys/${key.id}`);
}
test.afterEach(forgetMadeKeys);

test("lists the tools pluxy found, with their state, and warns that there is no account", async ({
  page,
}) => {
  await expect(page.getByRole("heading", { level: 1, name: "Tools" })).toBeVisible();
  const claude = row(page, "Claude Code");
  await expect(claude).toContainText("2.4.1");
  await expect(claude).toContainText("Not connected");
  await expect(claude).toContainText("Connect changes ~/.claude/settings.json");
  await expect(claude.getByRole("link", { name: "Claude Code", exact: true })).toHaveAttribute(
    "href",
    "#/tools/claude-code",
  );
  await expect(
    page.getByText("pluxy has no accounts yet, so a coding tool you set up here will get errors."),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "Add an account" })).toHaveAttribute("href", "#/add-account");
  await page.getByText(/^Not found \(/).click();
  for (const name of ["Claude Desktop", "Codex"]) {
    await expect(row(page, name)).toContainText("Not installed");
    await expect(row(page, name).getByRole("button")).toHaveCount(0);
  }
  const manual = page.getByRole("region", { name: "Manual setup" });
  await expect(manual.getByRole("link", { name: "Setup guide" })).toHaveAttribute("href", "#/tools/other");
  await expect(manual).toContainText(`${core.base}/v1`);
  await expect(keys(page)).toBeVisible();
  await expect(page.getByRole("link", { name: "Tools", exact: true })).toBeVisible();
});

async function addServingAccount() {
  expect(
    (await core.mgmt("POST", "/packages", { id: "pluxy/claude", registry: "bundled", enable: true })).status,
  ).toBe(200);
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id: "tools-a",
    extension: "pluxy/claude",
    method: "api_key",
    input: { api_key: "test-tools-a" },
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

async function removeServingAccount() {
  expect((await core.mgmt("DELETE", "/accounts/tools-a")).status).toBe(204);
  expect((await core.mgmt("DELETE", "/packages/pluxy/claude")).status).toBe(204);
}

test("Connect writes Claude Code's settings on pluxy's computer, and Disconnect puts them back", async ({
  page,
}) => {
  await addServingAccount();
  try {
    const claude = row(page, "Claude Code");
    await claude.getByRole("button", { name: "Connect", exact: true }).click();
    await expect(claude).toContainText("Connected. Start Claude Code again so it reads the new settings.");
    await expect(claude.getByRole("button", { name: "Test Claude Code", exact: true })).toBeVisible();
    await expect(claude.locator(".tools-row-status")).toContainText("Connected");
    await expect(claude.locator('[data-part="tool-note"]')).toBeFocused();
    await expect(claude.getByRole("button", { name: "Connect", exact: true })).toHaveCount(0);
    const written = readFileSync(join(dirname(core.config), "home", ".claude", "settings.json"), "utf8");
    expect(written).not.toContain("<model-id>");
    expect(written).toContain('"model": "opus"');
    expect(written).toContain(`"ANTHROPIC_BASE_URL": "${core.base}"`);
    const read = await core.mgmt<{
      found: { clients: { id: string; state: string; connected_by_pluxy?: boolean }[] };
    }>("GET", "/setup");
    expect(read.body.found.clients.find((c) => c.id === "claude-code")).toMatchObject({
      state: "configured",
      connected_by_pluxy: true,
    });
    await keys(page).getByText("Keys of connected tools (1)").click();
    await expect(keyRow(page, "Claude Code")).toBeVisible();
    await expect(page.locator('[data-part="key-value"]')).toHaveCount(0);

    await claude.getByRole("button", { name: "Disconnect", exact: true }).click();
    await expect(claude).toContainText(
      "Disconnected. pluxy removed ~/.claude/settings.json, which it had made.",
    );
    await expect(claude.getByRole("button", { name: "Test Claude Code", exact: true })).toHaveCount(0);
    await expect(claude).toContainText("Not connected");
    await expect(claude.getByRole("button", { name: "Connect", exact: true })).toBeVisible();
    await expect(keys(page).locator('[data-part="tool-key"]')).toHaveCount(1);
    const after = await core.mgmt<{
      found: { clients: { id: string; state: string; connected_by_pluxy?: boolean }[] };
    }>("GET", "/setup");
    const back = after.body.found.clients.find((c) => c.id === "claude-code");
    expect(back?.state).toBe("not-configured");
    expect(back?.connected_by_pluxy).toBeUndefined();
  } finally {
    await removeServingAccount();
  }
});

test("a tool whose settings moved since pluxy last looked is never called connected when the page opens", async ({
  page,
}) => {
  await addServingAccount();
  const settings = join(dirname(core.config), "home", ".claude", "settings.json");
  try {
    expect((await core.mgmt("POST", "/setup/clients/claude-code/connect", {})).status).toBe(200);
    const moved = readFileSync(settings, "utf8").replace(core.base, "http://127.0.0.1:9");
    writeFileSync(settings, moved);
    const look = Promise.withResolvers<void>();
    await page.route("**/setup/scan", async (route) => {
      await look.promise;
      await route.continue();
    });
    for (const open of ["#/tools", "#/tools/claude-code"]) {
      await page.goto(`${core.base}/panel/${open}`);
      await page.reload();
      const status = page.locator(
        open === "#/tools"
          ? '[data-part="tool-row"]:has-text("Claude Code") .tools-row-status'
          : '[data-part="tool-hero"] [data-part="state-chip"]',
      );
      await expect(status).toHaveText("Checking…");
    }
    look.resolve();
    await expect(page.locator('[data-part="tool-hero"]')).toContainText("Points elsewhere");
    await goTo(page, "Tools");
    await expect(row(page, "Claude Code").locator(".tools-row-status")).toHaveText(
      "Points at another address",
    );
    const review = row(page, "Claude Code").getByRole("link", { name: "Review settings" });
    await expect(review).toHaveAttribute("href", "#/tools/claude-code");
    await review.press("Enter");
    await expect(page.locator('[data-part="tool-hero"]')).toContainText("Points elsewhere");
    expect(readFileSync(settings, "utf8")).toBe(moved);
  } finally {
    await core.mgmt("POST", "/setup/clients/claude-code/disconnect");
    rmSync(settings, { force: true });
    await removeServingAccount();
  }
});

test("a refused Connect says why under the row and changes nothing", async ({ page }) => {
  const home = join(dirname(core.config), "home");
  expect(existsSync(home)).toBe(true);
  const folder = join(home, ".claude");
  const settings = join(folder, "settings.json");
  mkdirSync(folder, { recursive: true });
  writeFileSync(settings, '{"env": ');
  try {
    const claude = row(page, "Claude Code");
    await claude.getByRole("button", { name: "Connect", exact: true }).click();
    await expect(claude.locator('[data-part="tool-note"]')).toContainText("Could not connect Claude Code.");
    expect(readFileSync(settings, "utf8")).toBe('{"env": ');
    await expect(claude.locator('[data-part="tool-note"]')).toBeFocused();
    await expect(claude.locator(".tools-row-status")).toHaveText("Not connected");
    await expect(keys(page).locator('[data-part="tool-key"]')).toHaveCount(1);
    await claude.getByRole("link", { name: "Claude Code", exact: true }).click();
    await page.locator('[data-part="tool-by-hand"] summary').click();
    await expect(page.locator('[data-part="tool-steps"]')).toBeVisible();
  } finally {
    rmSync(settings);
  }
});

test("clicking a tool row opens its page with by-hand steps", async ({ page }) => {
  const claude = row(page, "Claude Code");
  await claude.getByRole("link", { name: "Claude Code", exact: true }).click();
  await expect(page.locator('[data-part="tool-page"]')).toBeVisible();
  await page.locator('[data-part="tool-by-hand"] summary').click();
  const steps = page.locator('[data-part="tool-steps"]');
  await expect(steps).toContainText("Make a key for Claude Code.");
  await expect(steps).toContainText("Put this in ~/.claude/settings.json:");
  await expect(steps.locator("pre")).toContainText("<client-key>");
  await expect(steps).toContainText(
    "If the file already has settings, add these lines to them instead of replacing the file.",
  );
  await expect(steps).toContainText("Start Claude Code again so it reads the new settings.");
  await goTo(page, "Tools");
  await page.getByText(/^Not found \(/).click();
  await row(page, "OpenCode").getByRole("link", { name: "OpenCode", exact: true }).click();
  await expect(page.locator('[data-part="tool-page"]')).toHaveAttribute("data-tool", "opencode");
  await page.locator('[data-part="tool-by-hand"] summary').click();
  await expect(page.locator('[data-part="tool-steps"] pre')).toContainText("<model-id>");
  await expect(
    page.locator('[data-part="tool-steps"]').getByRole("link", { name: "Models your tools can ask for" }),
  ).toHaveAttribute("href", "#/models");
});

test("Make key on the tool page puts a real key in the text and names it in Keys", async ({ page }) => {
  await row(page, "Claude Code").getByRole("link", { name: "Claude Code", exact: true }).click();
  await page.locator('[data-part="tool-by-hand"] summary').click();
  const steps = page.locator('[data-part="tool-steps"]');
  await steps.getByRole("button", { name: "Make key", exact: true }).click();
  await expect(steps).toContainText("Done. The key is in the text below.");
  await expect(steps.locator("pre")).not.toContainText("<client-key>");
  const preText = (await steps.locator("pre").textContent()) ?? "";
  const match = /"ANTHROPIC_AUTH_TOKEN":\s*"([^"]+)"/.exec(preText);
  const key = match?.[1] ?? "";
  expect(key.startsWith("sk-") && key.length > 16).toBe(true);
  const status = await fetch(`${core.base}/v1/models`, { headers: { Authorization: `Bearer ${key}` } });
  expect(status.status).toBe(200);
  expect(
    await page.evaluate((secret) => !JSON.stringify([localStorage, sessionStorage]).includes(secret), key),
  ).toBe(true);
  await steps.getByRole("button", { name: "Copy", exact: true }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain(
    `"ANTHROPIC_AUTH_TOKEN": "${key}"`,
  );

  await goTo(page, "Tools");
  await expect(keys(page).locator('[data-part="tool-key"]')).toHaveCount(2);
  const shown = keyRow(page, "Claude Code");
  await expect(shown).toBeVisible();
  const show = shown.getByRole("button", { name: "Show key", exact: true });
  await show.press("Enter");
  const value = keys(page).locator('[data-part="key-value"]');
  await expect(value).toHaveText(key);
  await expect(shown.getByRole("button", { name: "Hide key", exact: true })).toBeVisible();
  await expect(keys(page).locator('[data-part="key-notice"]')).toBeFocused();
  await keys(page).getByRole("button", { name: "Copy", exact: true }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(key);
  await keys(page).getByRole("button", { name: "Close", exact: true }).click();
  await expect(value).toHaveCount(0);
  await expect(show).toBeFocused();
  await page.goto(`${core.base}/panel/#/home`);
  await goTo(page, "Tools");
  await expect(page.locator('[data-part="key-value"]')).toHaveCount(0);
});

test("a key made by name can be renamed and deleted from its row menu; the last key cannot be deleted", async ({
  page,
}) => {
  const only = keys(page).locator('[data-part="tool-key"]');
  await expect(only).toHaveCount(1);
  await openKeyMenu(only);
  await expect(only.getByRole("menuitem", { name: "Delete", exact: true })).toBeDisabled();
  await page.keyboard.press("Escape");
  await expect(only.getByRole("menu")).toHaveCount(0);
  await expect(only).toContainText("Add another key before deleting this one.");
  await keys(page).getByRole("button", { name: "New key", exact: true }).click();
  await keys(page).getByLabel("Name", { exact: true }).fill("Script on my laptop");
  await keys(page).getByRole("button", { name: "Make key", exact: true }).click();
  const made = keyRow(page, "Script on my laptop");
  await expect(made).toBeVisible();
  await expect(made).toContainText("Not used this week");
  const value = (await keys(page).locator('[data-part="key-value"]').textContent()) ?? "";
  expect(
    (await fetch(`${core.base}/v1/models`, { headers: { Authorization: `Bearer ${value}` } })).status,
  ).toBe(200);
  await openKeyMenu(made);
  await made.getByRole("menuitem", { name: "Rename", exact: true }).click();
  await made.getByLabel("Name", { exact: true }).fill("Nightly job");
  await made.getByRole("button", { name: "Save", exact: true }).click();
  const renamed = keyRow(page, "Nightly job");
  await expect(renamed).toBeVisible();
  const listed = await core.mgmt<{ keys: { label?: string }[] }>("GET", "/client-keys");
  expect(listed.body.keys.map((k) => k.label)).toContain("Nightly job");
  await openKeyMenu(renamed);
  await renamed.getByRole("menuitem", { name: "Delete", exact: true }).click();
  await expect(renamed).toContainText("Nightly job stops working until it gets a new key.");
  await renamed.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(renamed).toBeVisible();
  await openKeyMenu(renamed);
  await renamed.getByRole("menuitem", { name: "Delete", exact: true }).click();
  await renamed.getByRole("button", { name: "Yes, delete", exact: true }).click();
  await expect(keys(page).locator('[data-part="tool-key"]')).toHaveCount(1);
  expect(
    (await fetch(`${core.base}/v1/models`, { headers: { Authorization: `Bearer ${value}` } })).status,
  ).toBe(401);
  await openKeyMenu(keys(page).locator('[data-part="tool-key"]'));
  await expect(
    keys(page).locator('[data-part="tool-key"]').getByRole("menuitem", { name: "Delete", exact: true }),
  ).toBeDisabled();
});

test("a refused delete of the last key shows the same line", async ({ page }) => {
  await keys(page).getByRole("button", { name: "New key", exact: true }).click();
  await keys(page).getByRole("button", { name: "Make key", exact: true }).click();
  await expect(keys(page).locator('[data-part="tool-key"]')).toHaveCount(2);
  const all = await core.mgmt<{ keys: { id: string }[] }>("GET", "/client-keys");
  const first = all.body.keys[0];
  await core.mgmt("DELETE", `/client-keys/${first?.id}`);
  const statuses: number[] = [];
  page.on("response", (r) => {
    if (r.request().method() === "DELETE" && r.url().includes("/client-keys/")) statuses.push(r.status());
  });
  const asked = page.waitForResponse(
    (r) => r.request().method() === "DELETE" && r.url().includes("/client-keys/") && r.status() !== 412,
  );
  const last = keys(page).locator('[data-part="tool-key"]').nth(1);
  await openKeyMenu(last);
  await last.getByRole("menuitem", { name: "Delete", exact: true }).click();
  await last.getByRole("button", { name: "Yes, delete", exact: true }).click();
  expect((await asked).status()).toBe(409);
  expect(statuses).toEqual([412, 409]);
  await expect(last).toContainText("Add another key before deleting this one.");
});

test("opening a key menu does not cover the next key row or the last-key note", async ({ page }) => {
  const only = keys(page).locator('[data-part="tool-key"]');
  await expect(only).toHaveCount(1);
  await openKeyMenu(only);
  const onlyMenu = only.getByRole("menu");
  const note = only.locator(".tool-key-note");
  const del = only.getByRole("menuitem", { name: "Delete", exact: true });
  await expect(del).toBeDisabled();
  const noteId = await note.getAttribute("id");
  expect(noteId).toBeTruthy();
  await expect(del).toHaveAttribute("aria-describedby", noteId as string);
  const onlyMenuBox = await onlyMenu.boundingBox();
  const noteBox = await note.boundingBox();
  expect(onlyMenuBox && noteBox).toBeTruthy();
  expect((onlyMenuBox?.y ?? 0) + (onlyMenuBox?.height ?? 0)).toBeLessThanOrEqual((noteBox?.y ?? 0) + 1);
  await page.keyboard.press("Escape");

  await keys(page).getByRole("button", { name: "New key", exact: true }).click();
  await keys(page).getByLabel("Name", { exact: true }).fill("Second key");
  await keys(page).getByRole("button", { name: "Make key", exact: true }).click();
  await expect(keys(page).locator('[data-part="tool-key"]')).toHaveCount(2);
  const first = keys(page).locator('[data-part="tool-key"]').nth(0);
  const second = keys(page).locator('[data-part="tool-key"]').nth(1);
  await openKeyMenu(first);
  const firstMenuBox = await first.getByRole("menu").boundingBox();
  const secondBox = await second.boundingBox();
  expect(firstMenuBox && secondBox).toBeTruthy();
  expect((firstMenuBox?.y ?? 0) + (firstMenuBox?.height ?? 0)).toBeLessThanOrEqual((secondBox?.y ?? 0) + 1);
});

test("key row menu supports Arrow keys, closes when focus leaves, and Cancel returns focus to the menu button", async ({
  page,
}) => {
  await keys(page).getByRole("button", { name: "New key", exact: true }).click();
  await keys(page).getByLabel("Name", { exact: true }).fill("Script");
  await keys(page).getByRole("button", { name: "Make key", exact: true }).click();
  const row = keyRow(page, "Script");
  await expect(row).toBeVisible();
  const trigger = row.locator('button[aria-haspopup="menu"]');

  await trigger.focus();
  await page.keyboard.press("Enter");
  await expect(row.getByRole("menuitem", { name: "Rename", exact: true })).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(row.getByRole("menuitem", { name: "End and accounts…", exact: true })).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(row.getByRole("menuitem", { name: "Delete", exact: true })).toBeFocused();
  await page.keyboard.press("ArrowUp");
  await expect(row.getByRole("menuitem", { name: "End and accounts…", exact: true })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(row.getByRole("menu")).toHaveCount(0);
  await expect(trigger).toBeFocused();

  await page.keyboard.press("ArrowDown");
  await expect(row.getByRole("menuitem", { name: "Rename", exact: true })).toBeFocused();
  await page.keyboard.press("Escape");
  await page.keyboard.press("ArrowUp");
  await expect(row.getByRole("menuitem", { name: "Delete", exact: true })).toBeFocused();

  await page.keyboard.press("Tab");
  await expect(row.getByRole("menu")).toHaveCount(0);

  await trigger.focus();
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(row.getByLabel("Name", { exact: true })).toBeFocused();
  await row.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(trigger).toBeFocused();

  await page.keyboard.press("ArrowUp");
  await page.keyboard.press("Enter");
  await expect(row.getByRole("button", { name: "Cancel", exact: true })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(trigger).toBeFocused();
});

test("Tools key-row CSS stays scoped to .tools and does not paint a .tool-key outside it", async ({
  page,
}) => {
  await page.evaluate(() => {
    const wrap = document.createElement("div");
    wrap.className = "tool-page";
    const span = document.createElement("span");
    span.id = "app-tool-key-probe";
    span.className = "tool-key";
    span.textContent = "Created for Claude Code";
    wrap.append(span);
    document.querySelector("main")?.append(wrap);
  });
  const probe = page.locator("#app-tool-key-probe");
  await probe.hover();
  const styles = await probe.evaluate((el) => {
    const cs = getComputedStyle(el);
    return {
      backgroundColor: cs.backgroundColor,
      borderBottomWidth: cs.borderBottomWidth,
      paddingLeft: cs.paddingLeft,
    };
  });
  expect(styles).toEqual({
    backgroundColor: "rgba(0, 0, 0, 0)",
    borderBottomWidth: "0px",
    paddingLeft: "0px",
  });
});

test("Refresh scans again", async ({ page }) => {
  const scan = page.waitForResponse(
    (r) => r.request().method() === "POST" && r.url().endsWith("/setup/scan"),
  );
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  expect((await scan).status()).toBe(200);
  await expect(row(page, "Claude Code")).toBeVisible();
});

test("manual setup and keys are reachable by keyboard without creating or revealing a key", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 640 });
  await page.getByRole("button", { name: "Manual setup" }).press("Enter");
  const manual = page.getByRole("region", { name: "Manual setup" });
  await expect(manual.getByRole("heading", { name: "Manual setup" })).toBeFocused();
  await manual.getByText("Claude", { exact: true }).click();
  await expect(manual.locator("code")).toHaveText(core.base);
  await manual.getByRole("button", { name: "Copy", exact: true }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(core.base);
  await page.getByRole("button", { name: "Manage keys" }).press("Enter");
  await expect(keys(page).getByRole("heading", { name: "Keys" })).toBeFocused();
  const add = keys(page).getByRole("button", { name: "New key" });
  await page.keyboard.press("Tab");
  await expect(add).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(keys(page).getByLabel("Name", { exact: true })).toBeFocused();
  await keys(page).getByRole("button", { name: "Cancel" }).click();
  await expect(add).toBeFocused();
  await expect(keys(page).locator('[data-part="key-value"]')).toHaveCount(0);
  await expect(keys(page).locator('[data-part="tool-key"]')).toHaveCount(1);
  await manual.getByRole("link", { name: "Setup guide" }).click();
  await expect(page.locator('[data-part="another-tool-example"]')).toHaveAttribute("data-example", "claude");
  await expect(page.getByRole("region", { name: "Address" }).locator("code")).toHaveText(core.base);
});
