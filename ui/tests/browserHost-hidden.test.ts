import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import { createEventHub, type EventSignal, LAST_RETRY_MS } from "../kit/events";
import { browserHost, HIDDEN_STREAM_MS } from "../panel/browserHost";

const globals = ["window", "document", "fetch"] as const;
const originals = globals.map((name) => [name, Object.getOwnPropertyDescriptor(globalThis, name)] as const);

beforeEach(() => {
  jest.useFakeTimers();
});
afterEach(() => {
  jest.clearAllTimers();
  jest.useRealTimers();
  for (const [name, original] of originals) {
    if (original) Object.defineProperty(globalThis, name, original);
    else Reflect.deleteProperty(globalThis, name);
  }
});

const define = (name: (typeof globals)[number], value: unknown) =>
  Object.defineProperty(globalThis, name, { configurable: true, writable: true, value });

async function settle() {
  for (let i = 0; i < 50; i++) await Promise.resolve();
}

interface Stream {
  open: boolean;
  send(type: string): Promise<void>;
  cut(): Promise<void>;
}

function panelTab(visibilityState: "visible" | "hidden" = "visible") {
  const document = Object.assign(new EventTarget(), { visibilityState });
  const storage = { getItem: () => "k1", setItem() {}, removeItem() {} };
  define("document", document);
  define(
    "window",
    Object.assign(new EventTarget(), {
      localStorage: storage,
      sessionStorage: storage,
      location: { origin: "http://core.test:8400" },
    }),
  );
  const streams: Stream[] = [];
  const core = { answers: true };
  define("fetch", async (_url: string, init: RequestInit) => {
    if (!core.answers) throw new TypeError("offline");
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        controller = c;
      },
    });
    const stream: Stream = {
      open: true,
      async send(type) {
        const data = JSON.stringify({ id: 1, type, at: "2026-12-01T10:00:00Z" });
        controller.enqueue(new TextEncoder().encode(`id: 1\nevent: ${type}\ndata: ${data}\n\n`));
        await settle();
      },
      async cut() {
        stream.open = false;
        controller.close();
        await settle();
      },
    };
    init.signal?.addEventListener("abort", () => {
      if (!stream.open) return;
      stream.open = false;
      controller.error(new DOMException("aborted", "AbortError"));
    });
    streams.push(stream);
    return new Response(body, { status: 200 });
  });
  const heard: boolean[] = [];
  const signals: EventSignal["kind"][] = [];
  const following: boolean[] = [];
  const hub = createEventHub(browserHost({ heard: (answered) => heard.push(answered) }));
  const leave = hub.subscribe(
    ["package.changed"],
    (signal) => signals.push(signal.kind),
    (live) => following.push(live),
  );
  return {
    streams,
    core,
    heard,
    signals,
    following,
    leave,
    async turn(state: "visible" | "hidden") {
      document.visibilityState = state;
      document.dispatchEvent(new Event("visibilitychange"));
      await settle();
    },
    async wait(ms: number) {
      jest.advanceTimersByTime(ms);
      await settle();
    },
  };
}

async function followingTab() {
  const tab = panelTab();
  await settle();
  await tab.streams[0]?.send("ready");
  expect(tab.following).toEqual([false, true]);
  expect(tab.signals).toEqual(["resync"]);
  return tab;
}

test("a tab hidden for the delay closes its stream, and neither reports a loss nor retries", async () => {
  const tab = await followingTab();
  await tab.turn("hidden");
  await tab.wait(HIDDEN_STREAM_MS - 1);
  expect(tab.streams[0]?.open).toBe(true);
  await tab.wait(1);
  expect(tab.streams[0]?.open).toBe(false);
  await tab.wait(LAST_RETRY_MS * 10);
  expect(tab.streams).toHaveLength(1);
  expect(tab.following).toEqual([false, true]);
  expect(tab.heard).toEqual([true]);
  expect(tab.signals).toEqual(["resync"]);
});

test("a tab shown again opens one stream at once, and catches up when core answers", async () => {
  const tab = await followingTab();
  await tab.turn("hidden");
  await tab.wait(HIDDEN_STREAM_MS);
  await tab.turn("visible");
  expect(tab.streams.map((s) => s.open)).toEqual([false, true]);
  await tab.streams[1]?.send("ready");
  await tab.streams[1]?.send("package.changed");
  expect(tab.signals).toEqual(["resync", "resync", "event"]);
  expect(tab.following).toEqual([false, true]);
});

test("a tab shown before the delay keeps its stream, and hiding it again starts the delay anew", async () => {
  const tab = await followingTab();
  await tab.turn("hidden");
  await tab.wait(HIDDEN_STREAM_MS - 1);
  await tab.turn("visible");
  await tab.wait(HIDDEN_STREAM_MS * 2);
  await tab.turn("hidden");
  await tab.wait(HIDDEN_STREAM_MS - 1);
  await tab.streams[0]?.send("package.changed");
  expect(tab.streams.map((s) => s.open)).toEqual([true]);
  expect(tab.signals).toEqual(["resync", "event"]);
});

test("a tab opened in the background opens its stream when it is first shown", async () => {
  const tab = panelTab("hidden");
  await tab.wait(HIDDEN_STREAM_MS * 2);
  expect(tab.streams).toHaveLength(0);
  await tab.turn("visible");
  await tab.streams[0]?.send("ready");
  expect(tab.streams).toHaveLength(1);
  expect(tab.following).toEqual([false, true]);
});

test("a stream lost while the tab is hidden opens again only when the tab is shown", async () => {
  const tab = await followingTab();
  await tab.turn("hidden");
  await tab.streams[0]?.cut();
  expect(tab.following).toEqual([false, true, false]);
  await tab.wait(LAST_RETRY_MS * 10);
  expect(tab.streams).toHaveLength(1);
  await tab.turn("visible");
  expect(tab.streams.map((s) => s.open)).toEqual([false, true]);
});

test("a core that is gone when the tab is shown again is a lost connection, and is retried", async () => {
  const tab = await followingTab();
  await tab.turn("hidden");
  await tab.wait(HIDDEN_STREAM_MS);
  tab.core.answers = false;
  await tab.turn("visible");
  expect(tab.following).toEqual([false, true, false]);
  expect(tab.heard).toEqual([true, false]);
  tab.core.answers = true;
  await tab.wait(LAST_RETRY_MS);
  await tab.streams[1]?.send("ready");
  expect(tab.following).toEqual([false, true, false, true]);
});

test("a listener that left stays gone when the tab is hidden and shown", async () => {
  const tab = await followingTab();
  tab.leave();
  expect(tab.streams[0]?.open).toBe(false);
  await tab.turn("hidden");
  await tab.wait(HIDDEN_STREAM_MS);
  await tab.turn("visible");
  expect(tab.streams).toHaveLength(1);
});
