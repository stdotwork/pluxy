import { createHash } from "node:crypto";
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { openAccount as open, openPanel, signIn, useCore } from "./support";

const core = useCore();
const secret = "sk-account-settings-panel";

interface Listed {
  settings_revision: string;
  id: string;
  prefix?: string;
  priority?: number;
  excluded_models?: string[];
  proxy_url?: string;
  headers?: Record<string, string>;
  settings?: Record<string, unknown>;
  spend_paid_usage?: boolean;
}

async function addAccount(id: string, method: string, input: Record<string, string>) {
  const r = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id,
    extension: "test/alpha",
    method,
    input,
  });
  expect(r.status).toBe(202);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${r.body.login.id}`)).body.login.state,
    )
    .toBe("done");
}

async function listed(id: string): Promise<Listed | undefined> {
  const r = await core.mgmt<{ accounts: Listed[] }>("GET", "/accounts");
  expect(JSON.stringify(r.body)).not.toContain(secret);
  return r.body.accounts.find((a) => a.id === id);
}

async function openAccount(page: Page, id: string) {
  await open(page, id);
  const main = page.getByRole("main");
  await main.locator('[data-part="account-more"] summary').click();
  await expect(main.locator('[data-part="account-more"]')).toHaveJSProperty("open", true);
  return main;
}

test("Edit settings sets priority and an excluded model, and asks before discarding", async ({ page }) => {
  await addAccount("settings-key", "api_key", { api_key: "account-settings-test-input" });
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, "settings-key");
  const edit = detail.getByRole("button", { name: "Edit settings", exact: true });
  await edit.click();
  const form = page.getByRole("dialog");
  await expect(form).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(form).toHaveCount(0);
  await expect(edit).toBeFocused();
  await edit.click();
  await form.getByLabel("Priority (priority)").fill("5");
  const hidden = form.getByRole("group", { name: "Excluded models (excluded_models)", exact: true });
  await hidden.getByRole("button", { name: "Add a model to hide", exact: true }).click();
  await hidden.getByLabel("Hidden model pattern", { exact: true }).fill("rate-*");
  await expect(hidden.locator("summary").filter({ hasText: "matches 1 model" })).toBeVisible();

  await form.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(form.getByText("Discard unsaved changes?")).toBeVisible();
  await form.getByRole("button", { name: "Keep editing", exact: true }).click();
  await expect(form.getByLabel("Priority (priority)")).toHaveValue("5");
  const shots = process.env.ACCOUNT_SETTINGS_SHOTS;
  if (shots) {
    mkdirSync(shots, { recursive: true });
    await page.setViewportSize({ width: 1280, height: 2000 });
    await form.screenshot({ path: join(shots, "edit-form.png"), animations: "disabled" });
    await page.setViewportSize({ width: 1280, height: 800 });
  }
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await expect(form).toHaveCount(0);

  const a = await listed("settings-key");
  expect(a?.priority).toBe(5);
  expect(a?.excluded_models).toEqual(["rate-*"]);
  const settings = detail.locator('[data-part="account-settings"]');
  await expect(settings).toContainText("rate-*");
  const models = detail.locator('[data-part="account-models"]');
  await expect(models).toContainText("fake-model");
  await expect(models).not.toContainText("rate-limited");

  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  await form.getByLabel("Priority (priority)").fill("9");
  await form.getByRole("button", { name: "Cancel", exact: true }).click();
  await form.getByRole("button", { name: "Discard changes", exact: true }).click();
  await expect(form).toHaveCount(0);
  expect((await listed("settings-key"))?.priority).toBe(5);
});

test("an older draft can keep one saved value and a separate unsaved edit after review", async ({ page }) => {
  const id = "settings-race";
  await addAccount(id, "settings", { settings: '{"paid_balance":50}' });
  expect((await core.mgmt("GET", `/accounts/${id}/quota`)).status).toBe(200);
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, id);
  await detail.getByRole("button", { name: "Edit settings" }).click();
  const form = page.getByRole("dialog");
  await form.getByLabel("Prefix (prefix)").fill("orchard");
  await form.getByLabel("Priority (priority)").fill("5");
  const paid = form.getByRole("switch", { name: /^Use paid extra usage/ });
  await paid.press("Space");
  await expect(paid).toBeChecked();

  const url = `/accounts/${id}`;
  let patches = 0;
  await page.route(
    `**/v0/management${url}`,
    async (route) => {
      if (route.request().method() === "GET") return route.abort();
      expect((await core.mgmt("PATCH", url, { priority: 9, weight: 4 })).status).toBe(200);
      await route.continue();
    },
    { times: 2 },
  );
  page.on("request", (r) => {
    if (r.method() === "PATCH" && r.url().endsWith(url)) patches++;
  });
  const first = page.waitForResponse((r) => r.url().endsWith(url) && r.request().method() === "PATCH");
  const save = form.getByRole("button", { name: "Save", exact: true });
  await save.click();
  expect((await first).status()).toBe(409);
  await expect(form.getByRole("alert")).toContainText("Select Save to try again.");
  await expect(save).toBeInViewport();
  await expect(form.getByLabel("Prefix (prefix)")).toHaveValue("orchard");
  await save.click();
  const review = form.getByRole("button", { name: "Review draft" });
  await expect(review).toBeDisabled();
  expect(patches).toBe(1);
  expect((await listed(id))?.priority).toBe(9);
  await form.getByRole("radio", { name: "Use saved 9" }).check();
  await review.click();
  await expect(form.getByLabel("Priority (priority)")).toHaveValue("9");
  await expect(form.getByLabel("Scheduling weight (weight)")).toHaveValue("4");
  await expect(form.getByLabel("Prefix (prefix)")).toHaveValue("orchard");
  await expect(paid).not.toBeChecked();
  expect((await listed(id))?.prefix).toBeUndefined();

  expect((await core.mgmt("PATCH", url, { prefix: "second" })).status).toBe(200);
  await save.click();
  await expect(review).toBeDisabled();
  await form.getByText("Show saved value").click();
  await expect(form.getByText("second", { exact: true })).toBeVisible();
  await form.getByRole("button", { name: "Back to draft" }).click();
  await expect(form.getByLabel("Prefix (prefix)")).toHaveValue("orchard");
  await save.click();
  await form.getByRole("radio", { name: "Keep mine" }).check();
  await review.click();
  await expect(form.getByLabel("Prefix (prefix)")).toHaveValue("orchard");
  const current = await listed(id);
  expect(current?.prefix).toBe("second");
  const retry = page.waitForRequest((r) => r.url().endsWith(url) && r.method() === "PATCH");
  await save.click();
  expect((await retry).postDataJSON()).toEqual({
    settings_revision: current?.settings_revision,
    prefix: "orchard",
  });
  await expect(form).toHaveCount(0);
  const result = await listed(id);
  expect(result).toMatchObject({ priority: 9, weight: 4, prefix: "orchard" });
  expect(result?.spend_paid_usage).toBeFalsy();
  expect((await core.mgmt("DELETE", url)).status).toBe(204);
});

test("the unsaved-changes question stays on while a save runs, and a failed save keeps the edit", async ({
  page,
}) => {
  await addAccount("settings-slow", "api_key", { api_key: "account-settings-test-input" });
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/v0/management/accounts/settings-slow", async (route) => {
    if (route.request().method() !== "PATCH") return route.continue();
    await held;
    await route.fulfill({ status: 500, json: { error: { code: "internal", message: "the save failed" } } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, "settings-slow");
  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  const form = page.getByRole("dialog");
  await form.getByLabel("Priority (priority)").fill("7");
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await page.evaluate(() => {
    location.hash = "#/home";
  });
  await expect(form.getByText("Discard unsaved changes?")).toBeVisible();
  await expect(page).toHaveURL(/#\/accounts\/settings-slow$/);
  release();
  await expect(form.getByText("the save failed")).toBeVisible();
  await form.getByRole("button", { name: "Keep editing", exact: true }).click();
  await expect(form.getByLabel("Priority (priority)")).toHaveValue("7");
  expect((await listed("settings-slow"))?.priority).toBeUndefined();
});

test("settings show a placeholder for a secret, and saving keeps the secret", async ({ page }) => {
  await addAccount("settings-secret", "settings", {
    settings: JSON.stringify({ base_url: "https://one.example/v1", api_key: secret }),
  });
  const before = await listed("settings-secret");
  const placeholder = before?.settings?.api_key;
  expect(placeholder).toMatch(/^pluxy-redacted-[0-9a-f]{24}$/);
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, "settings-secret");
  await expect(detail.locator('[data-part="account-settings"]')).toContainText(String(placeholder));
  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  const form = page.getByRole("dialog");
  const text = form.getByLabel("Settings (settings)");
  await expect(text).toHaveValue(new RegExp(String(placeholder)));
  await text.fill(JSON.stringify({ base_url: "https://one.example/v2", api_key: placeholder }, null, 2));
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await expect(form).toHaveCount(0);
  expect(await page.content()).not.toContain(secret);

  const after = await listed("settings-secret");
  expect(after?.settings).toEqual({ base_url: "https://one.example/v2", api_key: placeholder });
  const echoed = async () => {
    const r = await fetch(`${core.base}/v1/chat/completions`, {
      method: "POST",
      headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
      body: JSON.stringify({ model: "account-settings", messages: [{ role: "user", content: "Hi" }] }),
    });
    expect(r.status).toBe(200);
    const reply = (await r.json()) as { choices: { message: { content: string } }[] };
    return JSON.parse((reply.choices[0]?.message.content ?? "").replace(/ done$/, ""));
  };
  expect(await echoed()).toEqual({ base_url: "https://one.example/v2", api_key: secret });

  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  await text.fill(JSON.stringify({ base_url: "https://two.example/v1", api_key: placeholder }, null, 2));
  const key = form.getByLabel("API key, again (api_key)");
  await expect(key).toBeVisible();
  const save = form.getByRole("button", { name: "Save", exact: true });
  await save.click();
  await expect(form.getByRole("alert")).toContainText("Enter the account's API key again");
  await key.fill("account-settings-new-key");
  await save.click();
  await expect(form.getByRole("alert")).toContainText("do not go with it");
  await expect(form.getByRole("alert")).not.toContainText(secret);
  expect((await listed("settings-secret"))?.settings).toEqual({
    base_url: "https://one.example/v2",
    api_key: placeholder,
  });
  expect(await echoed()).toEqual({ base_url: "https://one.example/v2", api_key: secret });

  await text.fill(JSON.stringify({ base_url: "https://two.example/v1", api_key: secret }, null, 2));
  await save.click();
  await expect(form).toHaveCount(0);
  expect(await page.content()).not.toContain(secret);
  expect(await echoed()).toEqual({ base_url: "https://two.example/v1", api_key: secret });
});

test("the Codex WebSockets switch refuses to round an edited number", async ({ page }) => {
  const id = "settings-codex";
  await addAccount(id, "api_key", { api_key: id });
  await page.route("**/v0/management/accounts", async (route) => {
    const { body } = await core.mgmt<{ accounts: Listed[] }>("GET", "/accounts");
    const accounts = body.accounts.map((a) => (a.id === id ? { ...a, extension: "pluxy/codex" } : a));
    await route.fulfill({ json: { accounts } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, id);
  await detail.getByRole("button", { name: "Edit settings" }).click();
  const form = page.getByRole("dialog");
  const text = form.getByLabel("Settings (settings)");
  const toggle = form.getByRole("switch", { name: /^WebSockets/ });
  const raw = '{"n":9007199254740993}';
  await text.fill(raw);
  await toggle.press("Space");
  await expect(text).toHaveValue(raw);
  await expect(toggle).toBeChecked();
  await expect(form.getByRole("alert")).toContainText("cannot edit accurately");
  await text.fill('{"n":12}');
  await toggle.press("Space");
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await expect(form).toHaveCount(0);
  expect((await listed(id))?.settings).toEqual({ n: 12, websockets: false });
  expect((await core.mgmt("DELETE", `/accounts/${id}`)).status).toBe(204);
});

test("an account reporting paid credits only spends them by explicit choice", async ({ page }) => {
  const id = "settings-paid";
  await addAccount(id, "settings", { settings: '{"paid_balance":50}' });
  expect((await core.mgmt("GET", `/accounts/${id}/quota`)).status).toBe(200);
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, id);
  const form = page.getByRole("dialog");
  const toggle = form.getByRole("switch", { name: /^Use paid extra usage/ });
  for (const on of [true, false]) {
    await detail.getByRole("button", { name: "Edit settings" }).click();
    await expect(toggle).toBeChecked({ checked: !on });
    await toggle.press("Space");
    await form.getByRole("button", { name: "Save", exact: true }).click();
    await expect(form).toHaveCount(0);
    const account = await listed(id);
    expect(account && (account.spend_paid_usage ?? false)).toBe(on);
  }
  expect((await core.mgmt("DELETE", `/accounts/${id}`)).status).toBe(204);
});

test("a config account's settings are edited on its page and saved into the settings file", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, "alpha-1");
  const settings = detail.locator('[data-part="account-settings"]');
  await expect(settings).toContainText("alpha-model");
  await expect(
    detail.getByText(
      "Changes here are saved into pluxy's settings file. Its ID and key can only be changed in that file.",
    ),
  ).toBeVisible();
  await expect(detail.getByRole("link", { name: "Open the settings file" })).toBeVisible();
  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  const form = page.getByRole("dialog");
  await form.getByLabel("Prefix (prefix)").fill("filed");
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await expect(form).toHaveCount(0);
  await expect(settings).toContainText("filed");
  expect((await listed("alpha-1"))?.prefix).toBe("filed");
});

test("Proxy URL shows without its password, and saving another field keeps the password", async ({
  page,
}) => {
  const password = "proxy-pass-7731";
  const full = `socks5://proxy-user:${password}@proxy.example:1080`;
  const digest = (url: string) => createHash("sha256").update(url).digest("hex");
  await addAccount("settings-proxy", "api_key", { api_key: "account-settings-test-input" });
  expect(
    (await core.mgmt("PATCH", "/accounts/settings-proxy", { models: [{ name: "account-proxy" }] })).status,
  ).toBe(200);
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, "settings-proxy");
  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  const form = page.getByRole("dialog");
  const proxy = form.getByLabel("Proxy URL (proxy_url)");
  await expect(proxy).toHaveValue("");

  const key = form.getByLabel("API key, again (api_key)");
  await expect(key).toHaveCount(0);
  await proxy.fill("ftp://proxy.example:21");
  await expect(key).toBeVisible();
  await key.fill("account-settings-new-key");
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await expect(form.getByRole("alert")).toContainText("proxy_url: value");
  await expect(form.getByRole("alert")).toContainText("must use http://, https://, socks5:// or socks5h://");
  await expect(form).toBeVisible();
  expect((await listed("settings-proxy"))?.proxy_url).toBeUndefined();

  await proxy.fill(full);
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await expect(form).toHaveCount(0);

  const shown = async () => {
    const r = await core.mgmt<{ accounts: Listed[] }>("GET", "/accounts");
    expect(JSON.stringify(r.body)).not.toContain(password);
    return r.body.accounts.find((a) => a.id === "settings-proxy")?.proxy_url;
  };
  expect(await shown()).toBe("socks5://redacted@proxy.example:1080");
  await expect(detail.locator('[data-part="account-settings"]')).toContainText(
    "socks5://redacted@proxy.example:1080",
  );
  const asked = async () => {
    const r = await fetch(`${core.base}/v1/chat/completions`, {
      method: "POST",
      headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
      body: JSON.stringify({ model: "account-proxy", messages: [{ role: "user", content: "Hi" }] }),
    });
    expect(r.status).toBe(200);
    const reply = (await r.json()) as { choices: { message: { content: string } }[] };
    return (reply.choices[0]?.message.content ?? "").replace(/ done$/, "");
  };
  expect(await asked()).toBe(digest(full));

  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  await expect(proxy).toHaveValue("socks5://redacted@proxy.example:1080");
  const shots = process.env.ACCOUNT_SETTINGS_SHOTS;
  if (shots) {
    mkdirSync(shots, { recursive: true });
    await page.setViewportSize({ width: 1280, height: 2000 });
    await form.screenshot({ path: join(shots, "edit-form-proxy.png"), animations: "disabled" });
    await page.setViewportSize({ width: 1280, height: 800 });
  }
  await form.getByLabel("Priority (priority)").fill("3");
  const patch = page.waitForRequest(
    (r) => r.method() === "PATCH" && r.url().endsWith("/accounts/settings-proxy"),
  );
  await form.getByRole("button", { name: "Save", exact: true }).click();
  expect((await patch).postDataJSON()).toEqual({ settings_revision: expect.any(String), priority: 3 });
  await expect(form).toHaveCount(0);
  expect(await shown()).toBe("socks5://redacted@proxy.example:1080");
  expect(await asked()).toBe(digest(full));

  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  await proxy.fill("");
  await form.getByLabel("API key, again (api_key)").fill("account-settings-new-key");
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await expect(form).toHaveCount(0);
  expect(await shown()).toBeUndefined();
  expect(await asked()).toBe("none");
});

test("Custom Headers show secrets as placeholders, and saving another header keeps the secret", async ({
  page,
}) => {
  const token = "headers-secret-e2e-5519";
  const authorization = `Bearer ${token}`;
  const digest = (v: string) => createHash("sha256").update(v).digest("hex");
  await addAccount("settings-headers", "api_key", { api_key: "account-settings-test-input" });
  expect(
    (
      await core.mgmt("PATCH", "/accounts/settings-headers", {
        models: [{ name: "account-headers" }],
        priority: 10,
      })
    ).status,
  ).toBe(200);
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, "settings-headers");
  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  const form = page.getByRole("dialog");
  const save = form.getByRole("button", { name: "Save", exact: true });
  const headers = form.getByLabel("Custom headers (headers)");
  await expect(headers).toHaveValue("");

  let sent = 0;
  page.on("request", (r) => {
    if (r.method() === "PATCH" && r.url().endsWith("/accounts/settings-headers")) sent++;
  });
  await headers.fill("{");
  await save.click();
  await expect(form.getByRole("alert")).toHaveText("Custom headers must be valid JSON.");
  await headers.fill('{"X-Title": 1}');
  await save.click();
  await expect(form.getByRole("alert")).toHaveText("Each custom header value must be a string.");
  expect(sent).toBe(0);

  await headers.fill('{"Bad Name": "x"}');
  await save.click();
  await expect(form.getByRole("alert")).toContainText(
    'headers: value: "Bad Name" is not a valid header name',
  );
  await expect(form).toBeVisible();
  await headers.fill('{"Authorization": "pluxy-redacted-000000000000000000000000"}');
  await save.click();
  await expect(form.getByRole("alert")).toContainText("stands for none of the account's header values now");
  expect((await listed("settings-headers"))?.headers).toBeUndefined();

  await headers.fill(JSON.stringify({ Authorization: authorization, "X-Title": "pluxy one" }, null, 2));
  await save.click();
  await expect(form).toHaveCount(0);

  const shown = async () => (await listed("settings-headers"))?.headers;
  const asked = async () => {
    const r = await fetch(`${core.base}/v1/chat/completions`, {
      method: "POST",
      headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
      body: JSON.stringify({ model: "account-headers", messages: [{ role: "user", content: "Hi" }] }),
    });
    expect(r.status).toBe(200);
    const reply = (await r.json()) as { choices: { message: { content: string } }[] };
    return (reply.choices[0]?.message.content ?? "").replace(/ done$/, "");
  };
  const first = await shown();
  const placeholder = first?.Authorization ?? "";
  expect(placeholder).toMatch(/^pluxy-redacted-[0-9a-f]{24}$/);
  expect(first).toEqual({ Authorization: placeholder, "X-Title": "pluxy one" });
  await expect(detail.locator('[data-part="account-settings"]')).toContainText(
    `Authorization: ${placeholder}`,
  );
  expect(JSON.stringify((await core.mgmt("GET", "/accounts")).body)).not.toContain(token);
  expect(await asked()).toBe(`Authorization=${digest(authorization)},X-Title=${digest("pluxy one")}`);

  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  await expect(headers).toHaveValue(new RegExp(placeholder));
  expect(await page.content()).not.toContain(token);
  expect(JSON.parse(await headers.inputValue())).toEqual({
    Authorization: placeholder,
    "X-Title": "pluxy one",
  });
  const shots = process.env.ACCOUNT_SETTINGS_SHOTS;
  if (shots) {
    mkdirSync(shots, { recursive: true });
    await page.setViewportSize({ width: 1280, height: 2000 });
    await form.screenshot({ path: join(shots, "edit-form-headers.png"), animations: "disabled" });
    await page.setViewportSize({ width: 1280, height: 800 });
  }
  await headers.fill(JSON.stringify({ Authorization: placeholder, "X-Title": "pluxy two" }, null, 2));
  const patch = page.waitForRequest(
    (r) => r.method() === "PATCH" && r.url().endsWith("/accounts/settings-headers"),
  );
  await save.click();
  expect((await patch).postDataJSON()).toEqual({
    settings_revision: expect.any(String),
    headers: { Authorization: placeholder, "X-Title": "pluxy two" },
  });
  await expect(form).toHaveCount(0);
  expect(await shown()).toEqual({ Authorization: placeholder, "X-Title": "pluxy two" });
  expect(await asked()).toBe(`Authorization=${digest(authorization)},X-Title=${digest("pluxy two")}`);

  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  await form.getByLabel("Priority (priority)").fill("3");
  const other = page.waitForRequest(
    (r) => r.method() === "PATCH" && r.url().endsWith("/accounts/settings-headers"),
  );
  await save.click();
  expect((await other).postDataJSON()).toEqual({ settings_revision: expect.any(String), priority: 3 });
  await expect(form).toHaveCount(0);
  expect(await asked()).toBe(`Authorization=${digest(authorization)},X-Title=${digest("pluxy two")}`);

  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  await headers.fill(JSON.stringify({ Authorization: "Bearer headers-secret-e2e-new" }, null, 2));
  await save.click();
  await expect(form).toHaveCount(0);
  expect(Object.keys((await shown()) ?? {})).toEqual(["Authorization"]);
  expect(await asked()).toBe(`Authorization=${digest("Bearer headers-secret-e2e-new")}`);

  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  await headers.fill("");
  await save.click();
  await expect(form).toHaveCount(0);
  expect(await shown()).toBeUndefined();
  expect(await asked()).toBe("none");
});
