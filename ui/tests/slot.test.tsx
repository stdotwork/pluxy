import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { act } from "preact/test-utils";
import { api, type Piece, type SlotReply, type SlotSuggestion } from "../kit/api";
import { Toasts } from "../kit/base/toasts";
import { type CoreEvent, createEventHub } from "../kit/events";
import { Slot } from "../kit/extensions/slot";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const hadHTMLElement = Object.getOwnPropertyDescriptor(globalThis, "HTMLElement");
const unmounts: (() => Promise<void>)[] = [];
beforeEach(() => {
  Object.defineProperty(globalThis, "HTMLElement", { configurable: true, value: FakeNode });
});
afterEach(async () => {
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
  for (const u of unmounts.splice(0)) await u();
  restoreDom();
  if (hadHTMLElement) Object.defineProperty(globalThis, "HTMLElement", hadHTMLElement);
  else Reflect.deleteProperty(globalThis, "HTMLElement");
});

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

const piece = (over: Partial<Piece> = {}): Piece => ({
  package: "pluxy/secret-guard",
  package_title: "Secret guard",
  id: "removed-today",
  title: "Secret guard",
  shape: "stat",
  source: "counter",
  refresh_seconds: 60,
  data: { value: 3, label: "keys removed today" },
  ...over,
});

const guard: SlotSuggestion = {
  id: "pluxy/secret-guard",
  title: "Secret guard",
  summary: "Removes API keys and access tokens from your requests before they leave this computer.",
  registry: "bundled",
  version: "0.1.0",
  sha256: "ab".repeat(32),
  tier: "bundled",
  permissions: [],
};

function world(
  replies: (SlotReply | "fails")[],
  prefs = new Map<string, string>(),
  gated = new Set<string>(),
) {
  const calls: Call[] = [];
  let read = 0;
  const stream: { on?: (e: CoreEvent) => void } = {};
  const host: Host = {
    call: async <T,>(method: Method, path: string, body?: unknown) => {
      calls.push({ method, path, body });
      if (method === "GET" && path.startsWith("/pieces?")) {
        const r = replies[Math.min(read, replies.length - 1)];
        read++;
        if (r === "fails")
          return { status: 500, error: { code: "internal", message: "core failed" } } as Reply<T>;
        return { status: 200, body: r } as Reply<T>;
      }
      if (method === "POST" && path === "/packages") {
        const sent = body as { id: string; version?: string; allow_unverified?: boolean };
        if (gated.has(sent.id) && !sent.allow_unverified) {
          const g = {
            id: sent.id,
            version: "0.1.0",
            source: { kind: "registry", registry: "bundled", id: sent.id },
            title: "Secret guard",
            kinds: ["rules", "piece"],
            permissions: [],
            sha256: "cd".repeat(32),
            tier: "unverified",
            notice: "It runs as you.",
          };
          const error = { code: "unverified", message: `${sent.id} is unverified` };
          return { status: 409, error, details: { error, gate: g } } as Reply<T>;
        }
        return {
          status: 201,
          body: {
            package: { id: sent.id, version: sent.version ?? "0.1.0", enabled: true, state: "active" },
          },
        } as Reply<T>;
      }
      return { status: 404, error: { code: "not_found", message: "no such call" } } as Reply<T>;
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: {
      get: (n) => prefs.get(n) ?? null,
      set: (n, v) => {
        if (v === null) prefs.delete(n);
        else prefs.set(n, v);
      },
    },
    features: new Set<Feature>(),
    events: (_types, on) => {
      stream.on = on;
      return () => {
        stream.on = undefined;
      };
    },
  };
  let changed = 0;
  const toasts = new Toasts({ set: () => 0, clear: () => {}, now: () => 0 });
  const kit = {
    toasts,
    host,
    api: api(host),
    unauthorized: () => {},
    extensionsChanged: () => {
      changed++;
    },
    events: createEventHub(host),
  } as Kit;
  const mount = async (
    tree: ComponentChildren = <Slot slot="home.card" title="From extensions" offerTitle="Add to Overview" />,
  ) => {
    const m = await mountIn(<KitContext.Provider value={kit}>{tree}</KitContext.Provider>);
    unmounts.push(m.unmount);
    return m;
  };
  const emit = async (event: Omit<CoreEvent, "id" | "at">) => {
    await act(async () => {
      stream.on?.({ id: 1, at: "2026-12-02T10:00:00Z", ...event });
    });
    await settle();
  };
  const click = async (node: FakeNode) => {
    await act(async () => {
      node.dispatchEvent(new Event("click"));
    });
    await settle();
  };
  return { calls, mount, emit, click, prefs, toasts, changed: () => changed, reads: () => read };
}

const parts = (root: FakeNode, name: string) => descend(root).filter((n) => attr(n, "data-part") === name);
const descend = (n: FakeNode): FakeNode[] => [n, ...n.childNodes.flatMap(descend)];
const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;

test("draws a piece's stat with its title, and no suggestions when the registry offers none", async () => {
  const w = world([{ slot: "home.card", pieces: [piece()], suggestions: [] }]);
  const m = await w.mount();
  expect(w.calls[0]?.path).toBe("/pieces?slot=home.card");
  const cards = parts(m.root, "piece");
  expect(cards).toHaveLength(1);
  expect(attr(cards[0] as FakeNode, "data-state")).toBe("ok");
  expect(m.text()).toContain("From extensions");
  expect(m.text()).toContain("3");
  expect(m.text()).toContain("keys removed today");
  expect(parts(m.root, "slot-suggestion")).toHaveLength(0);
});

test("a piece that sent bad data says so, and the other pieces still draw", async () => {
  const w = world([
    {
      slot: "home.card",
      pieces: [
        piece({
          package: "test/pieces",
          id: "broken",
          title: "Broken",
          bad: "items[0].tone must be one of …",
        }),
        piece({ id: "odd", data: { value: "three", label: "x" } }),
        piece(),
      ],
      suggestions: [],
    },
  ]);
  const m = await w.mount();
  const states = parts(m.root, "piece").map((n) => attr(n, "data-state"));
  expect(states).toEqual(["bad", "bad", "ok"]);
  const problems = parts(m.root, "piece-bad");
  expect(problems.map((p) => p.textContent)).toEqual([
    "Secret guard couldn't show this card. See why",
    "Secret guard couldn't show this card. See why",
  ]);
  expect(problems.map((p) => attr(all(p, "a")[0] as FakeNode, "href"))).toEqual([
    "#/extensions/test/pieces",
    "#/extensions/pluxy/secret-guard",
  ]);
  expect(m.text()).not.toContain("items[0].tone must be one of …");
  expect(m.text()).not.toContain("For the extension's author");
  expect(m.text()).toContain("3");
});

test("on the extension's own page a bad card says why, for its author", async () => {
  const w = world([
    {
      slot: "extension.detail",
      pieces: [
        piece({
          package: "test/pieces",
          id: "broken",
          title: "Broken",
          bad: "items[0].tone must be one of …",
        }),
        piece({ package: "test/pieces", id: "odd", data: { value: "three", label: "x" } }),
      ],
      suggestions: [],
    },
  ]);
  const m = await w.mount(
    <Slot slot="extension.detail" context={{ package: "test/pieces" }} suggest={false} />,
  );
  const problems = parts(m.root, "piece-bad");
  expect(problems).toHaveLength(2);
  expect(problems.every((p) => attr(p, "data-detail") !== undefined)).toBe(true);
  expect(m.text()).toContain("This card got data it can't show.");
  expect(m.text()).toContain(
    "pluxy left the card out and kept the page working. For the extension's author: items[0].tone must be one of …",
  );
  expect(m.text()).not.toContain("one of ….");
  expect(m.text()).toContain("For the extension's author: the data is not a stat.");
  expect(m.text()).not.toContain("couldn't show this card");
  expect(all(m.root, "a")).toHaveLength(0);
});

test("a piece whose program failed shows why, and keeps its last reading when it has one", async () => {
  const w = world([
    {
      slot: "home.card",
      pieces: [
        piece({
          id: "down",
          data: undefined,
          error: { code: "unavailable", message: "the program did not answer" },
        }),
        piece({ id: "late", error: { code: "unavailable", message: "timed out" }, stale: true }),
      ],
      suggestions: [],
    },
  ]);
  const m = await w.mount();
  expect(parts(m.root, "piece").map((n) => attr(n, "data-state"))).toEqual(["failed", "ok"]);
  expect(m.text()).toContain("pluxy could not read this piece: the program did not answer");
  expect(m.text()).toContain("Showing the last reading. timed out");
});

test("each shape draws", async () => {
  const w = world([
    {
      slot: "home.card",
      pieces: [
        piece({
          id: "m",
          shape: "meters",
          data: { items: [{ label: "5 hours", used_percent: 40, resets_at: 2_000_000_000 }] },
        }),
        piece({
          id: "l",
          shape: "list",
          data: { items: [{ title: "Running low", tone: "warn", href: "#/accounts" }] },
        }),
        piece({
          id: "c",
          shape: "chart",
          data: {
            kind: "bar",
            unit: "",
            series: [
              {
                label: "Keys removed",
                points: [
                  [1_764_633_600, 2],
                  [1_764_720_000, 0],
                  [1_764_806_400, 5],
                ],
              },
            ],
          },
        }),
        piece({ id: "a", shape: "annotations", data: { items: [{ label: "Removed", value: "2 keys" }] } }),
      ],
      suggestions: [],
    },
  ]);
  const m = await w.mount();
  expect(parts(m.root, "piece").map((n) => attr(n, "data-state"))).toEqual(["ok", "ok", "ok", "ok"]);
  expect(m.text()).toContain("40% used");
  expect(attr(all(m.root, "a").find((a) => a.textContent === "Running low") as FakeNode, "href")).toBe(
    "#/accounts",
  );
  const spans = (cls: string) => all(m.root, "span").filter((n) => attr(n, "class") === cls);
  expect(spans("pc-col-value").map((n) => n.textContent)).toEqual(["2", "0", "5"]);
  expect(spans("pc-col-bar").map((n) => attr(n, "data-zero") !== undefined)).toEqual([false, true, false]);
  expect(m.text()).toContain("2 keys");
});

test("a suggestion installs from its registry at the version shown, and the slot reads again", async () => {
  const w = world([
    { slot: "home.card", pieces: [], suggestions: [guard], more: 2 },
    { slot: "home.card", pieces: [piece()], suggestions: [] },
  ]);
  const m = await w.mount();
  expect(m.text()).toContain("Add to Overview");
  expect(m.text()).toContain("Comes with pluxy");
  expect(m.text()).toContain("2 more in Extensions");
  await w.click(button(m.root, "Install"));
  expect(w.calls.find((c) => c.method === "POST")?.body).toEqual({
    id: "pluxy/secret-guard",
    registry: "bundled",
    version: "0.1.0",
    enable: true,
  });
  expect(w.changed()).toBe(1);
  expect(parts(m.root, "piece")).toHaveLength(1);
  expect(parts(m.root, "slot-suggestion")).toHaveLength(0);
});

test("an unverified suggestion asks first, and installs bound to the release it showed", async () => {
  const w = world(
    [
      {
        slot: "home.card",
        pieces: [],
        suggestions: [{ ...guard, tier: "unverified", notice: "It runs as you." }],
      },
    ],
    new Map(),
    new Set(["pluxy/secret-guard"]),
  );
  const m = await w.mount();
  await w.click(button(m.root, "Install"));
  expect(w.calls.filter((c) => c.method === "POST").map((c) => c.body)).toEqual([
    { id: "pluxy/secret-guard", registry: "bundled", version: "0.1.0", enable: true },
  ]);
  expect(m.text()).toContain("Install Secret guard?");
  expect(m.text()).toContain("by pluxy · version 0.1.0 · from the list that comes with pluxy");
  expect(m.text()).toContain("No one pluxy trusts has checked this extension.");
  expect(m.text()).toContain("If you go ahead, it:");
  expect(m.text()).toContain("Runs as a program on this computer, as you.");
  expect(m.text()).not.toContain("No key pluxy trusts has vouched");
  expect(m.text()).not.toContain("It asks for");
  await w.click(button(m.root, "Install anyway"));
  expect(w.calls.filter((c) => c.method === "POST")[1]?.body).toEqual({
    id: "pluxy/secret-guard",
    registry: "bundled",
    version: "0.1.0",
    enable: true,
    allow_unverified: true,
    expect_sha256: "cd".repeat(32),
  });
});

test("when no registry can be read, no card is made up: only packages a registry offered are shown", async () => {
  const w = world([
    { slot: "home.card", pieces: [], suggestions_error: "bundled: no such file", registries_read: 0 },
  ]);
  const m = await w.mount();
  expect(parts(m.root, "slot-suggestion")).toHaveLength(0);
  expect(m.text()).not.toContain("Find in Extensions");
  expect(m.text()).not.toContain("pluxy could not read its extension lists");
  expect(parts(m.root, "slot")).toHaveLength(0);
});

test("every suggestion shown is a package the registry reply named", async () => {
  const w = world([{ slot: "home.card", pieces: [], suggestions: [guard], registries_read: 1 }]);
  const m = await w.mount();
  const shown = parts(m.root, "slot-suggestion").map((n) => attr(n, "data-package"));
  expect(shown).toEqual(["pluxy/secret-guard"]);
});

test("when one registry fails but another was read, nothing made up stands in", async () => {
  const w = world([
    { slot: "home.card", pieces: [], suggestions_error: "other: no such file", registries_read: 1 },
  ]);
  const m = await w.mount();
  expect(parts(m.root, "slot-suggestion")).toHaveLength(0);
  expect(m.text()).not.toContain("Find in Extensions");
});

test("pieces.changed for this slot reads it again; for another slot it does not", async () => {
  const w = world([
    { slot: "home.card", pieces: [], suggestions: [guard] },
    { slot: "home.card", pieces: [piece()], suggestions: [] },
  ]);
  const m = await w.mount();
  await w.emit({ type: "ready" });
  const before = w.reads();
  await w.emit({ type: "pieces.changed", data: { slots: ["usage.chart"] } });
  expect(w.reads()).toBe(before);
  await w.emit({ type: "pieces.changed", data: { slots: ["home.card", "extension.detail"] } });
  expect(w.reads()).toBe(before + 1);
  expect(parts(m.root, "piece")).toHaveLength(1);
});

test("hiding suggestions keeps the pieces and drops the greyed cards", async () => {
  const w = world([{ slot: "home.card", pieces: [piece()], suggestions: [guard] }]);
  const m = await w.mount();
  expect(parts(m.root, "slot-suggestion")).toHaveLength(1);
  await w.click(button(m.root, "Hide suggestions"));
  expect(parts(m.root, "slot-suggestion")).toHaveLength(0);
  expect(parts(m.root, "piece")).toHaveLength(1);
  expect(w.prefs.get("extension-suggestions")).toBe("hidden");
  const toast = w.toasts.list[0];
  expect(toast?.kind === "undo" && toast.body).toBe("Turn them back on in Settings › General.");
  await act(async () => {
    if (toast?.kind === "undo") toast.undo();
  });
  await settle();
  expect(parts(m.root, "slot-suggestion")).toHaveLength(1);
  expect(w.prefs.has("extension-suggestions")).toBe(false);
});

test("after hiding suggestions, a muted line links to Settings › General and offers Undo until the page closes", async () => {
  const w = world([{ slot: "home.card", pieces: [], suggestions: [guard] }]);
  const m = await w.mount();
  expect(parts(m.root, "slot-suggestion")).toHaveLength(1);
  await w.click(button(m.root, "Hide suggestions"));
  expect(parts(m.root, "slot-suggestion")).toHaveLength(0);
  const note = parts(m.root, "slot-hidden")[0];
  expect(note).toBeDefined();
  expect(note?.textContent).toContain("Suggestions hidden. Show them again in Settings › General.");
  const link = note && all(note, "a").find((a) => a.textContent === "Settings › General");
  expect(link && attr(link, "href")).toBe("#/settings/general");
  await w.click(button(m.root, "Undo"));
  expect(parts(m.root, "slot-hidden")).toHaveLength(0);
  expect(parts(m.root, "slot-suggestion")).toHaveLength(1);
  expect(w.prefs.has("extension-suggestions")).toBe(false);

  await w.click(button(m.root, "Hide suggestions"));
  expect(parts(m.root, "slot-hidden")).toHaveLength(1);
  await m.unmount();
  const reopened = await w.mount();
  expect(parts(reopened.root, "slot")).toHaveLength(0);
});

test("a slot never shows the pieces read for the place it showed before, even when the new read fails", async () => {
  const w = world([
    { slot: "extension.detail", pieces: [piece({ package: "acme/a", title: "From A" })] },
    "fails",
  ]);
  let pick: (pkg: string) => void = () => {};
  function Detail() {
    const [pkg, setPkg] = useState("acme/a");
    pick = setPkg;
    return <Slot slot="extension.detail" context={{ package: pkg }} suggest={false} />;
  }
  const m = await w.mount(<Detail />);
  expect(m.text()).toContain("From A");
  await act(async () => pick("acme/b"));
  await settle();
  expect(w.calls.at(-1)?.path).toBe("/pieces?slot=extension.detail&package=acme%2Fb");
  expect(m.text()).not.toContain("From A");
});

test("with core's events followed, a quota history piece is still read again at its refresh", async () => {
  jest.useFakeTimers();
  const history = piece({
    package: "pluxy/quota-history",
    package_title: "Quota history",
    id: "history",
    title: "Quota history",
    shape: "chart",
    source: "quota.history",
    refresh_seconds: 300,
    data: { kind: "line", unit: "%", series: [{ label: "5-hour", points: [[1_765_000_000, 10]] }] },
  });
  const meters = piece({ id: "m", source: "quota.account", shape: "meters", data: { items: [] } });
  for (const [shown, polls] of [
    [history, true],
    [meters, false],
  ] as const) {
    const w = world([{ slot: "account.detail", pieces: [shown], suggestions: [] }]);
    await w.mount(<Slot slot="account.detail" context={{ account: "a" }} title="From extensions" />);
    await w.emit({ type: "ready", data: {} });
    const before = w.reads();
    await act(async () => {
      jest.advanceTimersByTime(300_000);
    });
    await settle();
    expect({ source: shown.source, readAgain: w.reads() > before }).toEqual({
      source: shown.source,
      readAgain: polls,
    });
  }
  jest.useRealTimers();
});

test("without core's events, a slot holding a quota history piece is still read every minute", async () => {
  jest.useFakeTimers();
  const history = piece({
    package: "pluxy/quota-history",
    id: "history",
    shape: "chart",
    source: "quota.history",
    refresh_seconds: 300,
    data: { kind: "line", unit: "%", series: [{ label: "5-hour", points: [[1_765_000_000, 10]] }] },
  });
  const w = world([{ slot: "account.detail", pieces: [history], suggestions: [] }]);
  await w.mount(<Slot slot="account.detail" context={{ account: "a" }} title="From extensions" />);
  const before = w.reads();
  await act(async () => {
    jest.advanceTimersByTime(61_000);
  });
  await settle();
  expect(w.reads()).toBeGreaterThan(before);
});
