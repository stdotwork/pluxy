import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { goTo, nav, openPanel, signIn, useCore, viewTabs } from "./support";

const core = useCore();

const THEMES = ["", "pluxy/terminal", "pluxy/paper"] as const;
const APPEARANCES = ["light", "dark"] as const;
const SIZES = [
  { width: 1100, height: 760 },
  { width: 640, height: 480 },
] as const;
const SHOTS = process.env.PANEL_SHOTS_DIR;
const UNKNOWN_TRACE = "20200101000000-0123456789abcdef";

let trace: string;
let account = 0;
test.beforeEach(async () => {
  expect(
    (
      await core.mgmt("PATCH", "/settings", {
        logs: { to_file: true, request_log: false },
      })
    ).status,
  ).toBe(200);
  const started = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id: `logs-account-${++account}`,
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "logs-test" },
  });
  expect(started.status).toBe(202);
  await expect
    .poll(async () => {
      const r = await core.mgmt<{ login: { state: string } }>("GET", `/logins/${started.body.login.id}`);
      return r.body.login.state;
    })
    .toBe("done");
  trace = await failAtAccount();
});

async function failAtAccount() {
  const failed = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({
      model: "server-error",
      messages: [{ role: "user", content: "log test <b>plain text</b>" }],
    }),
  });
  expect(failed.status).toBe(500);
  const id = failed.headers.get("X-CPA-TRACE-ID");
  if (!id) throw new Error("missing trace ID");
  await failed.text();
  return id;
}

const pluxyLog = (page: Page) => page.getByRole("region", { name: "pluxy's log", exact: true });
const tab = (page: Page, name: string) => page.getByRole("tab", { name, exact: true });

test("pluxy's log follows new lines, filters, downloads and clears", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Logs");
  await expect(viewTabs(page).getByRole("tab")).toHaveText(["All requests", "Request logs", "pluxy's log"]);
  const log = pluxyLog(page);
  await expect(log.locator('[data-part="log-line"]').first()).toBeVisible();
  await expect(log).toHaveAttribute("tabindex", "0");
  await log.focus();
  await expect(log).toBeFocused();
  await expect(page.getByRole("switch", { name: "Follow new lines", exact: true })).toBeChecked();
  await expect(page.getByRole("switch", { name: "Wrap lines", exact: true })).toBeChecked();
  await expect(log).toHaveAttribute("data-wrap", "");

  const before = await log.textContent();
  expect((await core.mgmt("POST", "/reload")).status).toBe(200);
  await expect.poll(() => log.textContent()).not.toBe(before);
  await expect(log).toContainText("config revision");

  await page.clock.install();
  await page.evaluate(() =>
    Object.defineProperty(document, "visibilityState", { configurable: true, value: "hidden" }),
  );
  const reads: string[] = [];
  page.on("request", (r) => {
    if (r.url().includes("/management/logs?after=")) reads.push(r.url());
  });
  await page.clock.fastForward(6000);
  expect(reads).toEqual([]);
  await page.evaluate(() =>
    Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" }),
  );
  await page.clock.fastForward(2000);
  await expect.poll(() => reads.length).toBeGreaterThan(0);
  await page.getByRole("switch", { name: "Follow new lines", exact: true }).uncheck();
  const paused = reads.length;
  await page.clock.fastForward(6000);
  expect(reads.length).toBe(paused);

  const show = page.getByRole("group", { name: "Show", exact: true });
  const all = show.getByRole("radio", { name: "All", exact: true });
  const warnings = show.getByRole("radio", { name: "Warnings", exact: true });
  await expect(show.getByRole("radio")).toHaveCount(3);
  for (const [i, name] of ["All", "Warnings", "Errors"].entries()) {
    await expect(show.getByRole("radio").nth(i)).toHaveAccessibleName(name);
  }
  await expect(all).toBeChecked();
  await all.focus();
  await page.keyboard.press("ArrowRight");
  await expect(warnings).toBeChecked();
  await expect(warnings).toBeFocused();
  await page.keyboard.press("ArrowLeft");
  await expect(all).toBeChecked();
  await page.getByLabel("Find in log").fill("config revision");
  await expect(log.locator('[data-part="log-line"]').first()).toContainText("config revision");
  await warnings.check();
  await expect(warnings).toBeChecked();
  await expect(log.locator('[data-part="log-line"]')).toHaveCount(0);
  await expect(log).toContainText("No lines match.");
  await all.check();
  await expect(all).toBeChecked();
  const expected = (
    await log.locator('[data-part="log-line"]').evaluateAll((lines) =>
      lines.map((line) => {
        const stamp = line.querySelector("time");
        const message = line.querySelector(".log-msg")?.textContent ?? "";
        const level = line.getAttribute("data-level") ?? "";
        const tag = level ? `[${level.padEnd(5)}] ` : "";
        return stamp ? `[${stamp.title}] ${tag}${message}` : (line.textContent ?? "");
      }),
    )
  ).join("\n");
  expect(expected).toMatch(/^\[\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d+\] /);
  const downloaded = page.waitForEvent("download");
  await page.getByRole("button", { name: "Download", exact: true }).click();
  const download = await downloaded;
  expect(download.suggestedFilename()).toBe("pluxy-log.txt");
  const stream = await download.createReadStream();
  const chunks: Buffer[] = [];
  for await (const chunk of stream) chunks.push(chunk);
  expect(Buffer.concat(chunks).toString()).toBe(expected);
  await page.getByLabel("Find in log").fill("");

  await page.getByRole("button", { name: "Clear log", exact: true }).click();
  await expect(page.getByText("Deletes pluxy's log. Request logs stay.", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  expect((await core.mgmt<{ lines: string[] }>("GET", "/logs")).body.lines.length).toBeGreaterThan(0);
  await page.getByRole("button", { name: "Clear log", exact: true }).click();
  await page.getByRole("button", { name: "Yes, clear", exact: true }).click();
  await expect(log.locator('[data-part="log-line"]')).toHaveCount(0);
  expect((await core.mgmt<{ lines: string[] }>("GET", "/logs")).body.lines).toEqual([]);
});

test("a long log draws older lines as they are scrolled to, without moving the one being read", async ({
  page,
}) => {
  const line = (n: number) =>
    `[2026-12-01 10:00:00.000] [info ] line ${n} ${"word ".repeat(n % 7 === 0 ? 60 : 3)}`;
  let next = 3000;
  await page.route(/\/v0\/management\/logs(\?|$)/, (route) => {
    const first = !route.request().url().includes("after=");
    const lines = first ? Array.from({ length: next }, (_, i) => line(i)) : [line(next++)];
    return route.fulfill({ json: { lines, "line-count": lines.length, "latest-timestamp": next } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Logs");
  const log = pluxyLog(page);
  const rows = log.locator('[data-part="log-line"]');
  await expect(rows.last()).toContainText(/line 30\d\d/);
  expect(await rows.count()).toBeLessThan(250);
  const atEnd = () => log.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight);
  await expect.poll(atEnd).toBeLessThan(2);

  const drawn = await rows.count();
  const middle = await log.evaluate((el) => {
    el.scrollTop = 40;
    const box = el.getBoundingClientRect();
    const row = [...el.children].find((x) => x.getBoundingClientRect().top >= box.top) as HTMLElement;
    row.id = "read-here";
    return row.getBoundingClientRect().top;
  });
  await expect.poll(() => rows.count()).toBeGreaterThan(drawn + 100);
  const here = page.locator("#read-here");
  expect(Math.abs(((await here.boundingBox())?.y ?? -99) - middle)).toBeLessThan(2);
  const count = await rows.count();
  await expect.poll(() => rows.count(), { timeout: 8000 }).toBeGreaterThan(count);
  expect(Math.abs(((await here.boundingBox())?.y ?? -99) - middle)).toBeLessThan(2);

  await log.focus();
  await page.keyboard.press("Home");
  await expect(rows.first()).toContainText("line 0 ");
  await expect.poll(() => log.evaluate((el) => el.scrollTop)).toBe(0);
  await page.keyboard.press("End");
  await expect.poll(atEnd).toBeLessThan(2);
  await expect.poll(() => rows.count()).toBeLessThan(250);
});

test("a log that is not written to a file leads to the setting, or turns it on", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  expect((await core.mgmt("PATCH", "/settings", { logs: { to_file: false } })).status).toBe(200);
  await goTo(page, "Logs");
  await expect(page.getByText("pluxy is not writing its log to a file", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Logging settings", exact: true })).toHaveAttribute(
    "href",
    "#/settings/logging",
  );
  await page.getByRole("link", { name: "Logging settings", exact: true }).click();
  await expect(page.getByRole("heading", { level: 2, name: "Logs", exact: true })).toBeInViewport();
  await expect(
    page.getByRole("switch", { name: "Write pluxy's log to a file", exact: true }),
  ).not.toBeChecked();
  await goTo(page, "Logs");
  await page.getByRole("button", { name: "Turn on file logging", exact: true }).click();
  await expect(
    page.getByText("Nothing logged yet.").or(pluxyLog(page).locator('[data-part="log-line"]').first()),
  ).toBeVisible();
  const settings = await core.mgmt<{ logs: { to_file: boolean } }>("GET", "/settings");
  expect(settings.body.logs.to_file).toBe(true);
});

test("failed requests: the list, a request's log, and the log of a trace ID", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Logs");
  await tab(page, "Request logs").click();
  const row = page.locator('[data-part="item"]').filter({ hasText: trace });
  await expect(row).toContainText("v1-chat-completions");
  await row.getByRole("button", { name: "v1-chat-completions" }).click();
  const detail = page.getByRole("complementary", { name: `Details: ${trace}` });
  await expect(detail).toContainText("=== REQUEST INFO ===");
  await expect(detail).toContainText("log test <b>plain text</b>");
  expect(await detail.locator("b").count()).toBe(0);
  await expect(detail.getByRole("region", { name: `Log of ${trace}` })).toHaveAttribute("tabindex", "0");
  const text = await detail.locator('[data-part="log"]').textContent();
  const downloaded = page.waitForEvent("download");
  await detail.getByRole("button", { name: "Download", exact: true }).click();
  const stream = await (await downloaded).createReadStream();
  const chunks: Buffer[] = [];
  for await (const chunk of stream) chunks.push(chunk);
  expect(Buffer.concat(chunks).toString()).toBe(text);
  await detail.focus();
  await page.keyboard.press("Escape");
  await expect(detail).toHaveCount(0);
  await expect(row.getByRole("button", { name: "v1-chat-completions" })).toBeFocused();

  await page.getByLabel("Trace ID", { exact: true }).fill("nonsense");
  await page.getByRole("button", { name: "Open", exact: true }).click();
  await expect(page.getByText("That is not a trace ID.", { exact: false })).toBeVisible();
  await page.getByLabel("Trace ID", { exact: true }).fill(trace);
  await page.getByRole("button", { name: "Open", exact: true }).click();
  await expect(detail).toContainText(`Trace ID: ${trace}`);
});

test("a trace ID in the address opens that request's log, with file logging off", async ({ page }) => {
  expect((await core.mgmt("PATCH", "/settings", { logs: { to_file: false } })).status).toBe(200);
  await openPanel(page, core, `/panel/#/failed-requests/${trace}`);
  await signIn(page, core);
  await expect(tab(page, "Request logs")).toHaveAttribute("aria-selected", "true");
  await expect(page.getByLabel("Trace ID", { exact: true })).toHaveValue(trace);
  await expect(page.getByRole("complementary", { name: `Details: ${trace}` })).toContainText(
    "=== REQUEST INFO ===",
  );
  await goTo(page, "Overview");
  await page.evaluate((id) => {
    location.hash = `#/logs/${id}`;
  }, trace);
  await expect(page).toHaveURL(new RegExp(`#/failed-requests/${trace}$`));
  await expect(page.getByRole("complementary", { name: `Details: ${trace}` })).toContainText(
    `Trace ID: ${trace}`,
  );
  await expect(nav(page).getByRole("link", { name: "Requests", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
});

test("a trace with no log says what pluxy keeps and where to switch more on", async ({ page }) => {
  await openPanel(page, core, `/panel/#/failed-requests/${UNKNOWN_TRACE}`);
  await signIn(page, core);
  const detail = page.getByRole("complementary", { name: `Details: ${UNKNOWN_TRACE}` });
  await expect(detail).toContainText("No log found on this computer.");
  await expect(detail).toContainText("Log every request");
  await expect(detail.getByRole("link", { name: "Find request" })).toHaveAttribute(
    "href",
    `#/requests?trace=${UNKNOWN_TRACE}`,
  );
  await expect(detail.getByRole("button", { name: "Copy trace ID" })).toBeVisible();
  await detail.getByRole("link", { name: "Logging settings", exact: true }).click();
  await expect(page).toHaveURL(/#\/settings\/logging$/);
  const requestLog = page.getByRole("switch", { name: "Log every request", exact: true });
  await expect(requestLog).toBeInViewport();
  await expect(requestLog).toBeFocused();
});

test("Find request after a missing log keeps the trace without sending you back to that log", async ({
  page,
}) => {
  for (let n = 1; n < 7; n++) await failAtAccount();
  const refused = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "missing-invalid-test", messages: [{ role: "user", content: "hi" }] }),
  });
  expect(refused.status).toBe(404);
  const id = refused.headers.get("X-CPA-TRACE-ID");
  if (!id) throw new Error("missing trace ID");
  await refused.text();
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core, "/panel/#/failed-requests");
  await signIn(page, core);
  const rows = page.locator('[data-part="item"]');
  await expect(rows.nth(6)).toBeVisible();
  const saved = rows.filter({ hasText: trace }).getByRole("button");
  await saved.press("Enter");
  await expect(page.getByRole("region", { name: `Log of ${trace}` })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(saved).toBeFocused();
  await page.getByLabel("Trace ID", { exact: true }).fill(id);
  await page.getByRole("button", { name: "Open", exact: true }).click();
  const find = page.getByRole("link", { name: "Find request" });
  await expect(find).toBeInViewport({ ratio: 1 });
  await find.click();
  const request = page.locator('[data-part="detail"]');
  await expect(request).toContainText("Model not served");
  await expect(request.getByRole("button", { name: `Copy trace ID ${id}` })).toBeVisible();
  await expect(request.locator('a[href^="#/failed-requests/"]')).toHaveCount(0);
  await expect(request).toContainText("No log found on this computer.");
  await page.goto(`${core.base}/panel/#/requests?trace=${trace}`);
  await request.getByRole("link", { name: "Check for a log" }).click();
  await expect(page.getByRole("region", { name: `Log of ${trace}` })).toContainText("log test");
});

test("a request log with long lines scrolls inside its frame", async ({ page }) => {
  expect((await core.mgmt("PATCH", "/settings", { logs: { request_log: true } })).status).toBe(200);
  const answered = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "fake-model", messages: [{ role: "user", content: "long ".repeat(200) }] }),
  });
  expect(answered.status).toBe(200);
  const id = answered.headers.get("X-CPA-TRACE-ID");
  if (!id) throw new Error("missing trace ID");
  await answered.text();
  await openPanel(page, core, `/panel/#/requests?trace=${id}`);
  await signIn(page, core);
  const shortcut = page.getByRole("link", { name: id });
  await shortcut.press("Enter");
  await expect(page.getByRole("region", { name: `Log of ${id}` })).toBeVisible();
  await page.goBack();
  await expect(shortcut).toBeFocused();
  await expect(shortcut).toBeInViewport();
  expect((await core.mgmt("PATCH", "/settings", { logs: { request_log: false } })).status).toBe(200);
  await expect(shortcut).toHaveCount(0);
  await page.getByRole("link", { name: "Check for a log" }).click();
  await expect(page.getByRole("complementary", { name: `Details: ${id}` })).toContainText(
    "=== REQUEST INFO ===",
  );
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
});

for (const theme of THEMES) {
  for (const appearance of APPEARANCES) {
    for (const size of SIZES) {
      const where = `${theme || "pluxy/default"}, ${appearance}, ${size.width}x${size.height}`.replace(
        "pluxy/",
        "",
      );
      const open = async (page: Page, path = "/panel/") => {
        await core.mgmt("PUT", "/theme", { id: theme });
        await page.setViewportSize(size);
        await page.emulateMedia({ colorScheme: appearance });
        await openPanel(page, core, path);
        await signIn(page, core);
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
          const main = document.querySelector("main");
          return [
            ...document.querySelectorAll<HTMLElement>(
              "main .btn, header .btn, main .b-button, main .b-select, main select, main input",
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

      test(`Logs, following, and failed requests fit: ${where}`, async ({ page }) => {
        await open(page);
        await goTo(page, "Logs");
        await expect(pluxyLog(page).locator('[data-part="log-line"]').first()).toBeVisible();
        await fits(page);
        await shot(page, "logs-following");
        await page.getByRole("button", { name: "Clear log", exact: true }).click();
        await fits(page);
        await shot(page, "logs-clearing");
        await page.getByRole("button", { name: "Cancel", exact: true }).click();
        await tab(page, "Request logs").click();
        await expect(page.locator('[data-part="item"]').filter({ hasText: trace })).toBeVisible();
        await fits(page);
        await shot(page, "logs-failed");
        await page.locator('[data-part="item"]').filter({ hasText: trace }).getByRole("button").click();
        await expect(page.getByRole("complementary", { name: `Details: ${trace}` })).toContainText(
          "=== REQUEST INFO ===",
        );
        await fits(page);
        await shot(page, "logs-failed-open");
        await page.getByLabel("Trace ID", { exact: true }).fill("nonsense");
        await page.getByRole("button", { name: "Open", exact: true }).click();
        await fits(page);
        await shot(page, "logs-bad-trace");
        await page.getByLabel("Trace ID", { exact: true }).fill(UNKNOWN_TRACE);
        await page.getByRole("button", { name: "Open", exact: true }).click();
        await expect(page.getByText("No log found on this computer.", { exact: false })).toBeVisible();
        await fits(page);
        await shot(page, "logs-no-log");
        await goTo(page, "General");
        await page.getByRole("switch", { name: "Hide names" }).check();
        await goTo(page, "Logs");
        await expect(page.getByText("Names are hidden on screen only.", { exact: false })).toBeVisible();
        await fits(page);
        await shot(page, "logs-hidden");
      });

      test(`Logs, file logging off, fits: ${where}`, async ({ page }) => {
        expect((await core.mgmt("PATCH", "/settings", { logs: { to_file: false } })).status).toBe(200);
        await open(page);
        await goTo(page, "Logs");
        await expect(page.getByRole("button", { name: "Turn on file logging", exact: true })).toBeVisible();
        await fits(page);
        await shot(page, "logs-off");
      });
    }
  }
}
