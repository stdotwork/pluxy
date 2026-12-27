import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, type Route, test } from "@playwright/test";
import type { ConfigHistoryEntry } from "../kit/api/config";
import type { LocalDetail, NetworkStatus } from "../kit/api/network";
import type { CoreSettings } from "../kit/api/settings";
import { measureContrast } from "./contrast";
import {
  chooseSettingsSection,
  freePort,
  goTo,
  goToId,
  openAdvanced,
  openFold,
  openPanel,
  pageTitle,
  signIn,
  useCore,
} from "./support";

const core = useCore();
test.use({ trace: "off", screenshot: "off", video: "off" });

const THEMES = ["", "pluxy/terminal", "pluxy/paper"] as const;
const APPEARANCES = ["light", "dark"] as const;
const SIZES = [
  { width: 1100, height: 760 },
  { width: 640, height: 480 },
] as const;
const SHOTS = process.env.PANEL_SHOTS_DIR;

const settings = async () => (await core.mgmt<CoreSettings>("GET", "/settings")).body;
const editor = (page: Page) => page.getByRole("textbox", { name: "Settings file", exact: true });
const row = (page: Page, name: string) =>
  page.locator('[data-part="setting-row"]').filter({
    has: page.locator(".setting-name", { hasText: new RegExp(`^${name.replace(/[()]/g, "\\$&")}$`) }),
  });
const leaveQuestion = (page: Page) =>
  page.getByRole("dialog", { name: "You have edits that are not saved. Leave and lose them?", exact: true });

function patches(page: Page, versions: unknown[] = []) {
  const sent: unknown[] = [];
  page.on("request", (r) => {
    if (r.method() !== "PATCH" || !new URL(r.url()).pathname.endsWith("/v0/management/settings")) return;
    const { base_hash, ...change } = r.postDataJSON();
    versions.push(base_hash);
    sent.push(change);
  });
  return sent;
}

const storedProxy = async () =>
  (await core.mgmt<{ content: string }>("GET", "/config")).body.content.match(
    /"proxy_url":\s*"([^"]*)"/,
  )?.[1];

async function prettyFile() {
  const current = await core.mgmt<{ hash: string; content: string }>("GET", "/config");
  const put = await core.mgmt("PUT", "/config", {
    base_hash: current.body.hash,
    content: `${JSON.stringify(JSON.parse(current.body.content), null, 2)}\n`,
  });
  expect(put.status).toBe(200);
}

const listening = () =>
  settings().then(
    (s) => s.listen,
    () => "switching",
  );

async function listenInFile(listen: string) {
  const current = await core.mgmt<{ hash: string; content: string }>("GET", "/config");
  const put = await core.mgmt("PUT", "/config", {
    base_hash: current.body.hash,
    content: `${JSON.stringify({ ...JSON.parse(current.body.content), listen }, null, 2)}\n`,
  });
  expect(put.status).toBe(200);
}

const unparsed = (route: Route) =>
  route.request().method() === "GET"
    ? route.fulfill({
        status: 422,
        contentType: "application/json",
        body: JSON.stringify({
          error: {
            code: "invalid_config",
            message:
              "the config file does not parse, so it cannot be shown with its secrets hidden: line 3: unexpected }",
          },
        }),
      })
    : route.continue();

test("a Logging switch saves the moment it changes and is still on after a reload", async ({ page }) => {
  await core.mgmt("PATCH", "/settings", { logs: { request_log: false } });
  const versions: unknown[] = [];
  const sent = patches(page, versions);
  await openPanel(page, core, "/panel/#/settings/logging");
  await signIn(page, core);
  const logEvery = page.getByRole("switch", { name: "Log every request", exact: true });
  await openAdvanced(page, "Logs");
  await expect(logEvery).not.toBeChecked();
  await logEvery.check();
  await expect.poll(async () => (await settings()).logs.request_log).toBe(true);
  expect(sent).toEqual([{ logs: { request_log: true } }]);
  expect(versions).toEqual([expect.stringMatching(/^sha256:[0-9a-f]{64}$/)]);
  await expect(row(page, "Log every request")).not.toContainText("Saving…");
  await page.reload();
  await openAdvanced(page, "Logs");
  await expect(logEvery).toBeChecked();
  await logEvery.uncheck();
  await expect.poll(async () => (await settings()).logs.request_log).toBe(false);
  await expect(page.getByRole("button", { name: "Save changes" })).toHaveCount(0);
});

test("config history requires a fresh review after another save", async ({ page }) => {
  const save = async (files: number) => {
    const r = await core.mgmt("PATCH", "/settings", { logs: { error_logs_max_files: files } });
    expect(r.status).toBe(200);
  };
  await save(11);
  const history = await core.mgmt<{ entries: ConfigHistoryEntry[] }>("GET", "/config/history");
  const id = history.body.entries.find((e) => e.kind === "config" && e.current)?.id;
  expect(id).toBeDefined();
  await save(12);
  await openPanel(page, core, "/panel/#/settings/config-file");
  await signIn(page, core);
  const review = page
    .locator('[data-part="history-row"]')
    .filter({ has: page.locator(".config-history-title", { hasText: new RegExp(`^Revision ${id} `) }) })
    .getByRole("button", { name: "Review" });
  const preview = page.getByRole("dialog", { name: `Restore revision ${id},` });
  const restore = preview.getByRole("button", { name: "Restore" });
  await review.click();
  await expect(preview).toContainText(/"error_logs_max_files":\s*12/);
  await expect(preview.locator('[data-part="diff-line"][data-change="add"]').first()).toBeInViewport();
  await save(13);
  await restore.click();
  await expect(preview).toBeHidden();
  expect((await settings()).logs.error_logs_max_files).toBe(13);
  await expect(page.getByRole("alert")).toContainText("Review the changes again before restoring.");

  await review.click();
  await expect(preview).toContainText(/"error_logs_max_files":\s*13/);
  expect((await settings()).logs.error_logs_max_files).toBe(13);
  await restore.click();
  await expect(page.getByText("Restored.", { exact: true })).toBeVisible();
  expect((await settings()).logs.error_logs_max_files).toBe(11);
});

test("the settings file: edit, check, review and save; a save over a newer file keeps the edits", async ({
  page,
}) => {
  await core.mgmt("PATCH", "/settings", { logs: { error_logs_max_files: 10 } });
  await prettyFile();
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Config file");
  await expect(page).toHaveURL(/#\/settings\/config-file$/);
  await expect(editor(page)).not.toHaveValue("");
  await expect(page.getByRole("button", { name: "Review and save", exact: true })).toHaveCount(0);
  const before = await editor(page).inputValue();
  const oldLine = before.split("\n").find((line) => /"error_logs_max_files": 10/.test(line)) ?? "";
  expect(oldLine).not.toBe("");
  const newLine = oldLine.replace("10", "12");
  const edited = before.replace(oldLine, newLine);
  await editor(page).fill(edited);
  await page.getByRole("button", { name: "Check for mistakes", exact: true }).click();
  await expect(page.getByText("No mistakes found.")).toBeVisible();
  await page.getByRole("button", { name: "Review and save", exact: true }).click();
  const review = page.getByRole("dialog", { name: "Review changes" });
  await expect(review).toBeVisible();
  await expect(review).toContainText("Removed");
  await expect(review).toContainText("Added");
  await expect(page.locator('[data-part="diff-line"][data-change="remove"]')).toHaveText([`− ${oldLine}\n`]);
  await expect(page.locator('[data-part="diff-line"][data-change="add"]')).toHaveText([`+ ${newLine}\n`]);
  const revision = (await core.mgmt<{ active: { revision: number } }>("GET", "/status")).body.active.revision;
  await review.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved.", { exact: true })).toBeVisible();
  expect((await core.mgmt<{ active: { revision: number } }>("GET", "/status")).body.active.revision).toBe(
    revision + 1,
  );
  await goTo(page, "Logging");
  await openAdvanced(page, "Logs");
  await expect(page.getByRole("spinbutton", { name: "Failed requests to keep", exact: true })).toHaveValue(
    "12",
  );
  await goTo(page, "Config file");
  await expect(editor(page)).toHaveValue(edited);

  const draft = edited.replace(newLine, newLine.replace("12", "13"));
  await editor(page).fill(draft);
  await page.getByRole("button", { name: "Review and save", exact: true }).click();
  const current = await core.mgmt<{ hash: string; content: string }>("GET", "/config");
  const put = await core.mgmt("PUT", "/config", {
    base_hash: current.body.hash,
    content: current.body.content.replace(newLine, newLine.replace("12", "14")),
  });
  expect(put.status).toBe(200);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("alert")).toContainText(
    "The file changed while you were editing. Copy your edits, press Refresh, and make them again.",
  );
  await expect(editor(page)).toHaveValue(draft);
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  const refresh = page.getByRole("dialog", { name: "Discard your edits and refresh the file?", exact: true });
  await refresh.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(editor(page)).toHaveValue(draft);
  await page.getByRole("button", { name: "Discard edits", exact: true }).click();
  await expect(editor(page)).toHaveValue(edited);
});

test("an invalid file reported during typing protects the draft through navigation and retry", async ({
  page,
}) => {
  await openPanel(page, core, "/panel/#/settings/config-file");
  await signIn(page, core);
  const field = editor(page);
  await expect(field).not.toHaveValue("");
  const draft = `${await field.inputValue()} `;
  const held = Promise.withResolvers<void>();
  const path = "**/v0/management/config";
  await page.route(path, async (route) => {
    await held.promise;
    await unparsed(route);
  });
  const read = page.waitForRequest(path);
  const refresh = page.getByRole("button", { name: "Refresh", exact: true });
  await refresh.press("Enter");
  await read;
  await field.press("Control+End");
  await field.press("Space");
  await expect(field).toHaveValue(draft);
  held.resolve();
  const retry = page.getByRole("button", { name: "Try again", exact: true });
  await expect(retry).toBeVisible();
  await page.evaluate(() => {
    location.hash = "#/settings/themes";
  });
  await expect(leaveQuestion(page)).toBeVisible();
  await page.getByRole("button", { name: "Stay", exact: true }).press("Enter");
  await expect(field).toHaveValue(draft);
  const save = page.getByRole("button", { name: "Review and save" });
  await expect(save).toBeDisabled();
  await page.unroute(path);
  await retry.press("Enter");
  await expect(retry).toBeHidden();
  await expect(field).toHaveValue(draft);
  await expect(save).toBeEnabled();

  await refresh.press("Enter");
  await page.keyboard.press("Escape");
  await expect(refresh).toBeFocused();
  await expect(leaveQuestion(page)).toHaveCount(0);
  await expect(field).toHaveValue(draft);
});

test("Find in file keeps literal matches aligned after a dotted capital I", async ({ page }) => {
  await openPanel(page, core, "/panel/#/settings/config-file");
  await signIn(page, core);
  await expect(editor(page)).not.toHaveValue("");
  await editor(page).fill('{"city":"İzmir","a.b":"axb","again":"A.B"}');
  const find = page.getByRole("searchbox", { name: "Find in file" });
  await find.fill("a.b");
  for (const [key, text] of [
    ["Enter", "a.b"],
    ["Enter", "A.B"],
    ["Shift+Enter", "a.b"],
  ] as const) {
    await find.press(key);
    await expect(page.locator('[data-mark="current"]')).toHaveText(text);
    expect(
      await editor(page).evaluate((e: HTMLTextAreaElement) =>
        e.value.slice(e.selectionStart, e.selectionEnd),
      ),
    ).toBe(text);
  }
});

test("leaving with edits in the file asks on a link, Back, a typed address and another section", async ({
  page,
}) => {
  await openPanel(page, core, "/panel/#/home");
  await signIn(page, core);
  await goTo(page, "Config file");
  await goTo(page, "Logging");
  await goTo(page, "Config file");
  await expect(leaveQuestion(page)).toHaveCount(0);
  await expect(editor(page)).not.toHaveValue("");
  const original = await editor(page).inputValue();
  await editor(page).fill(`${original} `);

  await chooseSettingsSection(page, "Appearance");
  await expect(leaveQuestion(page)).toBeVisible();
  await page.getByRole("button", { name: "Stay", exact: true }).click();
  await expect(editor(page)).toHaveValue(`${original} `);

  await page.goBack();
  await expect(leaveQuestion(page)).toBeVisible();
  await expect(page).toHaveURL(/#\/settings\/config-file$/);
  await page.getByRole("button", { name: "Stay", exact: true }).click();

  await chooseSettingsSection(page, "History & logs");
  await expect(leaveQuestion(page)).toBeVisible();
  await page.getByRole("button", { name: "Stay", exact: true }).click();
  await expect(pageTitle(page)).toHaveText("Config file");
  await expect(editor(page)).toHaveValue(`${original} `);

  await page.evaluate(() => {
    location.hash = "#/settings/themes";
  });
  await expect(leaveQuestion(page)).toBeVisible();
  await page.getByRole("button", { name: "Leave", exact: true }).click();
  await expect(pageTitle(page)).toHaveText("Appearance");
  await expect(page).toHaveURL(/#\/settings\/themes$/);
});

test("the outbound proxy saves on Enter, keeps its password while its address stays, refuses a new address without one, and clears", async ({
  page,
}) => {
  await core.mgmt("PATCH", "/settings", { logs: { error_logs_max_files: 10 } });
  await prettyFile();
  expect((await settings()).proxy_url).toBe("");
  const sent = patches(page);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Network");
  await openFold(page, "Proxies and web apps");
  const proxy = page.getByRole("textbox", { name: "Outbound proxy", exact: true });
  await expect(proxy).toHaveValue("");
  await expect(proxy).toHaveAttribute("placeholder", "socks5://user:pass@host:1080");

  await proxy.fill("socks5://alice:s3cretpass@127.0.0.1:1080/");
  await proxy.press("Enter");
  await expect(proxy).toHaveValue("socks5://127.0.0.1:1080");
  await expect(row(page, "Outbound proxy")).toContainText("Saved with a password.");
  expect(sent).toEqual([{ proxy_url: "socks5://alice:s3cretpass@127.0.0.1:1080/" }]);
  const held = await storedProxy();
  expect(held).toMatch(/^pluxy-redacted-/);

  await proxy.press("Enter");
  await proxy.blur();
  await goTo(page, "Logging");
  const usage = page.getByRole("switch", { name: "Keep a record of requests", exact: true });
  const usageOn = await usage.isChecked();
  await usage.setChecked(!usageOn);
  await expect.poll(async () => (await settings()).usage.enabled).toBe(!usageOn);
  expect(sent).toEqual([
    { proxy_url: "socks5://alice:s3cretpass@127.0.0.1:1080/" },
    { usage: { enabled: !usageOn } },
  ]);
  expect(await storedProxy()).toBe(held);
  await usage.setChecked(usageOn);
  await expect.poll(async () => (await settings()).usage.enabled).toBe(usageOn);

  await goTo(page, "Config file");
  const text = await editor(page).inputValue();
  expect(text).toContain(held);
  await editor(page).fill(text.replace(/("error_logs_max_files":\s*)\d+/, "$17"));
  await page.getByRole("button", { name: "Review and save", exact: true }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved.", { exact: true })).toBeVisible();
  expect(await storedProxy()).toBe(held);
  await goTo(page, "Network");

  const sentBefore = sent.length;
  await proxy.fill("socks5://127.0.0.2:1080");
  await proxy.press("Enter");
  await expect(row(page, "Outbound proxy").getByRole("alert")).toContainText(
    "The saved password belongs to the old address.",
  );
  await expect(proxy).toHaveValue("socks5://127.0.0.2:1080");
  await proxy.fill("socks5://redacted@127.0.0.2:1080");
  await proxy.press("Enter");
  expect(sent.length).toBe(sentBefore);
  expect(await storedProxy()).toBe(held);
  expect((await settings()).proxy_url).toBe("socks5://redacted@127.0.0.1:1080");
  await proxy.fill("socks5://127.0.0.1:1080");
  await proxy.blur();
  expect(sent.length).toBe(sentBefore);

  await proxy.fill("ftp://erin:pw3pw3pw3@proxy.example:21");
  await proxy.press("Enter");
  await expect(row(page, "Outbound proxy").getByRole("alert")).toContainText(
    "must use http://, https://, socks5:// or socks5h://",
  );
  expect(sent.length).toBe(sentBefore + 1);
  await expect(proxy).toHaveValue("ftp://erin:pw3pw3pw3@proxy.example:21");
  expect(await storedProxy()).toBe(held);

  await page.route("**/v0/management/settings", (route) =>
    route.request().method() === "PATCH" ? route.abort("failed") : route.continue(),
  );
  await proxy.fill("socks5://dave:pw2pw2pw2@127.0.0.3:1080");
  await proxy.press("Enter");
  await expect(row(page, "Outbound proxy").getByRole("alert")).toContainText(
    "pluxy did not answer, so this may or may not be saved.",
  );
  await expect(proxy).toHaveValue("socks5://dave:pw2pw2pw2@127.0.0.3:1080");
  await page.unroute("**/v0/management/settings");
  expect(await storedProxy()).toBe(held);

  await proxy.fill("");
  await proxy.blur();
  await expect.poll(async () => (await settings()).proxy_url).toBe("");
  expect(sent.at(-1)).toEqual({ proxy_url: "" });
  expect(await storedProxy()).toBeUndefined();
});

test("leaving a field before its Enter save is answered does not save it again", async ({ page }) => {
  await core.mgmt("PATCH", "/settings", { proxy_url: "" });
  const sent = patches(page);
  let answered = 0;
  await page.route("**/v0/management/settings", async (route) => {
    if (route.request().method() !== "PATCH") return route.continue();
    await new Promise((resolve) => setTimeout(resolve, 500));
    await route.continue();
    answered++;
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Network");
  await openFold(page, "Proxies and web apps");
  const proxy = page.getByRole("textbox", { name: "Outbound proxy", exact: true });
  await proxy.fill("socks5://alice:s3cretpass@127.0.0.1:1080/");
  await proxy.press("Enter");
  await proxy.blur();
  await expect(proxy).toHaveValue("socks5://127.0.0.1:1080");
  await expect.poll(() => answered).toBe(sent.length);
  expect(sent).toEqual([{ proxy_url: "socks5://alice:s3cretpass@127.0.0.1:1080/" }]);
  await page.unroute("**/v0/management/settings");
  await core.mgmt("PATCH", "/settings", { proxy_url: "" });
});

test("a settings file that does not parse turns every setting off, says so in every section, and Try again reads it again", async ({
  page,
}) => {
  await page.route("**/v0/management/config", unparsed);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Network");
  const message = page.getByText(
    "pluxy's settings file has a mistake, so it cannot be shown or changed here: line 3: unexpected }. pluxy keeps working with the settings it read before.",
  );
  await expect(message).toBeVisible();
  await expect(page.getByText("Fix the settings file first.", { exact: true })).toHaveCount(7);
  await goTo(page, "Logging");
  await openAdvanced(page, "Logs");
  await expect(page.getByRole("switch", { name: "Log every request", exact: true })).toBeDisabled();
  await goTo(page, "Access");
  await expect(page.getByRole("button", { name: "Replace key", exact: true })).toBeDisabled();
  await goTo(page, "Config file");
  await expect(message).toBeVisible();
  await expect(editor(page)).toHaveCount(0);
  await page.unroute("**/v0/management/config");
  await page.getByRole("button", { name: "Try again", exact: true }).click();
  await expect(editor(page)).not.toHaveValue("");
  await expect(message).toHaveCount(0);
  await goTo(page, "Logging");
  await openAdvanced(page, "Logs");
  await expect(page.getByRole("switch", { name: "Log every request", exact: true })).toBeEnabled();
});

test("a newer settings file that pluxy refused is said on the page", async ({ page }) => {
  await page.route("**/v0/management/status", async (route) => {
    if (route.request().headers().authorization === undefined) return route.fallback();
    const response = await route.fetch();
    const status = await response.json();
    status.desired = { ...status.active, revision: status.active.revision + 1, error: "listen: port in use" };
    await route.fulfill({ response, json: status });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Network");
  await expect(
    page.getByText(
      "pluxy is not using the latest version of its settings file: listen: port in use. It keeps working with the version before.",
    ),
  ).toBeVisible();
});

test("a typed Settings file address with an account scrolls a long file to the account", async ({ page }) => {
  await prettyFile();
  await openPanel(page, core, "/panel/#/settings/config-file?account=alpha-2");
  await signIn(page, core);
  await expect(editor(page)).not.toHaveValue("");
  const view = () =>
    editor(page).evaluate((e: HTMLTextAreaElement) => {
      const lineHeight = Number.parseFloat(getComputedStyle(e).lineHeight);
      const row = e.value.slice(0, e.selectionStart).split("\n").length - 1;
      return {
        text: e.value.slice(e.selectionStart, e.selectionEnd),
        row,
        shown: row * lineHeight >= e.scrollTop && (row + 1) * lineHeight <= e.scrollTop + e.clientHeight,
        scrolled: e.scrollTop > 0,
      };
    });
  await expect.poll(view).toMatchObject({ text: "alpha-2", shown: true, scrolled: true });
  expect((await view()).row).toBeGreaterThan(20);
});

test.describe("Replace key", () => {
  for (const remember of [false, true]) {
    test(`asks first, then shows the new key once and keeps the panel signed in (${remember ? "remembered" : "this tab"})`, async ({
      page,
      context,
    }) => {
      await context.grantPermissions(["clipboard-read", "clipboard-write"]);
      await openPanel(page, core);
      if (remember) await page.getByLabel("Remember on this device").check();
      await signIn(page, core);
      await goTo(page, "Access");
      let calls = 0;
      page.on("request", (r) => {
        if (r.url().endsWith("/management-key/rotate")) calls++;
      });
      const keys = page.getByRole("region", { name: "Signing in", exact: true });
      await keys.getByRole("button", { name: "Replace key", exact: true }).click();
      await expect(keys.getByRole("button", { name: "Yes, replace key", exact: true })).toBeVisible();
      await keys.getByRole("button", { name: "Cancel", exact: true }).click();
      expect(calls).toBe(0);
      await keys.getByRole("button", { name: "Replace key", exact: true }).click();
      await keys.getByRole("button", { name: "Yes, replace key", exact: true }).click();
      const notice = keys.locator('[data-part="key-notice"]');
      await expect(notice).toBeVisible();
      await expect(notice).toContainText("New management key");
      await expect(notice).toContainText("This browser already uses it. Copy it now: it is not shown again.");
      await expect(notice).toBeFocused();
      const oldKey = core.key;
      const newKey = (await notice.locator('[data-part="key-value"]').textContent()) ?? "";
      expect(newKey.length > 16 && newKey !== oldKey).toBe(true);
      core.key = newKey;
      expect(calls).toBe(1);
      expect(
        await page.evaluate(
          ({ secret, remembered }) => {
            const kept = remembered ? localStorage : sessionStorage;
            const other = remembered ? sessionStorage : localStorage;
            return (
              kept.getItem("pluxy.session")?.startsWith("pxs_") &&
              kept.getItem("pluxy.session") !== secret &&
              other.getItem("pluxy.session") === null
            );
          },
          { secret: newKey, remembered: remember },
        ),
      ).toBe(true);
      const old = await fetch(`${core.base}/v0/management/status`, {
        headers: { Authorization: `Bearer ${oldKey}` },
      });
      expect(old.status).toBe(401);
      await notice.getByRole("button", { name: "Copy", exact: true }).click();
      expect((await page.evaluate(() => navigator.clipboard.readText())) === newKey).toBe(true);
      await goTo(page, "Config file");
      await goTo(page, "Access");
      await expect(page.locator('[data-part="key-value"]')).toHaveCount(0);
      await goToId(page, "home");
      await page.reload();
      await expect(pageTitle(page)).toHaveText("Overview");
    });
  }

  test("a reply that comes after leaving the section is shown on coming back", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Access");
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    let received!: () => void;
    const responseReady = new Promise<void>((resolve) => {
      received = resolve;
    });
    await page.route("**/management-key/rotate", async (route) => {
      const response = await route.fetch();
      core.key = (await response.json()).value;
      received();
      await gate;
      await route.fulfill({ response });
    });
    await page.getByRole("button", { name: "Replace key", exact: true }).click();
    await page.getByRole("button", { name: "Yes, replace key", exact: true }).click();
    await responseReady;
    await goTo(page, "Config file");
    release();
    await goTo(page, "Access");
    const notice = page.locator('[data-part="key-notice"]');
    await expect(notice).toBeVisible();
    expect((await notice.locator('[data-part="key-value"]').textContent()) === core.key).toBe(true);
  });

  test("a reply that comes after leaving Settings is shown on coming back", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Access");
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    let sentToCore!: () => void;
    const routed = new Promise<void>((resolve) => {
      sentToCore = resolve;
    });
    let answered!: () => void;
    const fulfilled = new Promise<void>((resolve) => {
      answered = resolve;
    });
    await page.route("**/management-key/rotate", async (route) => {
      sentToCore();
      await gate;
      const response = await route.fetch();
      core.key = (await response.json()).value;
      await route.fulfill({ response });
      answered();
    });
    const reply = page.waitForResponse("**/management-key/rotate");
    await page.getByRole("button", { name: "Replace key", exact: true }).click();
    await page.getByRole("button", { name: "Yes, replace key", exact: true }).click();
    await routed;
    await goToId(page, "home");
    await expect(pageTitle(page)).toHaveText("Overview");
    release();
    await fulfilled;
    await reply;
    await goTo(page, "Access");
    const notice = page.locator('[data-part="key-notice"]');
    await expect(notice).toBeVisible();
    expect((await notice.locator('[data-part="key-value"]').textContent()) === core.key).toBe(true);
    await goToId(page, "home");
    await goTo(page, "Access");
    await expect(page.locator('[data-part="key-value"]')).toHaveCount(0);
  });

  const rotatePath = "/v0/management/management-key/rotate";

  async function replaceWithoutReply(page: Page) {
    await openPanel(page, core, "/panel/#/settings/access");
    await signIn(page, core);
    const attempts: string[] = [];
    await page.route(`**${rotatePath}`, (route) => {
      attempts.push(route.request().method());
      return route.abort("failed");
    });
    await page.getByRole("button", { name: "Replace key", exact: true }).click();
    await page.getByRole("button", { name: "Yes, replace key", exact: true }).click();
    return attempts;
  }

  test("a lost reply says how to find the key, and Replace key stays off", async ({ page }) => {
    const attempts = await replaceWithoutReply(page);
    const keys = page.getByRole("region", { name: "Signing in", exact: true });
    const notice = keys.getByRole("status");
    await expect(notice).toBeVisible();
    await expect(notice).toHaveText(
      "pluxy did not answer, so the key may have been replaced. Sign in again with the old key. If it is refused, run pluxy key rotate-management --show-key on the computer pluxy runs on: it makes a new key and shows it once.",
    );
    await expect(keys.getByRole("button", { name: "Replace key", exact: true })).toBeDisabled();
    expect(attempts).toEqual(["POST"]);
  });

  test("a rejected read after a lost reply shows recovery steps on Sign in without replacing again", async ({
    page,
  }) => {
    const lost = page.waitForEvent("requestfailed", (request) => request.url().endsWith(rotatePath));
    await page.route("**/v0/management/settings/schema", async (route) => {
      await lost;
      await route.fulfill({
        status: 401,
        json: { error: { code: "unauthorized", message: "Not signed in" } },
      });
    });
    const attempts = await replaceWithoutReply(page);
    await expect(page.getByRole("heading", { name: "Sign in to pluxy", exact: true })).toBeVisible();
    const alert = page.getByRole("alert");
    await expect(alert).toBeVisible();
    await expect(alert).toHaveText("This session has ended. Sign in again with the current management key.");
    const hint = page.locator('[data-part="signin-where"]');
    await expect(hint).toBeVisible();
    await expect(hint).toHaveText(
      "On the computer pluxy runs on, pluxy panel opens this page signed in. From another computer, pluxy key rotate-management --show-key there makes a new key.",
    );
    await expect(page.getByRole("button", { name: "Replace key", exact: true })).toHaveCount(0);
    expect(attempts).toEqual(["POST"]);
  });

  test("core accepts one replacement and the new key works after a lost reply", async ({ page }) => {
    await openPanel(page, core, "/panel/#/settings/access");
    await signIn(page, core);
    const attempts: string[] = [];
    let status: number | undefined;
    let replacement = "";
    await page.route(`**${rotatePath}`, async (route) => {
      attempts.push(route.request().method());
      if (attempts.length === 1) {
        const response = await route.fetch();
        status = response.status();
        if (status === 200) replacement = (await response.json()).value;
      }
      await route.abort("failed");
    });
    const lost = page.waitForEvent("requestfailed", (request) => request.url().endsWith(rotatePath));
    await page.getByRole("button", { name: "Replace key", exact: true }).click();
    await page.getByRole("button", { name: "Yes, replace key", exact: true }).click();
    await lost;
    expect(status).toBe(200);
    expect(typeof replacement === "string" && replacement.length > 0 && replacement !== core.key).toBe(true);
    core.key = replacement;
    expect((await core.mgmt("GET", "/status")).status).toBe(200);
    expect(attempts).toEqual(["POST"]);
  });
});

const hold = (page: Page, path: string, method = "GET") =>
  page.route(`**/v0/management${path}`, (route) =>
    route.request().method() === method ? new Promise(() => {}) : route.continue(),
  );

for (const theme of THEMES) {
  for (const appearance of APPEARANCES) {
    for (const size of SIZES) {
      const where = `${theme || "pluxy/default"}, ${appearance}, ${size.width}x${size.height}`.replace(
        "pluxy/",
        "",
      );
      const open = async (page: Page, path: string, title: string) => {
        await core.mgmt("PUT", "/theme", { id: theme });
        await page.setViewportSize(size);
        await page.emulateMedia({ colorScheme: appearance });
        await openPanel(page, core, path);
        await signIn(page, core);
        await expect(pageTitle(page)).toHaveText(title);
      };
      const shot = async (page: Page, file: string) => {
        if (!SHOTS) return;
        mkdirSync(SHOTS, { recursive: true });
        await page.screenshot({
          path: join(
            SHOTS,
            `${file}-${(theme || "default").replace("pluxy/", "")}-${appearance}-${size.width}.png`,
          ),
          animations: "disabled",
        });
      };
      const fits = async (page: Page) => {
        expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
        const wrong = await page.evaluate(() => {
          const control = Number.parseFloat(
            getComputedStyle(document.documentElement).getPropertyValue("--px-size-control"),
          );
          const main =
            document.querySelector('[data-part="settings"] .sm-body') ?? document.querySelector("main");
          return [
            ...document.querySelectorAll<HTMLElement>(
              ".sm-body .btn, .sm-body select, .sm-body input, main .btn, main select, main input, dialog .btn",
            ),
          ]
            .filter((b) => b.getBoundingClientRect().height > 0)
            .filter((b) => b.getBoundingClientRect().height < control - 0.5)
            .filter((b) => !(b instanceof HTMLInputElement && ["checkbox", "radio"].includes(b.type)))
            .map(
              (b) =>
                `${b.tagName}.${b.className} ${b.textContent}: ${b.getBoundingClientRect().height} < ${control}`,
            )
            .concat(main && main.scrollWidth > main.clientWidth ? ["the page area scrolls sideways"] : []);
        });
        expect(wrong).toEqual([]);
      };

      test(`Config's settings sections and their states fit: ${where}`, async ({ page }) => {
        await open(page, "/panel/#/settings/network", "Network");
        await fits(page);
        await shot(page, "config-remote-access");
        await goTo(page, "Logging");
        await openAdvanced(page, "Logs");
        await expect(page.getByRole("switch", { name: "Log every request", exact: true })).toBeVisible();
        await fits(page);
        await shot(page, "config-settings");
        let refuse!: () => void;
        const refused = new Promise<void>((resolve) => {
          refuse = resolve;
        });
        await page.route("**/v0/management/settings", async (route) => {
          if (route.request().method() !== "PATCH") return route.continue();
          await refused;
          await route.fulfill({
            status: 400,
            json: { error: { code: "invalid_request", message: "the settings file is locked" } },
          });
        });
        const logToFile = page.getByRole("switch", { name: "Write pluxy's log to a file", exact: true });
        const was = await logToFile.isChecked();
        await logToFile.setChecked(!was);
        await expect(row(page, "Write pluxy's log to a file")).toContainText("Saving…");
        await shot(page, "config-saving");
        refuse();
        await expect(row(page, "Write pluxy's log to a file").getByRole("alert")).toContainText(
          "the settings file is locked",
        );
        await expect(logToFile).toBeChecked({ checked: was });
        await fits(page);
        await shot(page, "config-refused");
        await goTo(page, "Access");
        await shot(page, "config-settings-keys");
        const keys = page.getByRole("region", { name: "Signing in", exact: true });
        await keys.getByRole("button", { name: "Replace key", exact: true }).click();
        await fits(page);
        await shot(page, "config-replace-ask");
        await keys.getByRole("button", { name: "Yes, replace key", exact: true }).click();
        const notice = keys.locator('[data-part="key-notice"]');
        await expect(notice).toBeVisible();
        core.key = (await notice.locator('[data-part="key-value"]').textContent()) ?? "";
        await fits(page);
        await shot(page, "config-new-key");
        await keys.getByRole("button", { name: "Close", exact: true }).click();
        let reply: { status: number; json?: unknown } = { status: 200, json: { kept: "device" } };
        await page.route("**/management-key/rotate", (route) =>
          reply.status === 0 ? route.abort("failed") : route.fulfill(reply),
        );
        await keys.getByRole("button", { name: "Replace key", exact: true }).click();
        await keys.getByRole("button", { name: "Yes, replace key", exact: true }).click();
        await expect(keys).toContainText("Replaced. The app showed the new key");
        await shot(page, "config-replaced-in-app");
        reply = { status: 0 };
        await keys.getByRole("button", { name: "Replace key", exact: true }).click();
        await keys.getByRole("button", { name: "Yes, replace key", exact: true }).click();
        await expect(keys).toContainText("pluxy did not answer");
        await expect(page.getByText(/^pluxy did not answer/)).toBeInViewport();
        await fits(page);
        await shot(page, "config-no-answer");
      });

      test(`Config's settings file and its states fit: ${where}`, async ({ page }) => {
        await open(page, "/panel/#/settings/config-file", "Config file");
        await expect(editor(page)).not.toHaveValue("");
        await fits(page);
        await shot(page, "config-file");
        const text = await editor(page).inputValue();
        await editor(page).fill(`${text}\n`);
        await page.getByRole("searchbox", { name: "Find in file" }).fill("logs");
        await fits(page);
        await shot(page, "config-file-edited");
        await page.getByRole("button", { name: "Review and save", exact: true }).click();
        await expect(page.getByRole("dialog", { name: "Review changes" })).toBeVisible();
        await fits(page);
        await shot(page, "config-review");
        await page.getByRole("button", { name: "Cancel", exact: true }).click();
        await page.getByRole("button", { name: "Refresh", exact: true }).click();
        await expect(
          page.getByRole("dialog", { name: "Discard your edits and refresh the file?" }),
        ).toBeVisible();
        await fits(page);
        await shot(page, "config-refresh-ask");
        await page.getByRole("button", { name: "Cancel", exact: true }).click();
        await chooseSettingsSection(page, "History & logs");
        await expect(leaveQuestion(page)).toBeVisible();
        await shot(page, "config-leave-ask");
        await page.getByRole("button", { name: "Stay", exact: true }).click();
        await page.getByRole("button", { name: "Discard edits", exact: true }).click();
        await editor(page).fill("{");
        await page.getByRole("button", { name: "Check for mistakes", exact: true }).click();
        await expect(page.getByRole("alert")).toContainText("There is a mistake");
        await fits(page);
        await shot(page, "config-mistake");
      });

      test(`Config's loading and failed states fit: ${where}`, async ({ page }) => {
        await page.route("**/v0/management/config", unparsed);
        await page.route("**/v0/management/status", async (route) => {
          if (route.request().headers().authorization === undefined) return route.fallback();
          const response = await route.fetch();
          const status = await response.json();
          status.desired = {
            ...status.active,
            revision: status.active.revision + 1,
            error: "listen: port in use",
          };
          await route.fulfill({ response, json: status });
        });
        await open(page, "/panel/#/settings/logging", "History & logs");
        await expect(
          page.getByText("Fix the settings file first.").filter({ visible: true }).first(),
        ).toBeVisible();
        await fits(page);
        await shot(page, "config-broken-settings");
        await goTo(page, "Config file");
        await fits(page);
        await shot(page, "config-broken-file");
        await page.unrouteAll({ behavior: "wait" });
        await page.route("**/v0/management/settings", (route) =>
          route.request().method() === "GET" ? route.abort("failed") : route.continue(),
        );
        await page.reload();
        await expect(pageTitle(page)).toHaveText("Config file");
        await goTo(page, "Logging");
        await expect(page.getByText("Could not read pluxy's settings")).toBeVisible();
        await fits(page);
        await shot(page, "config-settings-failed");
        await page.unroute("**/v0/management/settings");
        await hold(page, "/settings");
        await hold(page, "/config");
        await page.reload();
        await expect(page.getByText("Loading settings…")).toBeVisible();
        await page.waitForTimeout(300);
        await shot(page, "config-loading");
        await goTo(page, "Config file");
        await expect(page.getByText("Loading the settings file…")).toBeVisible();
        await page.waitForTimeout(300);
        await shot(page, "config-file-loading");
      });
    }
  }
}

async function asAnotherComputer(page: Page) {
  await page.route("**/v0/management/settings", async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    const reply = await route.fetch();
    const body = await reply.json();
    await route.fulfill({ response: reply, json: { ...body, from_this_computer: false } });
  });
}

test("remote management saves from Access, and the listen address from Network at once", async ({ page }) => {
  const active = (await settings()).listen;
  expect(active).toMatch(/^127\.0\.0\.1:\d+$/);
  const sent = patches(page);
  await openPanel(page, core, "/panel/#/settings/access");
  await signIn(page, core);
  const remote = page.getByRole("switch", { name: "Let other computers manage pluxy", exact: true });
  await expect(remote).not.toBeChecked();

  await remote.check();
  await expect.poll(async () => (await settings()).management_allow_remote).toBe(true);
  await expect(page.locator("dialog[open]")).toHaveCount(0);

  await goTo(page, "Network");
  const listen = page.getByRole("textbox", { name: "Address and port", exact: true });
  await expect(listen).toHaveValue(active);
  await expect(row(page, "Address and port")).not.toContainText("cannot sign in");

  await listen.fill("everywhere");
  await listen.press("Enter");
  await expect(row(page, "Address and port")).toContainText("That is not an address and a port");

  const [, port] = active.split(":");
  await listen.fill(`192.0.2.77:${port}`);
  await listen.press("Enter");
  await expect(row(page, "Address and port")).toContainText("cannot serve on the address");
  await expect(listen).toHaveValue(`192.0.2.77:${port}`);
  expect((await settings()).listen_after_restart).toBeUndefined();

  const next = `0.0.0.0:${port}`;
  await listen.fill(next);
  await listen.press("Enter");
  await expect.poll(listening).toBe(next);
  expect((await settings()).listen_after_restart).toBeUndefined();
  await expect(listen).toHaveValue(next);
  expect((await core.mgmt<{ content: string }>("GET", "/config")).body.content).toContain(next);

  await goTo(page, "Access");
  await remote.uncheck();
  await expect.poll(async () => (await settings()).management_allow_remote).toBe(false);
  expect((await settings()).listen).toBe(next);

  await goTo(page, "Network");
  await listen.fill(active);
  await listen.press("Enter");
  await expect.poll(listening).toBe(active);
  await expect(listen).toHaveValue(active);
  expect(sent).toEqual([
    { management_allow_remote: true },
    { listen: `192.0.2.77:${port}` },
    { listen: next },
    { management_allow_remote: false },
    { listen: active },
  ]);
});

test("a new port applies at once: the page says where pluxy answers now, and connected tools are named", async ({
  page,
}) => {
  const active = (await settings()).listen;
  await openPanel(page, core, "/panel/#/settings/network");
  await signIn(page, core);
  const listen = page.getByRole("textbox", { name: "Address and port", exact: true });
  const next = `127.0.0.1:${freePort()}`;
  await listen.fill(next);
  await listen.press("Enter");
  const ask = page.getByRole("dialog", { name: "Change the address pluxy listens on?", exact: true });
  await ask.getByRole("button", { name: "Save the address", exact: true }).click();
  await expect(page.getByText(`pluxy now answers at http://${next}.`)).toBeVisible();
  await expect(page.getByRole("link", { name: `Open http://${next}` })).toBeVisible();
  await expect(page.getByText(`need the new address: ${next}`)).toBeVisible();
  await expect(row(page, "Address and port")).not.toContainText("Until pluxy restarts");
  const moved = { ...core, base: `http://${next}` };
  const answer = await fetch(`${moved.base}/v0/management/settings`, {
    headers: { Authorization: `Bearer ${core.key}` },
  });
  const now = (await answer.json()) as { listen: string; listen_after_restart?: string };
  expect(now.listen).toBe(next);
  expect(now.listen_after_restart).toBeUndefined();
  const back = await fetch(`${moved.base}/v0/management/settings`, {
    method: "PATCH",
    headers: { Authorization: `Bearer ${core.key}`, "Content-Type": "application/json" },
    body: JSON.stringify({ listen: active }),
  });
  expect(back.status).toBe(200);
  expect((await settings()).listen).toBe(active);
});

test("opened to other computers, pluxy offers them the address core reports, never 0.0.0.0", async ({
  page,
}) => {
  const active = (await settings()).listen;
  const everywhere = active.replace(/^127\.0\.0\.1:/, "0.0.0.0:");
  const home = active.replace(/^127\.0\.0\.1:/, "http://192.168.1.20:");
  await page.route("**/v0/management/network", async (route) => {
    const response = await route.fetch().catch(() => undefined);
    if (!response) return route.abort();
    const json = (await response.json()) as NetworkStatus;
    for (const m of json.methods)
      if (m.id === "local" && (m.detail as LocalDetail).listen === everywhere)
        m.addresses = [{ url: home, kind: "home" }];
    await route.fulfill({ response, json });
  });
  await openPanel(page, core, "/panel/#/settings/access");
  await signIn(page, core);
  await page.getByRole("switch", { name: "Open to other computers", exact: true }).check();
  await expect.poll(listening).toBe(everywhere);
  await expect(page.getByText(`need the new address: ${home}`)).toBeVisible();
  await expect(page.getByRole("button", { name: `Copy ${home}`, exact: true }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: `Copy ${everywhere}`, exact: true })).toHaveCount(0);

  await core.mgmt("PATCH", "/settings", { listen: active });
  await expect.poll(listening).toBe(active);
});

test("a listen address written in the settings file waits for a restart, says so, and Restart pluxy now applies it", async ({
  page,
}) => {
  const active = (await settings()).listen;
  const everywhere = active.replace(/^127\.0\.0\.1:/, "0.0.0.0:");
  await listenInFile(everywhere);
  await expect.poll(async () => (await settings()).listen_after_restart).toBe(everywhere);
  expect((await settings()).listen).toBe(active);
  await openPanel(page, core, "/panel/#/settings/network");
  await signIn(page, core);
  const address = row(page, "Address and port");
  await expect(page.getByRole("textbox", { name: "Address and port", exact: true })).toHaveValue(everywhere);
  await expect(address).toContainText(`Saved. Until pluxy restarts, it answers at ${active}.`);
  await expect(page.getByRole("button", { name: `Copy ${everywhere}`, exact: true })).toHaveCount(0);

  await core.mgmt("PATCH", "/settings", { management_allow_remote: true });
  await core.mgmt("PATCH", "/settings", { management_allow_remote: false });
  expect((await settings()).listen_after_restart).toBe(everywhere);

  await address.getByRole("button", { name: "Restart pluxy now", exact: true }).click();
  await expect.poll(listening).toBe(everywhere);
  expect((await settings()).listen_after_restart).toBeUndefined();
  await expect(address).not.toContainText("Until pluxy restarts");

  await core.mgmt("PATCH", "/settings", { listen: active });
  await expect.poll(listening).toBe(active);
});

test("turning remote management off while using pluxy from another computer says it would lock the person out, before saving", async ({
  page,
}) => {
  await core.mgmt("PATCH", "/settings", { management_allow_remote: true });
  await asAnotherComputer(page);
  const sent = patches(page);
  await openPanel(page, core, "/panel/#/settings/access");
  await signIn(page, core);
  const remote = page.getByRole("switch", { name: "Let other computers manage pluxy", exact: true });
  await expect(remote).toBeChecked();
  await remote.click();
  const ask = page.getByRole("dialog", { name: "Turn off remote management?", exact: true });
  await expect(ask).toContainText("You are using pluxy from another computer");
  await expect(ask).toContainText("set management_allow_remote to true");
  expect(sent).toEqual([]);
  await ask.getByRole("button", { name: "Keep it on", exact: true }).click();
  await expect(remote).toBeChecked();
  expect(sent).toEqual([]);
  expect((await settings()).management_allow_remote).toBe(true);
  await remote.click();
  await ask.getByRole("button", { name: "Turn off", exact: true }).click();
  await expect.poll(async () => (await settings()).management_allow_remote).toBe(false);
  expect(sent).toEqual([{ management_allow_remote: false }]);
});

test("a listen address only this computer can use, saved from another computer, asks first", async ({
  page,
}) => {
  await asAnotherComputer(page);
  const sent = patches(page);
  await openPanel(page, core, "/panel/#/settings/network");
  await signIn(page, core);
  const listen = page.getByRole("textbox", { name: "Address and port", exact: true });
  const active = await listen.inputValue();
  await listen.fill(active.replace("127.0.0.1", "localhost"));
  await listen.press("Enter");
  const ask = page.getByRole("dialog", { name: "Change the address pluxy listens on?", exact: true });
  await expect(ask).toContainText("answer only on the computer it runs on");
  await ask.getByRole("button", { name: "Do not change it", exact: true }).click();
  expect(sent).toEqual([]);
  expect((await settings()).listen_after_restart).toBeUndefined();
});

test("a settings file on one line is shown indented and saved indented with only the edit changed", async ({
  page,
}) => {
  await core.mgmt("PATCH", "/settings", { logs: { error_logs_max_files: 10 } });
  const current = await core.mgmt<{ hash: string; content: string }>("GET", "/config");
  const oneLine = JSON.stringify(JSON.parse(current.body.content));
  expect((await core.mgmt("PUT", "/config", { base_hash: current.body.hash, content: oneLine })).status).toBe(
    200,
  );
  const stored = (await core.mgmt<{ content: string }>("GET", "/config")).body.content;
  expect(stored.trim()).not.toContain("\n");

  await openPanel(page, core, "/panel/#/settings/config-file");
  await signIn(page, core);
  await expect(editor(page)).not.toHaveValue("");
  const shown = await editor(page).inputValue();
  expect(shown).toMatch(/^\{\n {2}"/);
  expect(shown.split("\n").length).toBeGreaterThan(3);
  expect(JSON.parse(shown)).toEqual(JSON.parse(stored));
  await expect(page.getByRole("button", { name: "Review and save", exact: true })).toHaveCount(0);
  await expect(page.locator('[data-part="code-editor"] [data-code="secret"]').first()).toBeVisible();

  await editor(page).fill(shown.replace('"error_logs_max_files": 10', '"error_logs_max_files": 14'));
  await page.getByRole("button", { name: "Review and save", exact: true }).click();
  const review = page.getByRole("dialog", { name: "Review changes" });
  await expect(review).toContainText("The file on disk is all on one line.");
  await review.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved.", { exact: true })).toBeVisible();
  const saved = (await core.mgmt<{ content: string }>("GET", "/config")).body.content;
  expect(saved.split("\n").length).toBeGreaterThan(3);
  const before = JSON.parse(stored);
  expect(JSON.parse(saved)).toEqual({ ...before, logs: { ...before.logs, error_logs_max_files: 14 } });
  expect((await settings()).logs.error_logs_max_files).toBe(14);
  await expect(page.getByRole("button", { name: "Review and save", exact: true })).toHaveCount(0);
});

test("Check for mistakes names the line and column of a mistake in the file", async ({ page }) => {
  await openPanel(page, core, "/panel/#/settings/config-file");
  await signIn(page, core);
  await expect(editor(page)).not.toHaveValue("");
  const lines = (await editor(page).inputValue()).split("\n");
  lines.splice(2, 0, "  ,");
  await editor(page).fill(lines.join("\n"));
  await page.getByRole("button", { name: "Check for mistakes", exact: true }).click();
  const alert = page.getByRole("alert");
  await expect(alert).toContainText(
    "There is a mistake: not valid JSON at line 3, column 3: invalid character ','",
  );
  await expect(alert).not.toContainText("invalid config document");
});

test("the log size row says that 0 means no limit", async ({ page }) => {
  await openPanel(page, core, "/panel/#/settings/logging");
  await signIn(page, core);
  const size = row(page, "Largest log size (MB)");
  await openAdvanced(page, "Logs");
  await expect(size.getByText("0 means no limit")).toBeVisible();
});

for (const theme of THEMES) {
  for (const appearance of APPEARANCES) {
    test(`the settings file's colours, line numbers and history are readable: ${theme || "pluxy/default"} in ${appearance}`, async ({
      page,
    }) => {
      await prettyFile();
      await core.mgmt("PUT", "/theme", { id: theme });
      await page.emulateMedia({ colorScheme: appearance });
      await openPanel(page, core, "/panel/#/settings/config-file");
      await signIn(page, core);
      await expect(editor(page)).not.toHaveValue("");
      const text = await editor(page).inputValue();
      await editor(page).fill(
        text.replace(
          /^\{/,
          '{\n  "sample_number": 12,\n  "sample_flag": true,\n  "sample_key": "pluxy-redacted-0123456789abcdef01234567",',
        ),
      );
      await page.getByRole("searchbox", { name: "Find in file" }).fill("sample");
      await page.getByRole("button", { name: "Next", exact: true }).click();
      await expect(page.locator('[data-code][data-mark="current"]').first()).toBeVisible();
      await expect(page.locator('[data-part="history-row"]').first()).toBeVisible();
      for (const kind of ["key", "string", "number", "literal", "punctuation", "secret"])
        await expect(page.locator(`[data-code="${kind}"]`).first()).toBeAttached();
      const parts = page.locator(
        [
          ".config-code-layer [data-code]",
          ".config-gutter-lines",
          ".config-find-count",
          ".config-status > *",
          ".config-history-what",
          ".config-history-rev",
          ".config-history-reason",
          ".config-history-section",
          ".config-history-when",
          ".config-history-who",
        ].join(", "),
      );
      const measured = await measureContrast(parts);
      const texts = await parts.evaluateAll((all) =>
        all.map(
          (el) => `${el.getAttribute("data-code") ?? el.className}: ${el.textContent?.trim().slice(0, 24)}`,
        ),
      );
      const low = measured
        .map((m, i) => ({ text: texts[i], ...m }))
        .filter((m) => m.ratio < 4.5)
        .map((m) => `${m.text}: ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
      expect([...new Set(low)]).toEqual([]);
    });
  }
}
