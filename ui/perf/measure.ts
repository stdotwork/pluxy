import { existsSync } from "node:fs";
import { type CDPSession, chromium, type Page } from "@playwright/test";

export interface Target {
  base: string;
  key: string;
  client_key: string;
}

export interface Loaded {
  shell_ms: number;
  usable_ms: number;
  requests: number;
  kilobytes: number;
  blocked_ms: number;
}

export interface Switch {
  page: string;
  frame_ms: number;
  ready_ms: number;
  longest_task_ms: number;
}

export interface Streaming {
  events: number;
  seconds: number;
  main_thread_ms_per_event: number;
  longest_task_ms: number;
  late_frames: number;
  api_calls: number;
  api_kilobytes: number;
}

export const PAGES = ["accounts", "routing", "requests", "usage", "tools", "devices", "extensions", "home"];

const SLOW_4G = { offline: false, latency: 150, downloadThroughput: 204_800, uploadThroughput: 93_750 };
const PHONE = { width: 390, height: 844 };
const PREINSTALLED = "/opt/pw-browsers/chromium";

const LOADING =
  '[aria-busy="true"], .home-skeleton, .skeleton-card, [data-part="skeleton"], [data-kind="loading"]';

const USABLE = '[data-part="home-map"]';

declare global {
  interface Window {
    perf: {
      tasks: { start: number; ms: number }[];
      frames: number[];
      watch: boolean;
      shell: number;
      usable: number;
    };
  }
}

export async function open(target: Target, slow: boolean, computers = 0) {
  const browser = await chromium.launch({
    executablePath: existsSync(PREINSTALLED) ? PREINSTALLED : undefined,
    args: ["--enable-precise-memory-info"],
  });
  const context = await browser.newContext({ viewport: slow ? PHONE : { width: 1440, height: 900 } });
  await context.addInitScript(
    ([key, loading, usable]) => {
      if (window !== window.top) return;
      localStorage.setItem("pluxy.key", key as string);
      window.perf = { tasks: [], frames: [], watch: false, shell: 0, usable: 0 };
      new PerformanceObserver((list) => {
        for (const e of list.getEntries()) window.perf.tasks.push({ start: e.startTime, ms: e.duration });
      }).observe({ type: "longtask", buffered: true });
      let last = 0;
      const frame = (at: number) => {
        if (window.perf.watch && last) window.perf.frames.push(at - last);
        last = at;
        if (!window.perf.shell && document.querySelector('nav, [data-part="shell"]'))
          window.perf.shell = performance.now();
        if (
          !window.perf.usable &&
          document.querySelector(usable as string) &&
          !document.querySelector(`main :is(${loading})`)
        )
          window.perf.usable = performance.now();
        requestAnimationFrame(frame);
      };
      requestAnimationFrame(frame);
    },
    [target.key, LOADING, USABLE],
  );
  if (computers > 0)
    await context.route("**/v0/management/devices", (route) => manyComputers(route, computers));
  const page = await context.newPage();
  const cdp = await context.newCDPSession(page);
  await cdp.send("Performance.enable");
  await cdp.send("Network.enable");
  if (slow) {
    await cdp.send("Network.emulateNetworkConditions", SLOW_4G);
    await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
  }
  return { browser, page, cdp };
}

async function manyComputers(route: Parameters<Parameters<Page["route"]>[1]>[0], count: number) {
  const reply = await route.fetch();
  const body = await reply.json();
  const at = new Date().toISOString();
  body.devices = Array.from({ length: count }, (_, i) => ({
    id: `computer-${i}`,
    name: `computer-${i}-with-a-rather-long-name`,
    os: ["darwin", "linux", "windows"][i % 3],
    version: "1.0.0",
    match: "abcd",
    linked_at: at,
    online: i % 4 !== 0,
    last_seen: at,
    requests: { last_hour: i * 3, today: i * 40 },
  }));
  await route.fulfill({ response: reply, json: body });
}

export const settled = (page: Page, timeout = 60_000) =>
  page.waitForFunction(
    (loading) => {
      const main = document.querySelector("main") ?? document.querySelector('[data-part="main"]');
      return !!main && main.textContent !== "" && !main.querySelector(loading);
    },
    LOADING,
    { polling: "raf", timeout },
  );

export async function firstLoad(target: Target, computers: number): Promise<Loaded> {
  const { browser, page, cdp } = await open(target, true, computers);
  let bytes = 0;
  let requests = 0;
  cdp.on("Network.loadingFinished", (e) => {
    bytes += e.encodedDataLength;
    requests++;
  });
  await page.goto(`${target.base}/panel/`, { waitUntil: "commit" });
  await page.waitForFunction(() => window.perf.usable > 0, undefined, { timeout: 60_000 });
  const { shell, usable } = await page.evaluate(() => window.perf);
  const at = { bytes, requests };
  const blocked = await page.evaluate(
    (until) =>
      window.perf.tasks.filter((t) => t.start < until).reduce((sum, t) => sum + Math.max(0, t.ms - 50), 0),
    usable,
  );
  await browser.close();
  return {
    shell_ms: Math.round(shell),
    usable_ms: Math.round(usable),
    requests: at.requests,
    kilobytes: Math.round(at.bytes / 1024),
    blocked_ms: Math.round(blocked),
  };
}

export async function switches(target: Target, computers: number, rounds = 2): Promise<Switch[]> {
  const { browser, page } = await open(target, true, computers);
  await page.goto(`${target.base}/panel/`);
  await settled(page);
  await page.waitForTimeout(3000);
  let last: Switch[] = [];
  for (let round = 0; round < rounds; round++) {
    last = [];
    for (const name of PAGES) {
      last.push(await switchTo(page, name));
      await page.waitForTimeout(600);
    }
  }
  await browser.close();
  return last;
}

async function switchTo(page: Page, name: string): Promise<Switch> {
  const start = await page.evaluate((to) => {
    window.perf.tasks = [];
    const from = performance.now();
    const before = document.querySelector("main .content")?.firstElementChild;
    location.hash = `#/${to}`;
    return new Promise<{ from: number; frame: number }>((done) => {
      const look = () => {
        const now = document.querySelector("main .content")?.firstElementChild;
        if (now === before && performance.now() - from < 5000) return requestAnimationFrame(look);
        requestAnimationFrame(() => done({ from, frame: performance.now() - from }));
      };
      requestAnimationFrame(look);
    });
  }, name);
  await settled(page);
  const end = await page.evaluate((from) => {
    const longest = Math.max(0, ...window.perf.tasks.map((t) => t.ms));
    return { ready: performance.now() - from, longest };
  }, start.from);
  return {
    page: name,
    frame_ms: Math.round(start.frame),
    ready_ms: Math.round(end.ready),
    longest_task_ms: Math.round(end.longest),
  };
}

const metric = async (cdp: CDPSession, name: string) =>
  (await cdp.send("Performance.getMetrics")).metrics.find((m) => m.name === name)?.value ?? 0;

export async function send(target: Target, model: string) {
  const r = await fetch(`${target.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${target.client_key}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
  });
  await r.arrayBuffer();
  return r.status;
}

export async function streaming(
  target: Target,
  at: string,
  options: { model: string; perSecond: number; seconds: number; slow: boolean; computers: number },
): Promise<Streaming> {
  const { browser, page, cdp } = await open(target, options.slow, options.computers);
  await page.goto(`${target.base}/panel/#/${at}`);
  await settled(page);
  await page.waitForTimeout(3000);
  let calls = 0;
  let bytes = 0;
  page.on("request", (r) => {
    if (r.url().includes("/v0/management/")) calls++;
  });
  cdp.on("Network.loadingFinished", (e) => {
    bytes += e.encodedDataLength;
  });
  const total = options.perSecond * options.seconds;
  const idle = await metric(cdp, "TaskDuration");
  await page.waitForTimeout(3000);
  const quiet = ((await metric(cdp, "TaskDuration")) - idle) / 3;
  calls = 0;
  bytes = 0;
  await page.evaluate(() => {
    window.perf.tasks = [];
    window.perf.frames = [];
    window.perf.watch = true;
  });
  const before = await metric(cdp, "TaskDuration");
  const began = Date.now();
  const sent: Promise<number>[] = [];
  for (let i = 0; i < total; i++) {
    const due = began + (i * 1000) / options.perSecond;
    if (due > Date.now()) await new Promise((done) => setTimeout(done, due - Date.now()));
    sent.push(send(target, options.model));
  }
  await Promise.all(sent);
  await page.waitForTimeout(1500);
  const seconds = (Date.now() - began) / 1000;
  const spent = (await metric(cdp, "TaskDuration")) - before - quiet * seconds;
  const seen = await page.evaluate(() => {
    window.perf.watch = false;
    return {
      longest: Math.max(0, ...window.perf.tasks.map((t) => t.ms)),
      late: window.perf.frames.filter((ms) => ms > 34).length,
    };
  });
  await browser.close();
  return {
    events: total,
    seconds: Math.round(seconds),
    main_thread_ms_per_event: Math.round((spent * 1000 * 10) / total) / 10,
    longest_task_ms: Math.round(seen.longest),
    late_frames: seen.late,
    api_calls: calls,
    api_kilobytes: Math.round(bytes / 1024),
  };
}

export async function heap(cdp: CDPSession): Promise<number> {
  await cdp.send("HeapProfiler.collectGarbage");
  return Math.round(((await metric(cdp, "JSHeapUsedSize")) / 1024 / 1024) * 10) / 10;
}
