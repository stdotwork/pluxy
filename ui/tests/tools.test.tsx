import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api, type ClientKey, type Setup, type SetupClient } from "../kit/api";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { CallOptions, Feature, Host, Method, Reply } from "../kit/host";
import {
  ConnectButtons,
  ROW_NOTE_MS,
  Steps,
  type ToolsOptions,
  ToolsPage,
  useMadeKeys,
} from "../kit/pages/tools";
import { agentToolsOf, toolKeyName } from "../kit/pages/tools.helpers";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { REFRESH_WAIT_MS } from "../kit/refresh";
import { clockText } from "../kit/time";
import { ComputerContext, type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, fakeWindow, mountIn, restoreDom, settle, untilTheNextAct } from "./fakeDom";
import { RefreshFrame } from "./refreshFrame";

afterEach(() => {
  restoreDom();
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
});
const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
});
beforeEach(() => {
  unmounts.length = 0;
});

const client = (id: string, name: string, more: Partial<SetupClient> = {}): SetupClient => ({
  id,
  name,
  installed: true,
  version: "1.2.3",
  config: `~/.${id}/settings.json`,
  state: "not-configured",
  ...more,
});

const CLAUDE = client("claude-code", "Claude Code");
const CODEX = client("codex", "Codex");
const GONE = client("opencode", "OpenCode", { installed: false });
const DESKTOP = client("claude-desktop", "Claude Desktop", { state: "unchecked" });

const SCANNED = "2026-11-20T10:00:00Z";

interface Call {
  method: Method;
  path: string;
  body?: unknown;
  ifMatch?: string;
}

function world(
  init: {
    clients?: SetupClient[];
    keys?: ClientKey[];
    accounts?: number;
    setup?: (call: Call) => Reply<unknown> | undefined;
    scan?: (call: Call) => Reply<unknown> | undefined;
    make?: (call: Call) => Reply<unknown> | undefined;
    rename?: (call: Call) => Reply<unknown> | undefined;
    remove?: (call: Call) => Reply<unknown> | undefined;
    connect?: (call: Call) => Reply<unknown> | undefined;
    agentTools?: (call: Call) => Reply<unknown> | undefined;
    update?: (call: Call) => Reply<unknown> | undefined;
    test?: (call: Call) => Reply<unknown> | undefined;
    events?: unknown[];
    used?: Record<string, number>;
    scanned?: boolean;
    models?: string[];
    groups?: { extension: string; models: string[] }[];
    versioned?: boolean;
  } = {},
) {
  const calls: Call[] = [];
  const keys: ClientKey[] = init.keys ?? [{ id: "key-a", masked: "sk-***48" }];
  let made = 0;
  let version = 1;
  const etag = () => `"k${version}"`;
  const stale = (call: Call): Reply<unknown> | undefined =>
    init.versioned && call.ifMatch !== etag()
      ? { status: 412, error: { code: "precondition_failed", message: "the keys changed" }, etag: etag() }
      : undefined;
  const setup = (scanning: boolean): Setup => ({
    first_run: false,
    scanning,
    scanned_at: init.scanned === false ? undefined : SCANNED,
    found: {
      clients: init.clients ?? [CLAUDE, CODEX, GONE],
      sign_ins: [],
      imports: [],
      core: { listen: "127.0.0.1:8317", reachable_from_network: false },
    },
    picks: [],
    pools: [],
    skipped: [],
  });
  const answer = (call: Call): Reply<unknown> => {
    calls.push(call);
    const { method, path } = call;
    if (method === "GET" && path === "/setup")
      return init.setup?.(call) ?? { status: 200, body: setup(false) };
    if (method === "POST" && path === "/setup/scan")
      return init.scan?.(call) ?? { status: 200, body: setup(false) };
    if (method === "POST" && /^\/setup\/clients\/[^/]+\/(connect|disconnect)$/.test(path)) {
      return init.connect?.(call) ?? { status: 404, error: { code: "not_found", message: "no such call" } };
    }
    if (method === "POST" && /^\/setup\/clients\/[^/]+\/agent-tools$/.test(path)) {
      return (
        init.agentTools?.(call) ?? { status: 404, error: { code: "not_found", message: "no such call" } }
      );
    }
    if (method === "POST" && /^\/setup\/clients\/[^/]+\/update(\/\w+)?$/.test(path)) {
      return init.update?.(call) ?? { status: 404, error: { code: "not_found", message: "no such call" } };
    }
    if (method === "POST" && /^\/setup\/clients\/[^/]+\/test$/.test(path)) {
      return init.test?.(call) ?? { status: 404, error: { code: "not_found", message: "no such call" } };
    }
    if (method === "GET" && path.startsWith("/setup/clients/")) {
      const id = path.split("/")[3] ?? "";
      if (!["claude-code", "codex", "opencode", "pi", "omp"].includes(id)) {
        return { status: 404, error: { code: "not_found", message: "no settings to paste" } };
      }
      const models = init.models ?? [];
      const asked = new URLSearchParams(path.split("?")[1] ?? "").get("model") || models[0];
      return {
        status: 200,
        body: {
          tool: id,
          name: id,
          base_url: "http://127.0.0.1:8317",
          key: "<client-key>",
          files: [
            {
              path: `~/.${id}/settings.json`,
              content: `{"url": "http://127.0.0.1:8317", "key": "<client-key>", "model": "${asked ?? "<model-id>"}"}`,
            },
          ],
          note: id === "codex" ? "Codex reads this at start." : undefined,
          model: asked,
          models,
          model_groups: init.groups,
        },
      };
    }
    if (method === "GET" && path === "/accounts") {
      return {
        status: 200,
        body: { accounts: Array.from({ length: init.accounts ?? 1 }, (_, i) => ({ id: `acc-${i}` })) },
      };
    }
    if (method === "GET" && path === "/client-keys") {
      return {
        status: 200,
        body: { keys: keys.map((k) => ({ ...k })) },
        ...(init.versioned && { etag: etag() }),
      };
    }
    if (method === "GET" && path.startsWith("/usage/events")) {
      return { status: 200, body: { events: init.events ?? [] } };
    }
    if (method === "GET" && path.startsWith("/usage")) {
      return {
        status: 200,
        body: {
          keys: Object.entries(init.used ?? {}).map(([name, total_requests]) => ({ name, total_requests })),
        },
      };
    }
    if (method === "POST" && path === "/client-keys") {
      const refused = init.make?.(call);
      if (refused) return refused;
      made++;
      const label = (call.body as { label?: string } | undefined)?.label;
      const key: ClientKey = { id: `key-${made}`, masked: `sk-***${made}${made}`, label };
      keys.push(key);
      return { status: 201, body: { key, value: `sk-secret-${made}` } };
    }
    if (method === "POST" && path.startsWith("/client-keys/") && path.endsWith("/reveal")) {
      const key = keys.find((k) => k.id === path.split("/")[2]);
      if (!key) return { status: 404, error: { code: "not_found", message: "no client key has this ID" } };
      return { status: 200, body: { key, value: `sk-shown-${key.id}` } };
    }
    if (method === "PATCH" && path.startsWith("/client-keys/")) {
      const refused = init.rename?.(call) ?? stale(call);
      if (refused) return refused;
      const key = keys.find((k) => k.id === path.split("/")[2]);
      if (key) key.label = (call.body as { label: string | null }).label ?? undefined;
      version++;
      return { status: 200, body: key };
    }
    if (method === "DELETE" && path.startsWith("/client-keys/")) {
      const refused = init.remove?.(call) ?? stale(call);
      if (refused) return refused;
      const at = keys.findIndex((k) => k.id === path.split("/")[2]);
      if (at < 0 && init.versioned) {
        return { status: 404, error: { code: "not_found", message: "no client key has this ID" } };
      }
      if (at >= 0) keys.splice(at, 1);
      version++;
      return { status: 204 };
    }
    return { status: 404, error: { code: "not_found", message: "no such call" } };
  };
  const prefs: [string, string | null][] = [];
  const stream: { on?: (event: CoreEvent) => void } = {};
  const host: Host = {
    call: async <T,>(method: Method, path: string, body?: unknown, options?: CallOptions) => {
      const reply = answer({ method, path, body, ifMatch: options?.ifMatch }) as Reply<T>;
      if (path === "/setup" || path === "/setup/scan") await untilTheNextAct();
      return reply;
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: (name, value) => void prefs.push([name, value]) },
    features: new Set<Feature>(["signOut"]),
    address: "http://127.0.0.1:8317",
    events: (_types, on) => {
      stream.on = on;
      return () => {
        stream.on = undefined;
      };
    },
  };
  const signedOut = { times: 0 };
  const kit = {
    host,
    api: api(host),
    unauthorized: () => {
      signedOut.times++;
    },
    extensionsChanged: () => {},
    events: createEventHub(host),
  } as Kit;
  const emit = async (event: Omit<CoreEvent, "id" | "at">) => {
    await act(async () => {
      stream.on?.({ id: 1, at: "2026-12-15T10:00:00Z", ...event });
    });
    await settle();
  };
  const mount = async (tree: ComponentChildren) => {
    const m = await mountIn(<KitContext.Provider value={kit}>{tree}</KitContext.Provider>);
    unmounts.push(m.unmount);
    for (let i = 0; i < 4; i++) await settle();
    return m;
  };
  const otherWriter = (change: (list: ClientKey[]) => void) => {
    change(keys);
    version++;
  };
  return { calls, keys, prefs, host, signedOut, mount, otherWriter, emit };
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const modelPicker = (root: FakeNode) =>
  all(root, "button").find(
    (b) =>
      attribute(b, "role") === "combobox" && attribute(b, "aria-label") === "Model Claude Code starts with",
  );
const modelOptions = (root: FakeNode) => descend(root).filter((n) => attribute(n, "role") === "option");
const optionLabel = (option: FakeNode) => all(option, "span")[1]?.textContent;
const withPart = (root: FakeNode, part: string) =>
  descend(root).filter((n) => attribute(n, "data-part") === part);
const rowOf = (root: FakeNode, tool: string) => {
  const row = withPart(root, "tool-row").find((r) => r.textContent.includes(tool));
  if (!row) throw new Error(`no row for ${tool}`);
  return row;
};
const keyRows = (root: FakeNode) => withPart(root, "tool-key");
const keyMenuButton = (row: FakeNode) => {
  const found = all(row, "button").find((b) => attribute(b, "aria-haspopup") === "menu");
  if (!found) throw new Error(`no menu button in ${row.textContent.slice(0, 200)}`);
  return found;
};
const openKeyMenu = async (row: FakeNode) => {
  await press(keyMenuButton(row));
};
const buttonIn = (root: FakeNode, label: string) => {
  const found = all(root, "button").find((b) => b.textContent === label);
  if (!found) throw new Error(`no button ${label} in ${root.textContent.slice(0, 200)}`);
  return found;
};
const hasButton = (root: FakeNode, label: string) => all(root, "button").some((b) => b.textContent === label);
const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
const type = async (input: FakeNode, value: string) => {
  input.value = value;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
};
const submit = async (form: FakeNode) => {
  await act(async () => {
    form.dispatchEvent(new Event("submit"));
  });
  await settle();
};
const posts = (calls: Call[]) => calls.filter((c) => c.method === "POST" && c.path === "/client-keys");
const preText = (root: FakeNode) =>
  descend(root)
    .filter((n) => n.localName === "pre")
    .map((n) => n.textContent)
    .join("\n");

test("the rows are connected tools first, then installed ones; the others wait under Not found", async () => {
  const w = world({ clients: [GONE, CLAUDE, client("pi", "Pi", { state: "configured" }), CODEX] });
  const m = await w.mount(<ToolsPage />);
  const names = withPart(m.root, "tool-row").map(
    (r) => descend(r).find((n) => attribute(n, "class") === "tool-name")?.textContent,
  );
  expect(names).toEqual(["Pi", "Claude Code", "Codex", "OpenCode"]);
  const other = descend(m.root).find((n) => n.localName === "details");
  expect(other?.textContent).toContain("Not found (1)");
  expect(other && attribute(other, "open")).toBeUndefined();
  expect(withPart(m.root, "tools-stats")).toHaveLength(0);
});

test("every tool row links to #/tools/<id> with its name, says what Connect changes, and keeps the action outside the link", async () => {
  const w = world({
    clients: [
      client("claude-code", "Claude Code", { can_connect: true, config: "~/.claude/settings.json" }),
      client("opencode", "OpenCode", { installed: false, config: "~/.config/opencode/opencode.json" }),
    ],
  });
  const m = await w.mount(<ToolsPage />);
  const claude = rowOf(m.root, "Claude Code");
  const claudeLink = all(claude, "a").find((a) => attribute(a, "class")?.includes("tools-row-link"));
  expect(claudeLink && attribute(claudeLink, "href")).toBe("#/tools/claude-code");
  expect(claudeLink && attribute(claudeLink, "aria-label")).toBe("Claude Code");
  expect(claudeLink && all(claudeLink, "button")).toHaveLength(0);
  expect(claudeLink?.textContent).not.toContain("~/.claude/settings.json");
  expect(claude.textContent).toContain("Connect changes ~/.claude/settings.json");
  expect(m.root.textContent?.split("Disconnect puts the file back")).toHaveLength(2);

  const openCode = rowOf(m.root, "OpenCode");
  const openCodeLink = all(openCode, "a").find((a) => attribute(a, "class")?.includes("tools-row-link"));
  expect(openCodeLink && attribute(openCodeLink, "href")).toBe("#/tools/opencode");
  expect(openCodeLink && attribute(openCodeLink, "aria-label")).toBe("OpenCode");
  expect(openCode.textContent).not.toContain("~/.config/opencode/opencode.json");
});

test("manual setup offers the guide and all three APIs without making or revealing a key", async () => {
  const w = world();
  const m = await w.mount(<ToolsPage />);
  const manual = withPart(m.root, "tools-another")[0] as FakeNode;
  expect(manual.textContent).toContain("Manual setup");
  expect(manual.textContent).toContain("http://127.0.0.1:8317/v1");
  for (const api of ["OpenAI", "Claude", "Gemini"]) expect(manual.textContent).toContain(api);
  const guide = all(manual, "a").find((a) => a.textContent === "Setup guide");
  expect(guide && attribute(guide, "href")).toBe("#/tools/other");
  expect(w.calls.filter((c) => c.method === "POST" && c.path.startsWith("/client-keys"))).toHaveLength(0);
});

test("every state shows its short status sentence and tone dot", async () => {
  const w = world({
    clients: [
      client("pi", "Pi", { state: "configured" }),
      client("claude-code", "Claude Code", { state: "not-configured" }),
      client("codex", "Codex", { state: "needs-update" }),
      client("omp", "Oh My Pi", { state: "refused" }),
      client("opencode", "OpenCode", { installed: false }),
      client("claude-desktop", "Claude Desktop", { state: "unchecked" }),
    ],
  });
  const m = await w.mount(<ToolsPage />);
  const check = (name: string, status: string, tone: string) => {
    const row = rowOf(m.root, name);
    expect(row.textContent).toContain(status);
    const dot = descend(row).find((n) => attribute(n, "class") === "tools-status-dot");
    expect(dot && attribute(dot, "data-tone")).toBe(tone);
  };
  check("Pi", "Connected", "ok");
  expect(rowOf(m.root, "Pi").textContent).toContain("Managed outside pluxy");
  check("Claude Code", "Not connected", "muted");
  check("Codex", "Points at another address", "warn");
  check("Oh My Pi", "pluxy can't change its settings", "danger");
  expect(rowOf(m.root, "Oh My Pi").textContent).toContain(
    "pluxy could not read or change ~/.omp/settings.json.",
  );
  check("OpenCode", "Not installed", "muted");
  check("Claude Desktop", "pluxy can't see how it's set up", "muted");
});

test("with no tool installed it keeps Not found closed and offers manual setup", async () => {
  const w = world({ clients: [GONE] });
  const m = await w.mount(<ToolsPage />);
  expect(m.text()).toContain("No coding tools found.");
  const other = descend(m.root).find((n) => n.localName === "details");
  expect(other && attribute(other, "open")).toBeUndefined();
  expect(m.text()).toContain("Manual setup");
  expect(other?.textContent).toContain("Not found (1)");
});

test("a tool that is not installed reads Not installed and its row has no button, even when pluxy cannot read its settings", async () => {
  const w = world({
    clients: [GONE, client("hermes", "Hermes Agent", { installed: false, state: "unchecked" })],
  });
  const m = await w.mount(<ToolsPage />);
  for (const name of ["OpenCode", "Hermes Agent"]) {
    const row = rowOf(m.root, name);
    expect(row.textContent).toContain("Not installed");
    expect(row.textContent).not.toContain("pluxy can't see how it's set up");
    expect(
      descend(row).filter((n) => n.localName === "button" || attribute(n, "data-part") === "button"),
    ).toHaveLength(0);
  }
});

test("a pluxy that has no scan shows one line, and keys still show", async () => {
  const w = world({ setup: () => ({ status: 404, error: { code: "not_found", message: "no such call" } }) });
  const m = await w.mount(<ToolsPage />);
  expect(m.text()).toContain(
    "This pluxy cannot look for coding tools. For the address and a key to put in your tool's settings, open Another tool.",
  );
  const another = all(m.root, "a").find((a) => a.textContent === "Another tool");
  expect(another && attribute(another, "href")).toBe("#/tools/other");
  expect(m.text()).not.toContain("Point a tool at pluxy");
  expect(keyRows(m.root)).toHaveLength(1);
  expect(withPart(m.root, "tool-row")).toHaveLength(0);
  expect(hasButton(m.root, "Try again")).toBe(false);
});

test("the first scan runs once when pluxy never scanned, and a running scan is read again every second", async () => {
  jest.useFakeTimers();
  let reads = 0;
  const w = world({
    scanned: false,
    setup: () => {
      reads++;
      const done = reads > 2;
      return {
        status: 200,
        body: {
          first_run: false,
          scanning: !done,
          scanned_at: done ? SCANNED : undefined,
          found: {
            clients: done ? [CLAUDE] : [],
            sign_ins: [],
            imports: [],
            core: { listen: "127.0.0.1:8317", reachable_from_network: false },
          },
          picks: [],
        },
      };
    },
  });
  const m = await w.mount(<ToolsPage />);
  expect(m.text()).toContain("Looking for coding tools…");
  expect(w.calls.filter((c) => c.path === "/setup/scan")).toHaveLength(0);
  const tick = async (ms: number) => {
    await act(async () => {
      jest.advanceTimersByTime(ms);
      for (let i = 0; i < 20; i++) await Promise.resolve();
    });
  };
  await tick(999);
  expect(reads).toBe(1);
  const until = async (count: number) => {
    for (let i = 0; i < 40 && reads < count; i++) await tick(100);
  };
  await until(2);
  expect(reads).toBe(2);
  expect(m.text()).toContain("Looking for coding tools…");
  await until(3);
  await settle();
  expect(reads).toBe(3);
  expect(m.text()).toContain("Claude Code");
  await tick(5000);
  expect(reads).toBe(3);
});

test("a pluxy that never scanned is asked to scan once", async () => {
  jest.useFakeTimers();
  const w = world({
    scanned: false,
    setup: () => ({
      status: 200,
      body: {
        first_run: false,
        scanning: false,
        found: {
          clients: [],
          sign_ins: [],
          imports: [],
          core: { listen: "127.0.0.1:8317", reachable_from_network: false },
        },
        picks: [],
      },
    }),
  });
  await w.mount(<ToolsPage />);
  expect(w.calls.filter((c) => c.path === "/setup/scan")).toHaveLength(1);
});

const KEPT_SCAN = "2026-11-19T09:00:00Z";
const pointed = (state: SetupClient["state"], more: Partial<Setup> = {}): Reply<unknown> => ({
  status: 200,
  body: {
    first_run: false,
    scanning: false,
    scanned_at: SCANNED,
    found: {
      clients: [client("claude-code", "Claude Code", { state, connected_by_pluxy: true })],
      sign_ins: [],
      imports: [],
      core: { listen: "127.0.0.1:8317", reachable_from_network: false },
    },
    picks: [],
    ...more,
  },
});

test("a tool reads Checking… until pluxy has looked again, never the state a kept scan gave it", async () => {
  jest.useFakeTimers();
  let looked = false;
  const w: ReturnType<typeof world> = world({
    setup: () =>
      looked
        ? pointed("needs-update")
        : pointed("configured", {
            scanned_at: KEPT_SCAN,
            scanning: w.calls.some((c) => c.path === "/setup/scan"),
          }),
  });
  const m = await w.mount(<ToolsPage />);
  expect(w.calls.filter((c) => c.path === "/setup/scan")).toHaveLength(1);
  expect(rowOf(m.root, "Claude Code").textContent).toContain("Checking…");
  expect(m.text()).not.toContain("Connected");
  looked = true;
  await act(async () => {
    jest.advanceTimersByTime(1100);
  });
  for (let i = 0; i < 4; i++) await settle();
  expect(rowOf(m.root, "Claude Code").textContent).toContain("Points at another address");
  expect(m.text()).not.toContain("Checking…");
  expect(w.calls.filter((c) => c.path === "/setup/scan")).toHaveLength(1);
});

test("a look that does not end stops saying Checking…, says when the states were read, and recovers", async () => {
  jest.useFakeTimers();
  let looked = false;
  const w: ReturnType<typeof world> = world({
    setup: () =>
      looked ? pointed("needs-update") : pointed("configured", { scanned_at: KEPT_SCAN, scanning: true }),
    scan: () => pointed("configured", { scanned_at: KEPT_SCAN, scanning: true }),
  });
  const m = await w.mount(<ToolsPage />);
  const wait = async (ms: number) => {
    for (let gone = 0; gone < ms; gone += 500) {
      await act(async () => {
        jest.advanceTimersByTime(500);
        for (let i = 0; i < 20; i++) await Promise.resolve();
      });
    }
  };
  const notices = () => descend(m.root).filter((n) => attribute(n, "class") === "stale-notice");
  await wait(REFRESH_WAIT_MS - 1_000);
  expect(rowOf(m.root, "Claude Code").textContent).toContain("Checking…");
  expect(notices()).toHaveLength(0);
  await wait(2_000);
  expect(m.text()).not.toContain("Checking…");
  expect(notices()).toHaveLength(1);
  expect(notices()[0]?.textContent).toContain(clockText(Date.parse(KEPT_SCAN), Date.now()));
  await press(buttonIn(notices()[0] as FakeNode, "Try again"));
  await wait(1_000);
  expect(w.calls.filter((c) => c.path === "/setup/scan")).toHaveLength(1);
  expect(notices()).toHaveLength(1);
  looked = true;
  await wait(2_000);
  expect(notices()).toHaveLength(0);
  expect(rowOf(m.root, "Claude Code").textContent).toContain("Points at another address");
});

test("when pluxy cannot look again the kept states show with one line that says when they were read", async () => {
  const w = world({
    setup: () => pointed("configured", { scanned_at: KEPT_SCAN }),
    scan: () => ({ status: 500, error: { code: "internal", message: "the scan broke" } }),
  });
  const m = await w.mount(<ToolsPage />);
  expect(rowOf(m.root, "Claude Code").textContent).toContain("Connected");
  const notices = descend(m.root).filter((n) => attribute(n, "class") === "stale-notice");
  expect(notices).toHaveLength(1);
  expect(notices[0]?.textContent).toContain(clockText(Date.parse(KEPT_SCAN), Date.now()));
});

test("Refresh scans again, then reads the keys and the week's use again, and tells the host", async () => {
  let told = 0;
  const w = world();
  const m = await w.mount(
    <RefreshFrame>
      <ToolsPage options={{ onRefresh: () => told++ }} />
    </RefreshFrame>,
  );
  const before = w.calls.length;
  await press(buttonIn(m.root, "Refresh"));
  const after = w.calls.slice(before).map((c) => `${c.method} ${c.path}`);
  expect(after).toContain("POST /setup/scan");
  expect(after).toContain("GET /client-keys");
  expect(after.some((c) => c.startsWith("GET /usage"))).toBe(true);
  for (let i = 0; i < 100 && told === 0; i++) await Bun.sleep(10);
  expect(told).toBe(1);
});

test("the section head says the tools were found on the computer pluxy runs on when it runs elsewhere", async () => {
  const w = world();
  const here = await w.mount(<ToolsPage />);
  const heading = (root: FakeNode) => all(withPart(root, "tools-scope")[0] as FakeNode, "h2")[0]?.textContent;
  expect(heading(here.root)).toBe("This computer");
  const away = await w.mount(<ToolsPage options={{ isRemote: true }} />);
  expect(heading(away.root)).toBe("The computer pluxy runs on");
});

test("no account: a warning with a link to add one", async () => {
  const w = world({ accounts: 0 });
  const m = await w.mount(<ToolsPage />);
  expect(m.text()).toContain("pluxy has no accounts yet, so a coding tool you set up here will get errors.");
  const link = all(m.root, "a").find((a) => a.textContent === "Add an account");
  expect(link && attribute(link, "href")).toBe("#/add-account");
  const some = await world({ accounts: 2 }).mount(<ToolsPage />);
  expect(some.text()).not.toContain("pluxy has no accounts yet");
});

test("a host's toolAction replaces Set up on its row; the other rows keep Set up link", async () => {
  const w = world();
  const options: ToolsOptions = {
    toolAction: (c) => (c.id === "codex" ? <a href="#/codex">Open</a> : undefined),
  };
  const m = await w.mount(<ToolsPage options={options} />);
  expect(all(rowOf(m.root, "Codex"), "a").some((a) => a.textContent === "Open")).toBe(true);
  expect(all(rowOf(m.root, "Codex"), "a").some((a) => a.textContent === "Set up")).toBe(false);
  const setupLink = all(rowOf(m.root, "Claude Code"), "a").find((a) => a.textContent === "Set up");
  expect(setupLink && attribute(setupLink, "href")).toBe("#/tools/claude-code");
});

test("a tool with no text to paste says In the desktop app, with no button", async () => {
  const w = world({ clients: [CLAUDE, DESKTOP] });
  const m = await w.mount(<ToolsPage />);
  const row = rowOf(m.root, "Claude Desktop");
  expect(row.textContent).toContain("In the desktop app");
  expect(all(row, "button")).toHaveLength(0);
});

test("in the app (extraTools given) such a row reads Needs its add-on", async () => {
  const w = world({ clients: [CLAUDE] });
  const m = await w.mount(<ToolsPage options={{ extraTools: [DESKTOP] }} />);
  expect(rowOf(m.root, "Claude Desktop").textContent).toContain("Needs its add-on");
  expect(m.text()).not.toContain("are set up from the desktop app.");
});

test("a tool found but not readable reads pluxy can't see how it's set up, and is listed as installed, not under Not found", async () => {
  const w = world({ clients: [CLAUDE] });
  const m = await w.mount(
    <ToolsPage options={{ extraTools: [client("hermes", "Hermes Agent", { state: "unchecked" })] }} />,
  );
  expect(m.text()).not.toContain("Not found");
  expect(rowOf(m.root, "Hermes Agent").textContent).toContain("pluxy can't see how it's set up");
  const scanned = await world({ clients: [CLAUDE, DESKTOP] }).mount(<ToolsPage />);
  expect(scanned.text()).not.toContain("Not found");
  expect(rowOf(scanned.root, "Claude Desktop").textContent).toContain("pluxy can't see how it's set up");
});

test("without extraTools one line says three tools are set up from the app; localPages replace it", async () => {
  const w = world();
  const plain = await w.mount(<ToolsPage />);
  expect(plain.text()).toContain(
    "Claude Desktop, Grok Build and Hermes Agent are set up from the desktop app.",
  );
  const links = await w.mount(
    <ToolsPage
      options={{
        localPages: [
          { name: "Claude Code", page: "claude-code" },
          { name: "Codex", page: "codex" },
        ],
      }}
    />,
  );
  expect(links.text()).toContain("Set up a tool on this computer:");
  expect(links.text()).not.toContain("are set up from the desktop app.");
  expect(all(links.root, "a").filter((a) => attribute(a, "href") === "#/codex")).toHaveLength(1);
  const listed = await world({
    clients: [
      CLAUDE,
      DESKTOP,
      client("grok-build", "Grok Build", { state: "unchecked" }),
      client("hermes", "Hermes Agent", { state: "unchecked" }),
    ],
  }).mount(<ToolsPage />);
  expect(listed.text()).not.toContain("are set up from the desktop app.");
});

test("a host's notes get the tools the page lists and show above and under the list", async () => {
  const w = world({ clients: [CLAUDE, client("codex", "Codex", { installed: false })] });
  let seen: string[] = [];
  const m = await w.mount(
    <ToolsPage
      options={{
        notes: (clients) => {
          seen = clients.map((c) => c.id);
          return { above: <p>Above the list.</p>, below: <p>Under the list.</p> };
        },
      }}
    />,
  );
  expect(seen.sort()).toEqual(["claude-code", "codex"]);
  const text = m.text();
  expect(text.indexOf("Above the list.")).toBeLessThan(text.indexOf("Claude Code"));
  expect(text.indexOf("Under the list.")).toBeGreaterThan(text.indexOf("Not found"));
  expect((await w.mount(<ToolsPage />)).text()).not.toContain("the list.");
});

const CAN = client("claude-code", "Claude Code", { can_connect: true, config: "~/.claude/settings.json" });

test("each row offers the actions its state allows, and Test only once connected", async () => {
  const w = world({
    clients: [
      CAN,
      client("codex", "Codex", { can_connect: true, state: "not-configured" }),
      client("pi", "Pi", { can_connect: true, state: "configured", connected_by_pluxy: true }),
      client("omp", "Oh My Pi", { can_connect: true, state: "needs-update", connected_by_pluxy: true }),
      client("opencode", "OpenCode", { state: "not-configured" }),
      DESKTOP,
    ],
  });
  const m = await w.mount(<ToolsPage />);

  const claude = rowOf(m.root, "Claude Code");
  expect(all(claude, "button").map((b) => b.textContent)).toEqual(["Connect"]);
  expect(attribute(buttonIn(claude, "Connect"), "data-variant")).toBe("primary");
  expect(claude.textContent).not.toContain("Connect makes a key");

  const codex = rowOf(m.root, "Codex");
  expect(all(codex, "button").map((b) => b.textContent)).toEqual(["Connect"]);
  expect(attribute(buttonIn(codex, "Connect"), "data-variant")).toBe("secondary");

  const pi = rowOf(m.root, "Pi");
  expect(all(pi, "button").map((b) => b.textContent)).toEqual(["Test", "Disconnect"]);
  expect(attribute(buttonIn(pi, "Disconnect"), "data-variant")).toBe("secondary");

  const omp = rowOf(m.root, "Oh My Pi");
  expect(all(omp, "button").map((b) => b.textContent)).toEqual(["Connect again"]);

  const opencode = rowOf(m.root, "OpenCode");
  expect(all(opencode, "button")).toHaveLength(0);
  const setupLink = all(opencode, "a").find((a) => a.textContent === "Set up");
  expect(setupLink && attribute(setupLink, "href")).toBe("#/tools/opencode");

  const desktop = rowOf(m.root, "Claude Desktop");
  expect(all(desktop, "button")).toHaveLength(0);
  expect(desktop.textContent).toContain("In the desktop app");

  const app = await w.mount(<ToolsPage options={{ toolAction: () => <a href="#/claude-code">Open</a> }} />);
  expect(hasButton(rowOf(app.root, "Claude Code"), "Connect")).toBe(false);
});

test("Connect sends the row's name for the key, reads the tools and keys again, and offers Test and Undo", async () => {
  let connected = false;
  const w = world({
    clients: [CAN],
    connect: () => {
      connected = true;
      return {
        status: 200,
        body: {
          client: { ...CAN, state: "configured" },
          files: [{ path: "~/.claude/settings.json", change: "changed" }],
        },
      };
    },
    setup: () =>
      connected
        ? {
            status: 200,
            body: {
              first_run: false,
              scanning: false,
              scanned_at: SCANNED,
              found: {
                clients: [{ ...CAN, state: "configured", connected_by_pluxy: true }],
                sign_ins: [],
                imports: [],
                core: { listen: "127.0.0.1:8317", reachable_from_network: false },
              },
              picks: [],
            },
          }
        : undefined,
  });
  const m = await w.mount(<ToolsPage />);
  const before = w.calls.length;
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect"));
  await settle();
  const sent = w.calls.slice(before);
  expect(sent[0]).toEqual({
    method: "POST",
    path: "/setup/clients/claude-code/connect",
    body: { label: "Claude Code" },
  });
  expect(sent.some((c) => c.method === "GET" && c.path === "/setup")).toBe(true);
  expect(sent.some((c) => c.method === "GET" && c.path === "/client-keys")).toBe(true);
  const row = rowOf(m.root, "Claude Code");
  expect(row.textContent).toContain("Connected. Start Claude Code again so it reads the new settings.");
  expect(all(row, "button").map((b) => b.textContent)).toEqual(["Test", "Disconnect", "Undo"]);
});

test("one row at a time shows what Connect did, and a success goes away by itself while a failure stays", async () => {
  jest.useFakeTimers();
  const OTHER = client("opencode", "OpenCode", {
    can_connect: true,
    config: "~/.config/opencode/opencode.jsonc",
  });
  const w = world({
    clients: [CAN, OTHER],
    connect: (call) =>
      call.path.includes("/opencode/")
        ? { status: 422, error: { code: "refused", message: "opencode.jsonc is a link." } }
        : { status: 200, body: { client: { ...CAN, state: "configured" }, files: [] } },
  });
  const m = await w.mount(<ToolsPage />);
  const notesIn = (name: string) =>
    all(rowOf(m.root, name), "div").filter((d) => attribute(d, "data-part") === "tool-note");
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect"));
  expect(notesIn("Claude Code")).toHaveLength(1);
  await press(buttonIn(rowOf(m.root, "OpenCode"), "Connect"));
  expect(notesIn("Claude Code")).toHaveLength(0);
  expect(notesIn("OpenCode")).toHaveLength(1);
  await act(async () => {
    jest.advanceTimersByTime(ROW_NOTE_MS * 2);
  });
  await settle();
  expect(rowOf(m.root, "OpenCode").textContent).toContain(
    "Could not connect OpenCode. opencode.jsonc is a link.",
  );
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect"));
  expect(notesIn("OpenCode")).toHaveLength(0);
  expect(notesIn("Claude Code")).toHaveLength(1);
  await act(async () => {
    jest.advanceTimersByTime(ROW_NOTE_MS);
  });
  await settle();
  expect(notesIn("Claude Code")).toHaveLength(0);
});

test("a refused Connect says why under the row, and Disconnect says what it did to the file without Test it", async () => {
  const byPluxy = { ...CAN, state: "configured" as const, connected_by_pluxy: true };
  const refused = world({
    clients: [CAN],
    connect: () => ({ status: 422, error: { code: "refused", message: "~/.claude is a link." } }),
  });
  const m = await refused.mount(<ToolsPage />);
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect"));
  expect(rowOf(m.root, "Claude Code").textContent).toContain(
    "Could not connect Claude Code. ~/.claude is a link.",
  );
  expect(all(rowOf(m.root, "Claude Code"), "a").some((a) => a.textContent === "Test it")).toBe(false);

  for (const [change, says] of [
    ["restored", "Disconnected. ~/.claude/settings.json is back as it was."],
    [
      "merged",
      "Disconnected. pluxy took its settings out of ~/.claude/settings.json and kept the changes made since.",
    ],
    ["removed", "Disconnected. pluxy removed ~/.claude/settings.json, which it had made."],
  ] as const) {
    const w = world({
      clients: [byPluxy],
      connect: (call) => ({
        status: 200,
        body: {
          client: CAN,
          files: [{ path: "~/.claude/settings.json", change }],
          key_removed: call.path.endsWith("/disconnect"),
        },
      }),
    });
    const d = await w.mount(<ToolsPage />);
    await press(buttonIn(rowOf(d.root, "Claude Code"), "Disconnect"));
    expect(
      w.calls.some((c) => c.method === "POST" && c.path === "/setup/clients/claude-code/disconnect"),
    ).toBe(true);
    expect(rowOf(d.root, "Claude Code").textContent).toContain(says);
    expect(all(rowOf(d.root, "Claude Code"), "a").some((a) => a.textContent === "Test it")).toBe(false);
  }
});

test("a tool that needs an update and can be connected shows one Connect again button", async () => {
  const filled = (root: FakeNode) =>
    all(root, "button")
      .filter((b) => attribute(b, "data-variant") === "primary")
      .map((b) => b.textContent);
  const stale = { ...CAN, state: "needs-update" as const };
  const m = await world({ clients: [stale] }).mount(<ToolsPage />);
  expect(filled(m.root)).toEqual(["Connect again"]);
  expect(all(rowOf(m.root, "Claude Code"), "button").map((b) => b.textContent)).toEqual(["Connect again"]);
  const again = await world({ clients: [{ ...stale, connected_by_pluxy: true }] }).mount(<ToolsPage />);
  expect(filled(again.root)).toEqual(["Connect again"]);
  expect(all(rowOf(again.root, "Claude Code"), "button").map((b) => b.textContent)).toEqual([
    "Connect again",
  ]);
});

function StepsHost(props: { client: SetupClient; model?: string; onModel?: (m: string) => void }) {
  const made = useMadeKeys();
  return (
    <Steps client={props.client} made={made} model={props.model} onModel={props.onModel ?? (() => {})} />
  );
}

const CHANGES = {
  summary: [{ text: "Starting model: a → b", edited: true }, { text: "New models: c" }],
  changes: [
    {
      file: "~/.pi/settings.json",
      setting: "model",
      change: "changed" as const,
      from: "a",
      to: "b",
      edited: true,
    },
    { file: "~/.pi/settings.json", setting: "apiKey", change: "added" as const },
  ],
};
const PI = client("pi", "Pi", { state: "configured", connected_by_pluxy: true });
const OFFERED = { ...PI, update: { ...CHANGES, state: "offered" as const, plan: "p1" } };
const APPLIED = { ...PI, update: { ...CHANGES, state: "applied" as const, at: "2026-12-15T10:00:00Z" } };
const updateCalls = (calls: Call[]) =>
  calls.filter((c) => c.path.includes("/update")).map((c) => [c.path.split("/update")[1], c.body]);

test("an offered update says what changes and what the person changed; Update sends its plan and leaves Undo", async () => {
  const clients: SetupClient[] = [OFFERED];
  const w = world({
    clients,
    update: (call) => {
      clients[0] = call.path.endsWith("/undo")
        ? PI
        : { ...APPLIED, update: { ...APPLIED.update, seen: true } };
      return { status: 200, body: { client: clients[0], files: [] } };
    },
  });
  const m = await w.mount(<ToolsPage />);
  const row = () => rowOf(m.root, "Pi");
  expect(row().textContent).toContain("It asks first, because you changed some of them.");
  expect(row().textContent).toContain("Starting model: a → b · you changed this");
  expect(row().textContent).toContain("New models: c");
  expect(row().textContent).toContain("Show all 2 settings");
  await press(buttonIn(row(), "Update"));
  expect(updateCalls(w.calls)).toEqual([["", { plan: "p1" }]]);
  expect(row().textContent).toContain("Start Pi again so it reads them.");
  await press(buttonIn(row(), "Undo"));
  expect(updateCalls(w.calls)[1]).toEqual(["/undo", undefined]);
  expect(row().textContent).toContain("Pi has the settings it had before the update.");
  expect(withPart(m.root, "tool-update")).toHaveLength(0);
});

test("Keep mine keeps the settings, and an update refused as changed says why and shows the new offer", async () => {
  const clients: SetupClient[] = [OFFERED];
  const w = world({
    clients,
    update: (call) => {
      if (call.path.endsWith("/keep")) {
        clients[0] = PI;
        return { status: 200, body: { client: PI, files: [] } };
      }
      clients[0] = {
        ...OFFERED,
        update: { ...OFFERED.update, plan: "p2", summary: [{ text: "Starting model: z → b" }] },
      };
      return { status: 409, error: { code: "conflict", message: "look at them again" } };
    },
  });
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(rowOf(m.root, "Pi"), "Update"));
  expect(rowOf(m.root, "Pi").textContent).toContain("Could not update Pi. look at them again");
  expect(rowOf(m.root, "Pi").textContent).toContain("Starting model: z → b");
  await press(buttonIn(rowOf(m.root, "Pi"), "Keep mine"));
  expect(updateCalls(w.calls).at(-1)).toEqual(["/keep", undefined]);
  expect(rowOf(m.root, "Pi").textContent).toContain("Pi keeps your settings.");
  expect(withPart(m.root, "tool-update")).toHaveLength(0);
});

test("an update pluxy made by itself shows for one visit, and tells core it was shown", async () => {
  const clients: SetupClient[] = [APPLIED];
  const w = world({
    clients,
    update: () => {
      clients[0] = { ...APPLIED, update: { ...APPLIED.update, seen: true } };
      return { status: 200, body: { client: clients[0], files: [] } };
    },
  });
  const first = await w.mount(<ToolsPage />);
  await w.emit({ type: "client.changed", data: {} });
  expect(updateCalls(w.calls)).toEqual([["/seen", undefined]]);
  expect(rowOf(first.root, "Pi").textContent).toContain("pluxy updated Pi's settings");
  await first.unmount();
  unmounts.pop();
  const second = await w.mount(<ToolsPage />);
  expect(withPart(second.root, "tool-update")).toHaveLength(0);
  expect(updateCalls(w.calls)).toHaveLength(1);
});

test("Steps renders the three setup steps with file text and model placeholder", async () => {
  const w = world();
  const m = await w.mount(<StepsHost client={CLAUDE} />);
  expect(withPart(m.root, "tool-steps")).toHaveLength(1);
  expect(m.text()).toContain("Put this in ~/.claude-code/settings.json:");
  expect(m.text()).toContain("Make a key for Claude Code.");
  expect(m.text()).toContain("Start Claude Code again so it reads the new settings.");
  expect(m.text()).toContain(
    "If the file already has settings, add these lines to them instead of replacing the file.",
  );
  expect(m.text()).toContain("Make the key first, or replace <client-key> with a key you have.");
  expect(m.text()).toContain("Replace <model-id> with a model your accounts serve:");
  const models = all(m.root, "a").find((a) => a.textContent === "Models your tools can ask for");
  expect(models && attribute(models, "href")).toBe("#/models");
});

test("Steps offers the models pluxy serves with the best match chosen, and picking one asks for the text with it", async () => {
  const w = world({ models: ["fake-gpt-1", "fake-gpt-mini"] });
  let picked = "";
  const m = await w.mount(
    <StepsHost
      client={CLAUDE}
      onModel={(model) => {
        picked = model;
      }}
    />,
  );
  const pick = modelPicker(m.root);
  if (!pick) throw new Error("no model picker in the steps");
  expect(pick.textContent).toBe("fake-gpt-1");
  expect(m.text()).toContain("Model Claude Code starts with");
  expect(preText(m.root)).toContain('"model": "fake-gpt-1"');
  expect(m.text()).not.toContain("Replace <model-id>");
  await press(pick);
  expect(modelOptions(m.root).map((o) => [optionLabel(o), attribute(o, "aria-selected")])).toEqual([
    ["fake-gpt-1", "true"],
    ["fake-gpt-mini", "false"],
  ]);
  const mini = modelOptions(m.root).find((o) => optionLabel(o) === "fake-gpt-mini");
  if (!mini) throw new Error("no fake-gpt-mini option");
  await press(mini);
  expect(picked).toBe("fake-gpt-mini");
});

test("Steps with no model served says so and keeps the placeholder", async () => {
  const w = world({ models: [] });
  const m = await w.mount(<StepsHost client={CLAUDE} />);
  expect(modelPicker(m.root)).toBeUndefined();
  expect(m.text()).toContain(
    "pluxy serves no models yet, so the text below has <model-id> where a model goes.",
  );
  expect(preText(m.root)).toContain('"model": "<model-id>"');
});

test("Steps Make key sends the tool's name and puts the key in the text", async () => {
  const w = world();
  const m = await w.mount(<StepsHost client={CLAUDE} />);
  await press(buttonIn(m.root, "Make key"));
  expect(posts(w.calls).map((c) => c.body)).toEqual([{ label: "Claude Code" }]);
  expect(preText(m.root)).toContain("sk-secret-1");
  expect(preText(m.root)).not.toContain("<client-key>");
  expect(m.text()).toContain("Done. The key is in the text below.");
  expect(hasButton(m.root, "Make key")).toBe(false);
});

test("Steps Make key failure says why, and step 1 stays", async () => {
  const w = world({
    make: () => ({ status: 500, error: { code: "internal", message: "the settings file is read-only" } }),
  });
  const m = await w.mount(<StepsHost client={CLAUDE} />);
  await press(buttonIn(m.root, "Make key"));
  expect(m.text()).toContain("Could not make the key. the settings file is read-only");
  expect(hasButton(m.root, "Make key")).toBe(true);
  expect(preText(m.root)).toContain("<client-key>");
});

test("the key's value is never given to the host's prefs", async () => {
  const w = world();
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(buttonScope(m.root), "New key"));
  const name = all(buttonScope(m.root), "input")[0] as FakeNode;
  await type(name, "Laptop");
  await submit(all(m.root, "form")[0] as FakeNode);
  expect(m.text()).toContain("sk-secret-1");
  expect(JSON.stringify(w.prefs)).not.toContain("sk-secret");
  expect(w.prefs).toEqual([]);
});

const buttonScope = (root: FakeNode) => {
  const section = descend(root).find((n) => attribute(n, "aria-labelledby") === "tools-keys");
  if (!section) throw new Error("no Keys section");
  return section;
};

test("New key asks for a name, sends it, and shows the key", async () => {
  const w = world();
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(buttonScope(m.root), "New key"));
  const input = all(buttonScope(m.root), "input")[0] as FakeNode;
  expect(attribute(input, "placeholder")).toBe("e.g. Script on my laptop");
  await type(input, "Script on my laptop");
  await submit(all(m.root, "form")[0] as FakeNode);
  expect(posts(w.calls).map((c) => c.body)).toEqual([{ label: "Script on my laptop" }]);
  expect(withPart(m.root, "key-value").map((n) => n.textContent)).toEqual(["sk-secret-1"]);
  expect(
    keyRows(m.root)
      .map((r) => r.textContent)
      .some((t) => t.includes("Script on my laptop")),
  ).toBe(true);
  expect(all(m.root, "form")).toHaveLength(0);
});

const pick = async (root: FakeNode, label: string, option: string) => {
  const box = all(root, "button").find(
    (b) => attribute(b, "role") === "combobox" && attribute(b, "aria-label") === label,
  );
  if (!box) throw new Error(`no ${label}`);
  await press(box);
  const found = all(root, "div").find(
    (d) => attribute(d, "role") === "option" && d.textContent.startsWith(option),
  );
  if (!found) throw new Error(`no ${option} in ${label}`);
  await press(found);
};

test("a New key can stop working in a day", async () => {
  const w = world();
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(buttonScope(m.root), "New key"));
  await type(all(buttonScope(m.root), "input")[0] as FakeNode, "sam");
  await pick(m.root, "Stops working", "In 1 day");
  const before = Date.now();
  await submit(all(m.root, "form")[0] as FakeNode);
  const body = posts(w.calls)[0]?.body as { label: string; ends_at: string; accounts?: string[] };
  expect(body.label).toBe("sam");
  expect(body.accounts).toBeUndefined();
  expect(Math.abs(Date.parse(body.ends_at) - before - 86_400_000)).toBeLessThan(5_000);
});

test("a key ended without a recorded time stays ended in the list and editor", async () => {
  const ended = { ends_at: "1970-01-01T00:00:00Z", ended: true };
  const recorded = "2025-06-02T14:15:16Z";
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11", label: "sam", ...ended },
      { id: "k2", masked: "sk-***22", label: "lin", ...ended, ended_at: recorded },
    ],
  });
  const m = await w.mount(<ToolsPage />);
  const row = keyRows(m.root)[0] as FakeNode;
  expect(keyRows(m.root)[1]?.textContent).toContain(`Ended ${clockText(Date.parse(recorded), Date.now())}`);
  expect(row.textContent).toContain("Ended");
  expect(row.textContent).not.toMatch(/1969|1970/);
  await openKeyMenu(row);
  await press(buttonIn(row, "Give it more time…"));
  expect(row.textContent).not.toMatch(/1969|1970/);
  await submit(all(row, "form")[0] as FakeNode);
  expect(w.calls.find((c) => c.method === "PATCH")?.body).toEqual({ accounts: null });
});

test("a key past its end says so and can be given more time", async () => {
  const w = world({
    keys: [
      {
        id: "k1",
        masked: "sk-***11",
        label: "sam",
        ends_at: "2026-01-01T00:00:00Z",
        ended: true,
        accounts: ["a"],
      },
      { id: "k2", masked: "sk-***22" },
    ],
  });
  const m = await w.mount(<ToolsPage />);
  const row = keyRows(m.root)[0] as FakeNode;
  expect(row.textContent).toContain("Ended");
  expect(row.textContent).toContain("1 account");
  await openKeyMenu(row);
  await press(buttonIn(row, "Give it more time…"));
  await pick(m.root, "Stops working", "In 1 week");
  await submit(all(row, "form")[0] as FakeNode);
  const sent = w.calls.find((c) => c.method === "PATCH");
  const body = sent?.body as { ends_at: string; accounts: string[] };
  expect(sent?.path).toBe("/client-keys/k1");
  expect(body.accounts).toEqual(["a"]);
  expect(Date.parse(body.ends_at)).toBeGreaterThan(Date.now() + 6 * 86_400_000);
});

test("a New key that fails keeps the name in the form and says why", async () => {
  const w = world({
    make: () => ({ status: 400, error: { code: "invalid_request", message: "label must be one line" } }),
  });
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(buttonScope(m.root), "New key"));
  await type(all(buttonScope(m.root), "input")[0] as FakeNode, "Two\nlines");
  await submit(all(m.root, "form")[0] as FakeNode);
  expect(m.text()).toContain("Could not make the key. label must be one line");
  expect((all(buttonScope(m.root), "input")[0] as FakeNode).value).toBe("Two\nlines");
  expect(withPart(m.root, "key-value")).toHaveLength(0);
  await press(buttonIn(buttonScope(m.root), "Cancel"));
  expect(all(m.root, "form")).toHaveLength(0);
});

test("a key's name is its label, then in the app the tool it was made for, then Key sk…48", () => {
  const owners = new Map([["owned", "Codex"]]);
  expect(toolKeyName({ id: "owned", masked: "sk-***48", label: "Script" }, owners)).toEqual({
    text: "Script",
    named: true,
  });
  expect(toolKeyName({ id: "owned", masked: "sk-***48" }, owners)).toEqual({ text: "Codex", named: true });
  expect(toolKeyName({ id: "other", masked: "sk-***48" }, new Map([["sk-***48", "Pi"]]))).toEqual({
    text: "Pi",
    named: true,
  });
  const bare = toolKeyName({ id: "other", masked: "sk-***48" }, owners);
  expect(bare.named).toBe(false);
  expect(bare.text).toMatch(/^Key sk.*48$/);
  expect(bare.text).not.toContain("*");
});

test("the rows show each key by that name, the masked key beside a name, and the week's use", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11", label: "Script" },
      { id: "k2", masked: "sk-***22" },
      { id: "k3", masked: "sk-***33" },
    ],
    used: { k1: 1, k2: 12 },
  });
  const m = await w.mount(<ToolsPage options={{ keyOwners: async () => new Map([["k2", "Codex"]]) }} />);
  const [first, second, third] = keyRows(m.root);
  expect(first?.textContent).toContain("Script");
  expect(first?.textContent).toContain("sk-***11");
  expect(first?.textContent).toContain("1 request this week");
  expect(second?.textContent).toContain("Codex");
  expect(second?.textContent).toContain("sk-***22");
  expect(second?.textContent).toContain("12 requests this week");
  expect(third?.textContent).toMatch(/Key sk.*33/);
  expect(third?.textContent).toContain("Not used this week");
  expect(keyRows(m.root)).toHaveLength(3);
});

test("Delete asks first, naming the key when it has a name", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11", label: "Script" },
      { id: "k2", masked: "sk-***22" },
    ],
  });
  const m = await w.mount(<ToolsPage />);
  const [named, unnamed] = keyRows(m.root) as [FakeNode, FakeNode];
  await openKeyMenu(named);
  await press(buttonIn(named, "Delete"));
  expect(named.textContent).toContain("Script stops working until it gets a new key.");
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  await press(buttonIn(named, "Cancel"));
  await openKeyMenu(unnamed);
  await press(buttonIn(unnamed, "Delete"));
  expect(unnamed.textContent).toContain("Any tool using this key stops working.");
  await press(buttonIn(unnamed, "Yes, delete"));
  expect(w.calls.filter((c) => c.method === "DELETE").map((c) => c.path)).toEqual(["/client-keys/k2"]);
  expect(keyRows(m.root)).toHaveLength(1);
});

test("with one key Delete is disabled and says to add another first", async () => {
  const w = world({ keys: [{ id: "k1", masked: "sk-***11" }] });
  const m = await w.mount(<ToolsPage />);
  const only = keyRows(m.root)[0] as FakeNode;
  await openKeyMenu(only);
  const del = buttonIn(only, "Delete");
  expect(del.disabled).toBe(true);
  expect(only.textContent).toContain("Add another key before deleting this one.");
  const note = descend(only).find((n) => n.textContent === "Add another key before deleting this one.");
  expect(note && attribute(note, "id")).toBeTruthy();
  expect(attribute(del, "aria-describedby")).toBe(note && attribute(note, "id"));
});

test("a refused delete of the last key (another tab) shows the same line, and 404 reads the list again", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11" },
      { id: "k2", masked: "sk-***22" },
    ],
    remove: (call) =>
      call.path.endsWith("k1")
        ? { status: 409, error: { code: "conflict", message: "this is the last client key" } }
        : { status: 404, error: { code: "not_found", message: "no key has this ID" } },
  });
  const m = await w.mount(<ToolsPage />);
  const [first, second] = keyRows(m.root) as [FakeNode, FakeNode];
  expect(first.textContent).not.toContain("Add another key before deleting this one.");
  await openKeyMenu(first);
  await press(buttonIn(first, "Delete"));
  await press(buttonIn(first, "Yes, delete"));
  expect(first.textContent).toContain("Add another key before deleting this one.");
  expect(first.textContent).not.toContain("this is the last client key");
  const reads = () => w.calls.filter((c) => c.method === "GET" && c.path === "/client-keys").length;
  const before = reads();
  await openKeyMenu(second);
  await press(buttonIn(second, "Delete"));
  await press(buttonIn(second, "Yes, delete"));
  expect(reads()).toBe(before + 1);
});

test("a failed delete says why", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11" },
      { id: "k2", masked: "sk-***22" },
    ],
    remove: () => ({ status: 500, error: { code: "internal", message: "the settings file is read-only" } }),
  });
  const m = await w.mount(<ToolsPage />);
  const first = keyRows(m.root)[0] as FakeNode;
  await openKeyMenu(first);
  await press(buttonIn(first, "Delete"));
  await press(buttonIn(first, "Yes, delete"));
  expect(first.textContent).toContain("Could not delete the key. the settings file is read-only");
});

test("Rename saves the name on Save, and an empty name clears it", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11", label: "Script" },
      { id: "k2", masked: "sk-***22" },
    ],
  });
  const m = await w.mount(<ToolsPage />);
  const first = keyRows(m.root)[0] as FakeNode;
  await openKeyMenu(first);
  await press(buttonIn(first, "Rename"));
  const input = all(first, "input")[0] as FakeNode;
  expect(input.value).toBe("Script");
  await type(input, "Nightly job");
  await submit(all(first, "form")[0] as FakeNode);
  expect(w.calls.find((c) => c.method === "PATCH")).toEqual({
    method: "PATCH",
    path: "/client-keys/k1",
    body: { label: "Nightly job" },
  });
  expect(keyRows(m.root)[0]?.textContent).toContain("Nightly job");
  await openKeyMenu(keyRows(m.root)[0] as FakeNode);
  await press(buttonIn(keyRows(m.root)[0] as FakeNode, "Rename"));
  await type(all(keyRows(m.root)[0] as FakeNode, "input")[0] as FakeNode, "  ");
  await submit(all(keyRows(m.root)[0] as FakeNode, "form")[0] as FakeNode);
  expect(w.calls.filter((c) => c.method === "PATCH")[1]?.body).toEqual({ label: null });
  expect(keyRows(m.root)[0]?.textContent).toMatch(/Key sk.*11/);
});

test("a failed rename says why and keeps the field", async () => {
  const w = world({
    rename: () => ({ status: 400, error: { code: "invalid_request", message: "label must be one line" } }),
  });
  const m = await w.mount(<ToolsPage />);
  const first = keyRows(m.root)[0] as FakeNode;
  await openKeyMenu(first);
  await press(buttonIn(first, "Rename"));
  await type(all(first, "input")[0] as FakeNode, "x");
  await submit(all(first, "form")[0] as FakeNode);
  expect(first.textContent).toContain("Could not rename the key. label must be one line");
  expect(all(first, "input")).toHaveLength(1);
});

test("a pluxy that cannot rename (405) loses Rename on every key and says so once", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11" },
      { id: "k2", masked: "sk-***22" },
    ],
    rename: () => ({ status: 405, error: { code: "method_not_allowed", message: "method not allowed" } }),
  });
  const m = await w.mount(<ToolsPage />);
  for (const r of keyRows(m.root).reverse()) {
    await openKeyMenu(r);
    expect(hasButton(r, "Rename")).toBe(true);
  }
  const first = keyRows(m.root)[0] as FakeNode;
  await press(buttonIn(first, "Rename"));
  await type(all(first, "input")[0] as FakeNode, "x");
  await submit(all(first, "form")[0] as FakeNode);
  for (const r of keyRows(m.root)) {
    await openKeyMenu(r);
    expect(hasButton(r, "Rename")).toBe(false);
  }
  expect(m.text().split("This pluxy cannot rename keys.")).toHaveLength(2);
  expect(all(m.root, "form")).toHaveLength(0);
});

const patches = (calls: Call[]) => calls.filter((c) => c.method === "PATCH");
const deletes = (calls: Call[]) => calls.filter((c) => c.method === "DELETE");
const KEYS: ClientKey[] = [
  { id: "k1", masked: "sk-***11", label: "Script" },
  { id: "k2", masked: "sk-***22" },
];
const renameFirst = async (m: { root: FakeNode }, name: string, beforeSave?: () => void) => {
  const first = keyRows(m.root)[0] as FakeNode;
  await openKeyMenu(first);
  await press(buttonIn(first, "Rename"));
  await type(all(first, "input")[0] as FakeNode, name);
  beforeSave?.();
  await submit(all(first, "form")[0] as FakeNode);
};
const deleteFirst = async (m: { root: FakeNode }, beforeConfirm?: () => void) => {
  const first = keyRows(m.root)[0] as FakeNode;
  await openKeyMenu(first);
  await press(buttonIn(first, "Delete"));
  beforeConfirm?.();
  await press(buttonIn(first, "Yes, delete"));
};

test("Rename and Delete send the version of the key list they were shown", async () => {
  const w = world({ versioned: true, keys: KEYS.map((k) => ({ ...k })) });
  const m = await w.mount(<ToolsPage />);
  await renameFirst(m, "Nightly job");
  expect(patches(w.calls)).toEqual([
    { method: "PATCH", path: "/client-keys/k1", body: { label: "Nightly job" }, ifMatch: '"k1"' },
  ]);
  await deleteFirst(m);
  expect(deletes(w.calls)).toEqual([
    { method: "DELETE", path: "/client-keys/k1", body: undefined, ifMatch: '"k2"' },
  ]);
  expect(keyRows(m.root)).toHaveLength(1);
});

test("a rename refused as stale, where the key's name changed, sends nothing more, says so, and shows the list as it is", async () => {
  const w = world({ versioned: true, keys: KEYS.map((k) => ({ ...k })) });
  const m = await w.mount(<ToolsPage />);
  await renameFirst(m, "Nightly job", () =>
    w.otherWriter((list) => {
      (list[0] as ClientKey).label = "Their name";
    }),
  );
  expect(patches(w.calls).map((c) => c.ifMatch)).toEqual(['"k1"']);
  expect(w.keys[0]?.label).toBe("Their name");
  const first = keyRows(m.root)[0] as FakeNode;
  expect(first.textContent).toContain("This key was changed somewhere else since the list was read");
  expect(first.textContent).toContain("Their name");
});

test("a rename refused as stale, where the key is unchanged, is sent again on the newer version", async () => {
  const w = world({ versioned: true, keys: KEYS.map((k) => ({ ...k })) });
  const m = await w.mount(<ToolsPage />);
  await renameFirst(m, "Nightly job", () =>
    w.otherWriter((list) => {
      list.push({ id: "k3", masked: "sk-***33" });
    }),
  );
  expect(patches(w.calls).map((c) => c.ifMatch)).toEqual(['"k1"', '"k2"']);
  expect(w.keys[0]?.label).toBe("Nightly job");
  expect(keyRows(m.root)[0]?.textContent).toContain("Nightly job");
  expect(m.text()).not.toContain("changed somewhere else");
});

test("a delete refused as stale, where the key's name changed, sends nothing more, says so, and shows the list as it is", async () => {
  const w = world({ versioned: true, keys: KEYS.map((k) => ({ ...k })) });
  const m = await w.mount(<ToolsPage />);
  await deleteFirst(m, () =>
    w.otherWriter((list) => {
      (list[0] as ClientKey).label = "Their name";
    }),
  );
  expect(deletes(w.calls).map((c) => c.ifMatch)).toEqual(['"k1"']);
  expect(w.keys.map((k) => k.id)).toEqual(["k1", "k2"]);
  const first = keyRows(m.root)[0] as FakeNode;
  expect(first.textContent).toContain("This key was changed somewhere else since the list was read");
  expect(first.textContent).toContain("Their name");
});

test("a delete refused as stale, where the key is unchanged, is sent again on the newer version", async () => {
  const w = world({ versioned: true, keys: KEYS.map((k) => ({ ...k })) });
  const m = await w.mount(<ToolsPage />);
  await deleteFirst(m, () =>
    w.otherWriter((list) => {
      list.push({ id: "k3", masked: "sk-***33" });
    }),
  );
  expect(deletes(w.calls).map((c) => c.ifMatch)).toEqual(['"k1"', '"k2"']);
  expect(w.keys.map((k) => k.id)).toEqual(["k2", "k3"]);
  expect(m.text()).not.toContain("changed somewhere else");
});

test("a delete refused as stale, where the key was already deleted elsewhere, is sent again, ends on its 404 without a notice, and the list reloads", async () => {
  const w = world({ versioned: true, keys: KEYS.map((k) => ({ ...k })) });
  const m = await w.mount(<ToolsPage />);
  const reads = () => w.calls.filter((c) => c.method === "GET" && c.path === "/client-keys").length;
  const readsBefore = reads();
  await deleteFirst(m, () => w.otherWriter((list) => void list.splice(0, 1)));
  expect(deletes(w.calls).map((c) => c.ifMatch)).toEqual(['"k1"', '"k2"']);
  expect(m.text()).not.toContain("changed somewhere else");
  expect(m.text()).not.toContain("Could not delete");
  expect(reads()).toBeGreaterThan(readsBefore + 1);
  expect(keyRows(m.root)).toHaveLength(1);
  expect(w.keys.map((k) => k.id)).toEqual(["k2"]);
});

test("with no keys it says any program can use pluxy, and offers New key", async () => {
  const w = world({ keys: [] });
  const m = await w.mount(<ToolsPage />);
  expect(m.text()).toContain("No keys. Until there is one, any program that reaches pluxy can use it.");
  await press(buttonIn(buttonScope(m.root), "New key"));
  expect(all(m.root, "form")).toHaveLength(1);
});

test("while the keys are read, and when they cannot be, the section says so and never says there are none", async () => {
  let reply: Reply<unknown> = { status: 500, error: { code: "internal", message: "the keys are locked" } };
  const w = world({});
  const real = w.host.call;
  w.host.call = (async (method: Method, path: string, body?: unknown) =>
    method === "GET" && path === "/client-keys" ? reply : real(method, path, body)) as Host["call"];
  const m = await w.mount(<ToolsPage />);
  expect(m.text()).toContain("Could not read the keys.");
  expect(m.text()).not.toContain("No keys.");
  reply = { status: 200, body: { keys: [] } };
  await press(buttonIn(buttonScope(m.root), "Try again"));
  expect(m.text()).toContain("No keys.");
});

test("every tool row renders a mark beside its name, and the key row menu toggles cleanly", async () => {
  const w = world({
    clients: [CLAUDE, CODEX, GONE, client("pi", "Pi"), client("hermes", "Hermes Agent")],
    keys: [
      { id: "k1", masked: "sk-***11", label: "Script" },
      { id: "k2", masked: "sk-***22" },
    ],
  });
  const m = await w.mount(<ToolsPage />);
  for (const name of ["Claude Code", "Codex", "Pi", "Hermes Agent"]) {
    const r = rowOf(m.root, name);
    expect(descend(r).some((n) => attribute(n, "data-tool-mark") !== undefined)).toBe(true);
  }
  const first = keyRows(m.root)[0] as FakeNode;
  expect(descend(first).filter((n) => attribute(n, "role") === "menu")).toHaveLength(0);
  await openKeyMenu(first);
  expect(descend(first).filter((n) => attribute(n, "role") === "menu")).toHaveLength(1);
  expect(hasButton(first, "Rename")).toBe(true);
  expect(hasButton(first, "Delete")).toBe(true);
  await openKeyMenu(first);
  expect(descend(first).filter((n) => attribute(n, "role") === "menu")).toHaveLength(0);
});

test("opening the key menu focuses the first item, Arrow keys move in it, and Cancel returns focus to the menu button", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11", label: "Script" },
      { id: "k2", masked: "sk-***22" },
    ],
  });
  const m = await w.mount(<ToolsPage />);
  const first = keyRows(m.root)[0] as FakeNode;
  const keyDown = async (node: FakeNode, key: string) => {
    await act(async () => {
      node.dispatchEvent(Object.assign(new Event("keydown"), { key }));
    });
    await settle();
  };

  await openKeyMenu(first);
  const menu = descend(first).find((n) => attribute(n, "role") === "menu") as FakeNode;
  expect(m.document.activeElement).toBe(buttonIn(first, "Rename"));
  await keyDown(menu, "ArrowDown");
  expect(m.document.activeElement).toBe(buttonIn(first, "End and accounts…"));
  await keyDown(menu, "ArrowDown");
  expect(m.document.activeElement).toBe(buttonIn(first, "Delete"));
  await keyDown(menu, "ArrowUp");
  expect(m.document.activeElement).toBe(buttonIn(first, "End and accounts…"));
  await keyDown(menu, "Escape");
  expect(descend(first).filter((n) => attribute(n, "role") === "menu")).toHaveLength(0);
  expect(m.document.activeElement).toBe(keyMenuButton(first));

  await keyDown(keyMenuButton(first), "ArrowUp");
  expect(m.document.activeElement).toBe(buttonIn(first, "Delete"));

  await press(buttonIn(first, "Delete"));
  expect(m.document.activeElement).toBe(buttonIn(first, "Cancel"));
  await press(buttonIn(first, "Cancel"));
  expect(m.document.activeElement).toBe(keyMenuButton(first));

  await keyDown(keyMenuButton(first), "ArrowDown");
  expect(m.document.activeElement).toBe(buttonIn(first, "Rename"));
  await press(buttonIn(first, "Rename"));
  expect(m.document.activeElement).toBe(all(first, "input")[0] as FakeNode);
  await press(buttonIn(first, "Cancel"));
  expect(m.document.activeElement).toBe(keyMenuButton(first));
});

test("a 401 anywhere signs the person out", async () => {
  const w = world({ make: () => ({ status: 401, error: { code: "unauthorized", message: "no" } }) });
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(buttonScope(m.root), "New key"));
  await submit(all(m.root, "form")[0] as FakeNode);
  expect(w.signedOut.times).toBeGreaterThan(0);
  expect(m.text()).not.toContain("Could not make the key.");
});

test("no word on the page is one of the words it must not use", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11", label: "Script" },
      { id: "k2", masked: "sk-***22" },
    ],
    accounts: 0,
  });
  const m = await w.mount(
    <ToolsPage options={{ localPages: [{ name: "Claude Code", page: "claude-code" }] }} />,
  );
  await openKeyMenu(keyRows(m.root)[0] as FakeNode);
  await press(buttonIn(keyRows(m.root)[0] as FakeNode, "Delete"));
  await press(buttonIn(buttonScope(m.root), "New key"));
  const leaves = (node: FakeNode): string[] =>
    node.nodeType === 3 ? [node.textContent] : node.childNodes.flatMap(leaves);
  const text = leaves(m.root).join(" ");
  const own = text.replaceAll(/~\/[\w./-]+/g, "");
  for (const banned of [
    /\bconfig\b/i,
    /\bcore\b/i,
    /\bCLI\b/,
    /client key/i,
    /API key/,
    /pluxy (model|key|account|serve|setup)\b/,
    /Show config/,
    /Look again/,
    /Make a key/,
  ]) {
    expect(own).not.toMatch(banned);
  }
});

test("Steps with an existing key for the tool can use that key or make another", async () => {
  const w = world({ keys: [{ id: "key-old", masked: "sk-***48", label: "Claude Code" }] });
  const m = await w.mount(<StepsHost client={CLAUDE} />);
  expect(m.text()).toContain(
    "pluxy already has a key named Claude Code. Use it in the text below, or make a new one.",
  );
  expect(hasButton(m.root, "Make key")).toBe(false);
  await press(buttonIn(m.root, "Use Claude Code"));
  expect(posts(w.calls)).toHaveLength(0);
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/client-keys/key-old/reveal")).toBe(true);
  expect(preText(m.root)).toContain("sk-shown-key-old");
});

test("Steps Make another key makes a new key when one named for the tool exists", async () => {
  const w = world({ keys: [{ id: "key-old", masked: "sk-***48", label: "Claude Code" }] });
  const m = await w.mount(<StepsHost client={CLAUDE} />);
  expect(posts(w.calls)).toHaveLength(0);
  await press(buttonIn(m.root, "Make another key"));
  expect(posts(w.calls).map((c) => c.body)).toEqual([{ label: "Claude Code" }]);
  expect(preText(m.root)).toContain("sk-secret-1");
});

test("Steps with no key of the tool's name still says Make key, with no warning", async () => {
  const w = world({ keys: [{ id: "key-a", masked: "sk-***48", label: "Codex" }] });
  const m = await w.mount(<StepsHost client={CLAUDE} />);
  expect(hasButton(m.root, "Make key")).toBe(true);
  expect(m.text()).not.toContain("already has a key");
  expect(hasButton(m.root, "Make another key")).toBe(false);
});

test("Steps names each model's provider when multiple providers serve models", async () => {
  const w = world({
    models: ["claude-sonnet-4-6", "gpt-6.1-sol", "grok-4"],
    groups: [
      { extension: "pluxy/claude", models: ["claude-sonnet-4-6"] },
      { extension: "pluxy/codex", models: ["gpt-6.1-sol"] },
      { extension: "pluxy/xai", models: ["grok-4"] },
    ],
  });
  const m = await w.mount(<StepsHost client={CLAUDE} />);
  await press(modelPicker(m.root) as FakeNode);
  expect(modelOptions(m.root).map((o) => [optionLabel(o), all(o, "span")[2]?.textContent])).toEqual([
    ["claude-sonnet-4-6", "Claude"],
    ["gpt-6.1-sol", "ChatGPT (Codex)"],
    ["grok-4", "Grok (xAI)"],
  ]);
});

test("Show key on the row reveals the key with Copy", async () => {
  const w = world({ keys: [{ id: "k1", masked: "sk-***11", label: "Script" }] });
  const m = await w.mount(<ToolsPage />);
  const first = keyRows(m.root)[0] as FakeNode;
  expect(withPart(m.root, "key-value")).toHaveLength(0);
  await press(buttonIn(first, "Show key"));
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/client-keys/k1/reveal")).toBe(true);
  expect(m.text()).toContain("Script. Copy this key into your tool's settings.sk-shown-k1");
});

test("a key from your home says so and has no actions, and the device's own key counts as its only one", async () => {
  const w = world({
    keys: [
      { id: "k1", masked: "sk-***11", label: "Script" },
      { id: "h1", masked: "sk-***99", label: "Home tools", source: "home" },
    ],
    used: { h1: 3 },
  });
  const m = await w.mount(<ToolsPage />);
  const [own, home] = keyRows(m.root) as [FakeNode, FakeNode];
  expect(home.textContent).toContain("Home tools");
  expect(home.textContent).toContain("sk-***99");
  expect(home.textContent).toContain("3 requests this week");
  expect(home.textContent).toContain("From your home");
  expect(all(home, "button")).toHaveLength(0);
  expect(own.textContent).not.toContain("From your home");
  await openKeyMenu(own);
  expect(buttonIn(own, "Delete").disabled).toBe(true);
});

test("agent tools: a tool that cannot have them, or a core that does not say, shows nothing; a tool pluxy did not connect offers the choice; a tool it connected, one connected another way, or one whose agent tools are on shows them on or off", () => {
  expect(agentToolsOf({ agent_tools: "unsupported", connected_by_pluxy: true })).toEqual({ kind: "none" });
  expect(agentToolsOf({ connected_by_pluxy: true })).toEqual({ kind: "none" });
  expect(agentToolsOf({ agent_tools: "off" })).toEqual({ kind: "choice" });
  expect(agentToolsOf({ agent_tools: "on" })).toEqual({ kind: "set", on: true });
  expect(agentToolsOf({ agent_tools: "off" }, true)).toEqual({ kind: "set", on: false });
  expect(agentToolsOf({ agent_tools: "unsupported" }, true)).toEqual({ kind: "none" });
  expect(agentToolsOf({ agent_tools: "on", connected_by_pluxy: true })).toEqual({ kind: "set", on: true });
  expect(agentToolsOf({ agent_tools: "off", connected_by_pluxy: true })).toEqual({ kind: "set", on: false });
});

const agentLine = (row: FakeNode) => descend(row).find((n) => attribute(n, "data-part") === "tool-agent");
const connectedClaude = (on: boolean): SetupClient => ({
  ...CAN,
  state: "configured",
  connected_by_pluxy: true,
  agent_tools: on ? "on" : "off",
});
test("connected tools show agent tools status in the list and leave the controls on the detail page", async () => {
  const w = world({
    clients: [
      connectedClaude(true),
      client("codex", "Codex", {
        can_connect: true,
        state: "configured",
        connected_by_pluxy: true,
        agent_tools: "off",
      }),
      client("opencode", "OpenCode", { can_connect: true, agent_tools: "off" }),
    ],
  });
  const m = await w.mount(<ToolsPage />);
  for (const name of ["Claude Code", "Codex", "OpenCode"]) {
    expect(agentLine(rowOf(m.root, name))).toBeUndefined();
    expect(all(rowOf(m.root, name), "input")).toHaveLength(0);
  }
  expect(rowOf(m.root, "Claude Code").textContent).toContain("Agent tools on");
  expect(rowOf(m.root, "Codex").textContent).toContain("Agent tools off");
  expect(rowOf(m.root, "OpenCode").textContent).not.toContain("Agent tools");
  expect(withPart(m.root, "tool-agent-about")).toHaveLength(0);
});

test("Connect in a row keeps agent tools on for a tool that can have them, and sends nothing about them for one that cannot", async () => {
  const fresh = { ...CAN, agent_tools: "off" as const };
  const cannot = client("opencode", "OpenCode", { can_connect: true, agent_tools: "unsupported" });
  const w = world({
    clients: [fresh, cannot],
    connect: () => ({ status: 200, body: { client: fresh, files: [] } }),
  });
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect"));
  await press(buttonIn(rowOf(m.root, "OpenCode"), "Connect"));
  const bodies = w.calls.filter((c) => c.path.endsWith("/connect")).map((c) => [c.path, c.body]);
  expect(bodies).toEqual([
    ["/setup/clients/claude-code/connect", { label: "Claude Code", agent_tools: true }],
    ["/setup/clients/opencode/connect", { label: "OpenCode" }],
  ]);
});

test("Connect again on a tool pluxy connected sends nothing about agent tools, so they stay as they are", async () => {
  const stale = { ...connectedClaude(false), state: "needs-update" as const };
  const w = world({
    clients: [stale],
    connect: () => ({ status: 200, body: { client: stale, files: [] } }),
  });
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect again"));
  expect(w.calls.find((c) => c.path.endsWith("/connect"))?.body).toEqual({ label: "Claude Code" });
});

test("a disconnect whose agent tools could not be taken out says why", async () => {
  const w = world({
    clients: [connectedClaude(true)],
    connect: () => ({
      status: 200,
      body: {
        client: { ...CAN, agent_tools: "on" },
        files: [{ path: "~/.claude/settings.json", change: "merged" }],
        agent_tools_problem: "~/.claude.json is larger than 4 MiB",
      },
    }),
  });
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Disconnect"));
  const note = withPart(rowOf(m.root, "Claude Code"), "tool-note")[0] as FakeNode;
  expect(note.textContent).toContain(
    "kept the changes made since. Its agent tools could not be taken out: ~/.claude.json is larger than 4 MiB",
  );
  expect(attribute(all(note, "p")[0] as FakeNode, "data-tone")).toBe("warn");
});

test("a connect whose agent tools could not be added says why, and the line stays", async () => {
  jest.useFakeTimers();
  const fresh = { ...CAN, agent_tools: "off" as const };
  const w = world({
    clients: [fresh],
    connect: () => ({
      status: 200,
      body: {
        client: { ...fresh, state: "configured", connected_by_pluxy: true },
        files: [],
        agent_tools_problem: "the Claude Code add-on is too old to add them",
      },
    }),
  });
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect"));
  const note = withPart(rowOf(m.root, "Claude Code"), "tool-note")[0] as FakeNode;
  expect(note.textContent).toContain(
    "Connected. Start Claude Code again so it reads the new settings. Its agent tools could not be added: the Claude Code add-on is too old to add them",
  );
  expect(attribute(all(note, "p")[0] as FakeNode, "data-tone")).toBe("warn");
  await act(async () => {
    jest.advanceTimersByTime(ROW_NOTE_MS * 2);
  });
  await settle();
  expect(withPart(rowOf(m.root, "Claude Code"), "tool-note")).toHaveLength(1);
});

test("the tools are read again when core says its config changed, when it starts, and when the window comes back", async () => {
  const w = world({ clients: [connectedClaude(true)] });
  await w.mount(<ToolsPage />);
  const reads = () => w.calls.filter((c) => c.method === "GET" && c.path === "/setup").length;
  const first = reads();
  await w.emit({
    type: "config.changed",
    data: { revision: 2, sections: ["client_keys"], reason: "management API" },
  });
  expect(reads()).toBe(first + 1);
  await w.emit({ type: "core.started", data: { reason: "reload" } });
  expect(reads()).toBe(first + 2);
  await w.emit({ type: "request.finished" });
  expect(reads()).toBe(first + 2);
  await act(async () => {
    fakeWindow().dispatch("focus");
  });
  for (let i = 0; i < 4; i++) await settle();
  expect(reads()).toBe(first + 3);
  expect(w.calls.filter((c) => c.path === "/setup/scan")).toHaveLength(2);
});

const CONNECTED = client("claude-code", "Claude Code", {
  can_connect: true,
  state: "configured",
  connected_by_pluxy: true,
  key_id: "k1",
  model: "opus",
});

test("a connected tool's row says its model and what answered it last, with a link to that request", async () => {
  const w = world({
    clients: [CONNECTED],
    keys: [{ id: "k1", masked: "sk-***11" }],
    events: [
      { seq: 2, id: "r2", timestamp: SCANNED, provider: "claude", account: "a", account_name: "Work" },
      { seq: 1, id: "r1", timestamp: SCANNED, provider: "codex", account: "b", account_name: "Home" },
    ],
  });
  const m = await w.mount(<ToolsPage />);
  const row = rowOf(m.root, "Claude Code");
  expect(row.textContent).toContain("starts with opus");
  const last = withPart(row, "tool-last")[0] as FakeNode;
  expect(last.textContent).toContain("Work answered");
  expect(attribute(all(last, "a")[0] as FakeNode, "href")).toContain("r2");
  expect(descend(last).some((n) => attribute(n, "aria-label") === "Also answered by Home")).toBe(true);
});

test("Test on a row sends one test and says who answered, or why nothing did", async () => {
  let ok = true;
  const w = world({
    clients: [CONNECTED],
    test: () => ({
      status: 200,
      body: {
        result: {
          ok,
          tool: "claude-code",
          api: "messages",
          model: "opus",
          account: "a",
          account_name: "Work",
          request_id: "r9",
          status: ok ? 200 : 503,
          latency_ms: 40,
          error: ok ? undefined : "every account is resting",
        },
      },
    }),
  });
  const m = await w.mount(<ToolsPage />);
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Test"));
  expect(w.calls.filter((c) => c.path === "/setup/clients/claude-code/test")).toHaveLength(1);
  expect(rowOf(m.root, "Claude Code").textContent).toContain(
    "pluxy tested the settings for Claude Code. Work answered in",
  );
  const see = all(m.root, "a").find((a) => a.textContent === "See the request");
  expect(see && attribute(see, "href")).toContain("r9");
  ok = false;
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Test"));
  const note = withPart(m.root, "tool-note")[0] as FakeNode;
  expect(note.textContent).toContain("No answer for Claude Code. every account is resting.");
  expect(note.textContent).not.toContain("pluxy tested the settings");
});

test("a second click cannot rename the connection in progress", async () => {
  const w = world({
    connect: () => ({ status: 200, body: { client: CONNECTED, files: [] } }),
  });
  const notes: string[] = [];
  const m = await w.mount(
    <ConnectButtons
      client={CONNECTED}
      changed
      onDone={(note) => notes.push(note.text)}
      onChanged={() => {}}
    />,
  );
  await act(async () => {
    buttonIn(m.root, "Connect again").dispatchEvent(new Event("click"));
    buttonIn(m.root, "Disconnect").dispatchEvent(new Event("click"));
  });
  expect(w.calls.map((c) => c.path)).toEqual(["/setup/clients/claude-code/connect"]);
  expect(notes).toEqual(["Connected. Start Claude Code again so it reads the new settings."]);
});

test("a linked computer offers to switch models or check access at home without trying another connection", async () => {
  const w = world({
    clients: [CONNECTED],
    test: () => ({
      status: 422,
      error: { code: "unserved", message: "Claude Code: no account can serve opus. Run pluxy tool connect" },
    }),
  });
  const m = await w.mount(
    <ComputerContext.Provider
      value={{ label: "Linked computer · WorkLaptop", where: "WorkLaptop", linked: true }}
    >
      <ToolsPage />
    </ComputerContext.Provider>,
  );
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Test"));
  const note = withPart(m.root, "tool-note")[0];
  if (!note) throw new Error("missing test result");
  expect(note.textContent).toContain("opus");
  expect(note.textContent).toContain("WorkLaptop");
  expect(note.textContent).toContain("Devices");
  expect(note.textContent).toContain("your home");
  expect(note.textContent).not.toContain("pluxy tool connect");
  const choose = all(note, "a").find((a) => a.textContent === "Choose another model");
  expect(choose && attribute(choose, "href")).toBe("#/tools/claude-code");
  expect(all(note, "button")).toHaveLength(0);
  expect(w.calls.filter((c) => c.path.endsWith("/connect"))).toHaveLength(0);
});

test("a test refused for mismatched settings offers to connect again", async () => {
  const w = world({
    clients: [CONNECTED],
    test: () => ({
      status: 422,
      error: { code: "needs_connect", message: "Claude Code: key mismatch. Run pluxy tool connect" },
    }),
    connect: () => ({
      status: 200,
      body: { client: CONNECTED, files: [], agent_tools_problem: "failed for person@example.org" },
    }),
  });
  const m = await w.mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <ToolsPage />
    </PrivacyContext.Provider>,
  );
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Test"));
  const note = withPart(m.root, "tool-note")[0] as FakeNode;
  expect(rowOf(m.root, "Claude Code").textContent).toContain("Test failed");
  expect(note.textContent).toContain("Claude Code's settings no longer match this pluxy.");
  expect(note.textContent).not.toContain("pluxy tool connect");
  await press(buttonIn(note, "Connect again"));
  expect(w.calls.some((c) => c.path === "/setup/clients/claude-code/connect")).toBe(true);
  const result = rowOf(m.root, "Claude Code").textContent;
  expect(result).toContain("Connected. Start Claude Code again");
  expect(result).toContain("Its agent tools could not be added: failed for pe***@e***.org");
  expect(result).not.toContain("person@example.org");
});

test("Undo takes back what the row just did, in both directions", async () => {
  let connected = false;
  let problem: string | undefined;
  const now = () => (connected ? CONNECTED : { ...CAN, state: "not-configured" as const });
  const w = world({
    connect: (call) => {
      connected = call.path.endsWith("/connect");
      return {
        status: 200,
        body: {
          client: now(),
          files: [{ path: "~/.claude/settings.json", change: "restored" }],
          agent_tools_problem: problem,
        },
      };
    },
    setup: () => ({
      status: 200,
      body: {
        first_run: false,
        scanning: false,
        scanned_at: SCANNED,
        found: {
          clients: [now()],
          sign_ins: [],
          imports: [],
          core: { listen: "127.0.0.1:8317", reachable_from_network: false },
        },
        picks: [],
      },
    }),
  });
  const m = await w.mount(<ToolsPage />);
  const verbs = () =>
    w.calls.filter((c) => c.method === "POST" && c.path.startsWith("/setup/clients/")).map((c) => c.path);
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect"));
  await settle();
  problem = "settings file is too large";
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Undo"));
  await settle();
  expect(connected).toBe(false);
  expect(rowOf(m.root, "Claude Code").textContent).toContain(
    "Disconnected. ~/.claude/settings.json is back as it was.",
  );
  const note = withPart(m.root, "tool-note")[0] as FakeNode;
  expect(note.textContent).toContain("Its agent tools could not be taken out: settings file is too large");
  expect(attribute(all(note, "p")[0] as FakeNode, "data-tone")).toBe("warn");
  expect(hasButton(rowOf(m.root, "Claude Code"), "Undo")).toBe(false);
  problem = undefined;
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Connect"));
  await settle();
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Disconnect"));
  await settle();
  await press(buttonIn(rowOf(m.root, "Claude Code"), "Undo"));
  await settle();
  expect(connected).toBe(true);
  expect(verbs().map((v) => v.split("/").pop())).toEqual([
    "connect",
    "disconnect",
    "connect",
    "disconnect",
    "connect",
  ]);
});

test("keys of connected tools are folded away from the keys a person made", async () => {
  const w = world({
    clients: [CONNECTED],
    keys: [
      { id: "k1", masked: "sk-***11", label: "Claude Code" },
      { id: "k2", masked: "sk-***22", label: "Script" },
    ],
  });
  const m = await w.mount(<ToolsPage />);
  expect(buttonScope(m.root).textContent).toContain("Keys");
  const folded = withPart(m.root, "tool-keys-connected")[0] as FakeNode;
  expect(folded.textContent).toContain("Keys of connected tools (1)");
  expect(keyRows(folded).map((r) => r.textContent.includes("sk-***11"))).toEqual([true]);
  expect(keyRows(m.root)).toHaveLength(2);
});

for (const delayed of [false, true]) {
  const when = delayed ? "after reopening" : "before closing";
  test(`folding connected tools hides only their keys, even if the reply comes ${when}`, async () => {
    const w = world({ clients: [CONNECTED], keys: KEYS });
    const pending = Promise.withResolvers<void>();
    const call = w.host.call;
    w.host.call = async (method, path, body, options) => {
      if (delayed && path === "/client-keys/k1/reveal") await pending.promise;
      return call(method, path, body, options);
    };
    const m = await w.mount(<ToolsPage />);
    const group = withPart(m.root, "tool-keys-connected")[0] as FakeNode;
    const toggle = (open: boolean) =>
      act(async () => {
        Object.assign(group, { open });
        group.dispatchEvent(new Event("toggle"));
      });
    const values = () => withPart(m.root, "key-value").map((node) => node.textContent);
    const show = () => press(buttonIn(group, "Show key"));
    await press(buttonIn(keyRows(m.root)[0] as FakeNode, "Show key"));
    await toggle(true);
    await show();
    expect(values()).toEqual(delayed ? ["sk-shown-k2"] : ["sk-shown-k2", "sk-shown-k1"]);
    await toggle(false);
    expect(values()).toEqual(["sk-shown-k2"]);
    await toggle(true);
    pending.resolve();
    await settle();
    expect(values()).toEqual(["sk-shown-k2"]);
    await show();
    expect(values()).toEqual(["sk-shown-k2", "sk-shown-k1"]);
  });
}
