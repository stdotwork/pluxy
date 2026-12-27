import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";

type HubCall =
  | { op: "roots"; input: { roots: string[] } }
  | { op: "settings"; input: { interval_minutes: number } }
  | { op: "report" | "sources" | "storage" | "sync"; input: unknown };

async function usagePage(page: Page) {
  const source = { id: "pluxy/usage-fixture", label: "Fixture", status: "active" };
  const hub = {
    roots: ["/sample/original"],
    interval: 5,
    running: false,
    fail: "",
    polls: 0,
    reads: 0,
    delayRead: Promise.resolve(),
  };
  await page.clock.install();
  await page.clock.pauseAt(await page.evaluate(() => Date.now() + 1000));
  await page.exposeFunction("callHub", async ({ op, input }: HubCall) => {
    if (op === "sync") hub.polls++;
    if (op === hub.fail) return { error: { code: "internal", message: "Store unavailable" } };
    const sync = { running: hub.running, interval_minutes: hub.interval, last_sync: null, sources: [] };
    const totals = {
      total: 0,
      samples: 0,
      input: 0,
      output: 0,
      cache_read: 0,
      cache_write: 0,
      reasoning: 0,
    };
    switch (op) {
      case "report":
        return {
          result: {
            range: "7d",
            granularity: "day",
            buckets: [],
            totals,
            previous: totals,
            active_days: 0,
            series: [],
            by_source: { keys: [], values: [] },
            by_model: { keys: [], values: [] },
            models: [],
            sources: [{ ...source, total: 0, active_days: 0 }],
            calendar: { start: "2026-01-01", totals: Array(366).fill(0) },
            hours: Array.from({ length: 7 }, () => Array(24).fill(0)),
            sync,
          },
        };
      case "storage":
        return { result: { bytes: 4096, rows: 0, files: 0, last_sync: null } };
      case "sources":
        hub.reads++;
        await hub.delayRead;
        return {
          result: {
            ...sync,
            sources: [{ ...source, roots: hub.roots, files: 0, rows: 0, last_scan: null }],
          },
        };
      case "sync":
        return { result: sync };
      case "roots":
        hub.roots = input.roots;
        return { result: { source: source.id, roots: hub.roots.length ? hub.roots : null } };
      case "settings":
        hub.interval = input.interval_minutes;
        return { result: { interval_minutes: hub.interval } };
    }
  });
  await page.route("**/*", (route) => {
    const file = new URL(route.request().url()).pathname.slice(1);
    if (!file)
      return route.fulfill({
        contentType: "text/html",
        body: `<script>
      addEventListener("message", ({source, data}) => {
        if (data.type !== "hello") return;
        const {port1, port2} = new MessageChannel();
        source.postMessage({pluxy:"host",v:0,type:"welcome"}, "*", [port2]);
        port1.onmessage = async ({data:{id,params}}) => port1.postMessage({v:0,id,...await callHub(params)});
      });
      </script><iframe src="index.html" width="960" height="700"></iframe>`,
      });
    if (!["index.html", "style.css", "app.js", "view.js", "pluxy-page.js"].includes(file))
      return route.abort();
    return route.fulfill({ path: join(import.meta.dirname, "../../coding-tools/agent-usage/pages", file) });
  });
  await page.goto("http://127.0.0.1/");
  const frame = page.frameLocator("iframe");
  const folders = frame.getByRole("textbox", { name: "Folders: Fixture" });
  const interval = frame.getByLabel("Sync interval while this page is open");
  const button = (name: string) => frame.getByRole("button", { name, exact: true });
  await expect(folders).toHaveValue("/sample/original");
  await expect.poll(() => hub.polls).toBe(1);
  return { hub, frame, folders, interval, button };
}

test("folder drafts and selection survive sync polling and a refused write", async ({ page }) => {
  const { hub, frame, folders, button } = await usagePage(page);
  hub.running = true;
  await button("Sync now").click();
  await expect(button("Syncing…")).toBeDisabled();
  await folders.fill("/sample/draft");
  await folders.press("Shift+ArrowLeft");
  await page.clock.runFor(1000);
  await expect.poll(() => hub.polls).toBe(3);
  await expect(folders).toBeFocused();
  await expect(frame.getByText("Unsaved changes")).toBeVisible();
  await folders.press("x");
  await expect(folders).toHaveValue("/sample/drafx");
  hub.fail = "roots";
  await button("Use these folders").click();
  await expect(frame.getByText(/Store unavailable/)).toBeVisible();
  await expect(folders).toHaveValue("/sample/drafx");
  hub.fail = "";
  await button("Use these folders").click();
  await expect.poll(() => hub.roots).toEqual(["/sample/drafx"]);
  await expect(frame.getByText("Saved", { exact: true })).toBeVisible();
  await expect(frame.getByText(/Store unavailable/)).toHaveCount(0);
  await button("Use the defaults").click();
  await expect(folders).toHaveValue("");
  expect(hub.roots).toEqual([]);
});

test("an idle poll and a delayed settings refresh leave the active editor alone", async ({ page }) => {
  const { hub, folders, interval, button } = await usagePage(page);
  await folders.fill("/sample/draft");
  await page.clock.runFor(60000);
  await expect.poll(() => hub.polls).toBe(2);
  await expect(folders).toBeFocused();
  await expect(folders).toHaveValue("/sample/draft");

  let release = () => {};
  hub.delayRead = new Promise<void>((resolve) => {
    release = resolve;
  });
  hub.interval = 30;
  await button("Sync now").click();
  await expect.poll(() => hub.reads).toBe(2);
  await folders.press("End");
  await folders.press("x");
  release();
  await expect(interval).toHaveValue("30");
  await expect(folders).toBeFocused();
  await expect(folders).toHaveValue("/sample/draftx");
});

test("a failed status poll resumes without interaction and refreshes the report", async ({ page }) => {
  const { hub, frame, button } = await usagePage(page);
  hub.running = true;
  await button("Sync now").click();
  await expect(button("Syncing…")).toBeDisabled();
  hub.fail = "sync";
  await page.clock.runFor(1000);
  await expect(frame.getByText(/Store unavailable/)).toBeVisible();
  hub.fail = "";
  hub.running = false;
  const reads = hub.reads;
  await page.clock.runFor(30000);
  await expect(button("Sync now")).toBeEnabled();
  await expect.poll(() => hub.reads).toBeGreaterThan(reads);
  await expect(frame.getByText(/Store unavailable/)).toHaveCount(0);
});

test("interval errors survive successful reads until the next save", async ({ page }) => {
  const { hub, frame, interval, button } = await usagePage(page);
  hub.fail = "settings";
  await interval.selectOption("15");
  await expect.poll(() => hub.reads).toBeGreaterThan(1);
  await button("Sync now").click();
  await expect.poll(() => hub.reads).toBeGreaterThan(2);
  await expect(frame.getByText(/Store unavailable/)).toBeVisible();
  await expect(interval).toHaveValue("5");
  expect(hub.interval).toBe(5);
  hub.fail = "";
  await interval.selectOption("15");
  await expect.poll(() => hub.interval).toBe(15);
  await expect(frame.getByText(/Store unavailable/)).toHaveCount(0);
  await expect(interval).toHaveValue("15");
});

test("a pending status retry pauses while hidden and resumes once when visible", async ({ page }) => {
  const { hub, frame, button } = await usagePage(page);
  const hide = (hidden: boolean) =>
    frame.locator("body").evaluate((_, value) => {
      Object.defineProperty(document, "hidden", { value, configurable: true });
      document.dispatchEvent(new Event("visibilitychange"));
    }, hidden);
  hub.running = true;
  await button("Sync now").click();
  await expect(button("Syncing…")).toBeDisabled();
  hub.fail = "sync";
  await page.clock.runFor(1000);
  await expect(frame.getByText(/Store unavailable/)).toBeVisible();
  await hide(true);
  const polls = hub.polls;
  await page.clock.runFor(120000);
  expect(hub.polls).toBe(polls);
  hub.fail = "";
  hub.running = false;
  await hide(false);
  await expect(button("Sync now")).toBeEnabled();
  expect(hub.polls).toBe(polls + 1);
});
