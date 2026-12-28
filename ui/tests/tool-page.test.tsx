import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import { api, type ClientTest, type Setup, type SetupClient } from "../kit/api";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { buildNav, routeOf } from "../kit/nav";
import { corePages } from "../kit/pages/core";
import { ToolPage, type ToolPageOptions, toolAddress } from "../kit/pages/tool";
import { PrivacyContext, prefsPrivacy, privacyMasks } from "../kit/privacy";
import { clockText } from "../kit/time";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle, untilTheNextAct } from "./fakeDom";

const originalLocation = globalThis.location;

afterEach(() => {
  restoreDom();
  Object.defineProperty(globalThis, "location", {
    value: originalLocation,
    configurable: true,
    writable: true,
  });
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

const CLAUDE = client("claude-code", "Claude Code", {
  config: "~/.claude/settings.json",
  can_connect: true,
});
const OPENCODE = client("opencode", "OpenCode", {
  config: "~/.config/opencode/opencode.json",
});
const DESKTOP = client("claude-desktop", "Claude Desktop", {
  config: "~/.config/Claude/claude_desktop_config.json",
  state: "unchecked",
});

const SCANNED = "2026-11-20T10:00:00Z";

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(
  init: {
    clients?: SetupClient[];
    accounts?: number;
    address?: string;
    privacy?: boolean;
    models?: string[];
    groups?: { extension: string; models: string[] }[];
    baseUrl?: string;
    waitForConnect?: Promise<void>;
    connect?: (call: Call) => Reply<unknown> | undefined;
    test?: (call: Call) => Reply<{ result: ClientTest }> | Reply<unknown> | undefined;
    setup?: (call: Call) => Reply<unknown> | undefined;
    scan?: (call: Call) => Reply<unknown> | undefined;
    agentTools?: (call: Call) => Reply<unknown> | undefined;
  } = {},
) {
  const calls: Call[] = [];
  let clients = init.clients ?? [CLAUDE, OPENCODE, DESKTOP];
  const setup = (): Setup => ({
    first_run: false,
    scanning: false,
    scanned_at: SCANNED,
    found: {
      clients,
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
    if (method === "GET" && path === "/setup") return init.setup?.(call) ?? { status: 200, body: setup() };
    if (method === "POST" && path === "/setup/scan")
      return init.scan?.(call) ?? { status: 200, body: setup() };
    if (method === "POST" && /^\/setup\/clients\/[^/]+\/(connect|disconnect)$/.test(path)) {
      return init.connect?.(call) ?? { status: 404, error: { code: "not_found", message: "no such call" } };
    }
    if (method === "POST" && /^\/setup\/clients\/[^/]+\/agent-tools$/.test(path)) {
      return (
        init.agentTools?.(call) ?? { status: 404, error: { code: "not_found", message: "no such call" } }
      );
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
      const target = clients.find((c) => c.id === id);
      const requested = new URLSearchParams(path.split("?")[1] ?? "").get("model");
      if (requested && !models.includes(requested)) {
        return { status: 422, error: { code: "refused", message: `pluxy does not serve ${requested}` } };
      }
      const asked = requested || (target?.connected_by_pluxy && target.model) || models[0];
      const baseUrl = init.baseUrl ?? "http://127.0.0.1:8317";
      return {
        status: 200,
        body: {
          tool: id,
          name: target?.name ?? id,
          base_url: baseUrl,
          key: "<client-key>",
          files: [
            {
              path: target?.config ?? `~/.${id}/settings.json`,
              content: `{"url": "${baseUrl}", "key": "<client-key>", "model": "${asked ?? "<model-id>"}"}`,
            },
          ],
          model: asked,
          models: models.length ? models : null,
          model_groups: init.groups ?? null,
        },
      };
    }
    if (method === "GET" && path === "/client-keys") {
      return { status: 200, body: { keys: [{ id: "key-a", masked: "sk-***48" }] } };
    }
    if (method === "GET" && path === "/accounts") {
      return {
        status: 200,
        body: { accounts: Array.from({ length: init.accounts ?? 1 }, (_, i) => ({ id: `acc-${i}` })) },
      };
    }
    return { status: 404, error: { code: "not_found", message: "not mocked" } };
  };
  const stream: { on?: (event: CoreEvent) => void } = {};
  const host: Host = {
    address: init.address ?? "http://127.0.0.1:8317",
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set<Feature>(),
    call: async <T,>(method: Method, path: string, body?: unknown) => {
      if (path.endsWith("/connect") && init.waitForConnect) await init.waitForConnect;
      const reply = answer({ method, path, body }) as Reply<T>;
      if (path === "/setup" || path === "/setup/scan") await untilTheNextAct();
      return reply;
    },
    events: (_types, on) => {
      stream.on = on;
      return () => {
        stream.on = undefined;
      };
    },
  };
  const kit = {
    host,
    api: api(host),
    privacy: prefsPrivacy(host),
    unauthorized: () => {},
    extensionsChanged: () => {},
    events: createEventHub(host),
  } as Kit;
  const emit = async (event: Omit<CoreEvent, "id" | "at">) => {
    await act(async () => {
      stream.on?.({ id: 1, at: "2026-12-15T10:00:00Z", ...event });
    });
    await settle();
  };
  return {
    calls,
    emit,
    kit,
    setup,
    privacyOn: init.privacy ?? false,
    setClients: (next: SetupClient[]) => {
      clients = next;
    },
  };
}

async function open(hash: string, w: ReturnType<typeof world>, options?: ToolPageOptions) {
  Object.defineProperty(globalThis, "location", {
    value: { hash },
    configurable: true,
    writable: true,
  });
  const mounted = await mountIn(
    <KitContext.Provider value={w.kit}>
      <PrivacyContext.Provider value={privacyMasks(w.privacyOn)}>
        <ToolPage options={options} />
      </PrivacyContext.Provider>
    </KitContext.Provider>,
  );
  unmounts.push(mounted.unmount);
  for (let i = 0; i < 4; i++) await settle();
  return mounted;
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const byPart = (root: FakeNode, part: string) =>
  descend(root).filter((n) => attribute(n, "data-part") === part);
const buttons = (root: FakeNode) => all(root, "button");
const button = (root: FakeNode, label: string) => {
  const found = buttons(root).find((b) => b.textContent.trim() === label);
  if (!found) {
    throw new Error(
      `no button "${label}"; have: ${buttons(root)
        .map((b) => b.textContent.trim())
        .join(", ")}`,
    );
  }
  return found;
};
const click = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
const hasClass = (node: FakeNode, name: string) => (attribute(node, "class") ?? "").split(" ").includes(name);
const fact = (root: FakeNode, label: string) => {
  const found = descend(root)
    .filter((n) => hasClass(n, "tool-fact"))
    .find((row) => all(row, "dt")[0]?.childNodes[0]?.textContent === label);
  if (!found) throw new Error(`no fact row "${label}"`);
  return found;
};
const factValue = (root: FakeNode, label: string) => all(fact(root, label), "dd")[0]?.textContent ?? "";
const factLabels = (root: FakeNode) =>
  descend(root)
    .filter((n) => hasClass(n, "tool-fact"))
    .map((row) => all(row, "dt")[0]?.textContent);
const combobox = (root: FakeNode, name: string) =>
  buttons(root).find((b) => attribute(b, "role") === "combobox" && attribute(b, "aria-label") === name);
const options = (root: FakeNode) => descend(root).filter((n) => attribute(n, "role") === "option");
const pickModel = async (root: FakeNode, name: string, model: string) => {
  const trigger = combobox(root, name) as FakeNode;
  expect(trigger).toBeDefined();
  await click(trigger);
  const option = options(root).find((o) => all(o, "span")[1]?.textContent === model);
  if (!option) throw new Error(`no option ${model}`);
  await click(option);
};

test("toolAddress reads #/tools/<id>, ignores #/tools/other, and corePages registers toolPage under Tools", () => {
  expect(toolAddress("#/tools/claude-code")).toBe("claude-code");
  expect(toolAddress("#/tools/claude-code?foo=1")).toBe("claude-code");
  expect(toolAddress("#/tools/other")).toBeUndefined();
  expect(toolAddress("#/tools")).toBeUndefined();
  expect(toolAddress("#/accounts/acc-1")).toBeUndefined();

  const nav = buildNav(corePages());
  const route = routeOf(nav, "#/tools/claude-code");
  expect(route?.kind).toBe("under");
  if (route?.kind === "under") {
    expect(route.place.place).toBe("tools");
    expect(route.page.id).toBe("tool");
  }
});

test("hero shows the chip word and tone for every tool state, plus version and location", async () => {
  const cases: { client: SetupClient; word: string; tone: string }[] = [
    {
      client: client("claude-code", "Claude Code", {
        state: "configured",
        can_connect: true,
        connected_by_pluxy: true,
      }),
      word: "Connected",
      tone: "good",
    },
    {
      client: client("claude-code", "Claude Code", { state: "not-configured", can_connect: true }),
      word: "Not connected",
      tone: "muted",
    },
    {
      client: client("claude-code", "Claude Code", { state: "needs-update", can_connect: true }),
      word: "Points elsewhere",
      tone: "warn",
    },
    {
      client: client("claude-code", "Claude Code", { state: "refused", can_connect: true }),
      word: "Can't change",
      tone: "bad",
    },
    {
      client: client("claude-code", "Claude Code", { installed: false, can_connect: true }),
      word: "Not installed",
      tone: "muted",
    },
    {
      client: client("claude-desktop", "Claude Desktop", { state: "unchecked" }),
      word: "Not checked",
      tone: "muted",
    },
  ];
  for (const c of cases) {
    const w = world({ clients: [c.client] });
    const m = await open(`#/tools/${c.client.id}`, w);
    const chip = byPart(m.root, "state-chip")[0] as FakeNode;
    expect(chip.textContent).toBe(c.word);
    expect(attribute(chip, "data-tone")).toBe(c.tone);
    const hero = byPart(m.root, "tool-hero")[0];
    expect(hero?.textContent).toContain("1.2.3");
    expect(hero?.textContent).toContain("On this computer");
    await m.unmount();
  }

  const remoteWorld = world({ address: "http://192.168.1.20:8317" });
  const rm = await open("#/tools/claude-code", remoteWorld);
  expect(byPart(rm.root, "tool-hero")[0]?.textContent).toContain("On the computer pluxy runs on");

  const tunnel = await open("#/tools/claude-code", world({ address: "http://127.0.0.1:8317" }), {
    isRemote: true,
  });
  expect(byPart(tunnel.root, "tool-hero")[0]?.textContent).toContain("On the computer pluxy runs on");
});

test("a tool's page says Checking… until pluxy has looked again, never the state a kept scan gave it", async () => {
  let looked = false;
  const w: ReturnType<typeof world> = world({
    clients: [{ ...CLAUDE, state: "configured", connected_by_pluxy: false, agent_tools: "on" }],
    setup: () => ({
      status: 200,
      body: { ...w.setup(), scanning: !looked && w.calls.some((c) => c.path === "/setup/scan") },
    }),
  });
  const m = await open("#/tools/claude-code", w);
  const chip = () => byPart(m.root, "tool-hero")[0]?.textContent;
  expect(w.calls.filter((c) => c.path === "/setup/scan")).toHaveLength(1);
  expect(chip()).toContain("Checking…");
  expect(m.text()).not.toContain("Connected");
  expect(m.text()).not.toContain("already sends its requests to pluxy");
  expect(byPart(m.root, "tool-agent")).toHaveLength(0);
  expect(m.text()).not.toContain("Current settings");
  looked = true;
  w.setClients([{ ...CLAUDE, state: "needs-update" }]);
  await w.emit({ type: "client.changed" });
  for (let i = 0; i < 4; i++) await settle();
  expect(chip()).toContain("Points elsewhere");
});

test("a tool's page that cannot look again says when the state it shows was read", async () => {
  const w = world({
    clients: [{ ...CLAUDE, state: "configured" }],
    scan: () => ({ status: 500, error: { code: "internal", message: "the scan broke" } }),
  });
  const m = await open("#/tools/claude-code", w);
  const notice = descend(m.root).find((n) => attribute(n, "class") === "stale-notice");
  expect(notice?.textContent).toContain(clockText(Date.parse(SCANNED), Date.now()));
});

test("changes list names base_url, path and model from paste, and model select changes what Connect sends", async () => {
  const w = world({
    models: ["claude-sonnet-4-5", "claude-opus-4-5"],
    baseUrl: "http://127.0.0.1:8317",
    connect: (call) => ({
      status: 200,
      body: {
        client: { ...CLAUDE, state: "configured", connected_by_pluxy: true },
        files: [{ path: "~/.claude/settings.json", change: "changed" }],
        model: (call.body as { model?: string } | undefined)?.model,
      },
    }),
  });
  const m = await open("#/tools/claude-code", w);
  expect(m.root.textContent).toContain("What Connect changes");
  expect(factLabels(m.root)).toEqual(["Address", "Settings file", "Model"]);
  expect(factValue(m.root, "Address")).toBe("http://127.0.0.1:8317");
  expect(factValue(m.root, "Settings file")).toBe("~/.claude/settings.json");
  expect(factValue(m.root, "Model")).toContain("claude-sonnet-4-5");

  await pickModel(m.root, "Model Claude Code starts with", "claude-opus-4-5");
  expect(factValue(m.root, "Model")).toContain("claude-opus-4-5");
  expect(factValue(m.root, "Model")).not.toContain("claude-sonnet-4-5");

  await click(button(m.root, "Connect"));
  const connectCall = w.calls.find((c) => c.path === "/setup/clients/claude-code/connect");
  expect(connectCall?.body).toEqual({ label: "Claude Code", model: "claude-opus-4-5" });
  expect(m.root.textContent).toContain("Connected. Start Claude Code again so it reads the new settings.");
  expect(w.calls.some((c) => c.path === "/setup/clients/claude-code/test")).toBe(false);
});

test("a connected tool still offers the model picker, and Connect again sends the model picked", async () => {
  const connected = { ...CLAUDE, state: "configured" as const, connected_by_pluxy: true };
  const w = world({
    clients: [connected],
    models: ["claude-sonnet-4-5", "claude-opus-4-5"],
    connect: (call) => ({
      status: 200,
      body: {
        client: connected,
        files: [{ path: "~/.claude/settings.json", change: "changed" }],
        model: (call.body as { model?: string } | undefined)?.model,
      },
    }),
  });
  const m = await open("#/tools/claude-code", w);
  expect(combobox(m.root, "Model Claude Code starts with")).toBeDefined();
  expect(buttons(m.root).map((b) => b.textContent.trim())).not.toContain("Connect again");
  await pickModel(m.root, "Model Claude Code starts with", "claude-opus-4-5");
  expect(factValue(m.root, "Model")).toContain("claude-opus-4-5");
  await click(button(m.root, "Connect again"));
  const connectCall = w.calls.find((c) => c.path === "/setup/clients/claude-code/connect");
  expect(connectCall?.body).toEqual({ label: "Claude Code", model: "claude-opus-4-5" });
});

test("changes list shows the no-models sentence when paste has no model", async () => {
  const w = world({ models: [] });
  const m = await open("#/tools/claude-code", w);
  expect(factValue(m.root, "Model")).toBe("The one Claude Code picks");
  const changesSection = all(m.root, "section").find((s) => s.textContent.includes("What Connect changes"));
  expect(all(changesSection as FakeNode, "select")).toHaveLength(0);
  expect(combobox(changesSection as FakeNode, "Model Claude Code starts with")).toBeUndefined();
});

test("Disconnect is offered only when connected_by_pluxy, and Test button variant adjusts", async () => {
  const byPluxy = world({
    clients: [{ ...CLAUDE, state: "configured", connected_by_pluxy: true }],
    models: ["claude-sonnet-4-5", "claude-opus-4-5"],
  });
  const m1 = await open("#/tools/claude-code", byPluxy);
  expect(byPart(m1.root, "tool-callout")).toHaveLength(0);
  expect(m1.root.textContent).toContain("What pluxy changed");
  expect(factLabels(m1.root)).toEqual(["Address", "Settings file", "Model"]);
  expect(buttons(m1.root).map((b) => b.textContent.trim())).toContain("Disconnect");
  expect(attribute(button(m1.root, "Disconnect"), "data-variant")).toBe("danger");
  expect(attribute(button(m1.root, "Send a test request"), "data-variant")).toBe("secondary");
  await m1.unmount();

  const outside = world({
    clients: [{ ...CLAUDE, state: "configured", connected_by_pluxy: false, model: "from-the-file" }],
    models: ["default", "from-the-file"],
  });
  const m2 = await open("#/tools/claude-code", outside);
  expect(byPart(m2.root, "tool-callout")[0]?.textContent).toContain(
    "Claude Code already sends its requests to pluxy. Change the model or disconnect where you set it up.",
  );
  expect(factValue(m2.root, "Model")).toBe("from-the-file");
  expect(m2.text()).toContain("Current settings");
  expect(m2.text()).not.toContain("What Connect changes");
  expect(buttons(m2.root).map((b) => b.textContent.trim())).not.toContain("Disconnect");
  expect(attribute(button(m2.root, "Send a test request"), "data-variant")).toBe("primary");
});

test("Send a test request shows the ok line with reply and link to Requests", async () => {
  const w = world({
    clients: [{ ...CLAUDE, state: "configured", connected_by_pluxy: true }],
    connect: () => {
      w.setClients([CLAUDE]);
      return { status: 200, body: { client: CLAUDE, files: [] } };
    },
    test: () => ({
      status: 200,
      body: {
        result: {
          ok: true,
          tool: "claude-code",
          api: "messages",
          model: "claude-sonnet-4-5",
          served_model: "claude-sonnet-4-5-20250929",
          provider: "claude",
          account: "acct-1",
          account_name: "Work Claude",
          request_id: "trace-42",
          status: 200,
          latency_ms: 1420,
          reply: "Hello from pluxy",
        },
      },
    }),
  });
  const m = await open("#/tools/claude-code", w);
  await click(button(m.root, "Send a test request"));
  const testCall = w.calls.find((c) => c.path === "/setup/clients/claude-code/test");
  expect(testCall?.body).toBeUndefined();
  const line = byPart(m.root, "tool-test-line")[0] as FakeNode;
  expect(attribute(line, "role")).toBe("status");
  expect(attribute(line, "data-tone")).toBe("good");
  expect(line.textContent).toContain("Test request answered");
  expect(line.textContent).toContain("1.4 s");
  expect(testFact(line, "Model")).toBe("claude-sonnet-4-5-20250929");
  expect(testFact(line, "Through")).toBe("Work Claude");
  expect(testFact(line, "Reply")).toBe("“Hello from pluxy”");
  const reqLink = all(line, "a").find((a) => a.textContent === "See it in Requests") as FakeNode;
  expect(attribute(reqLink, "href")).toBe("#/requests?trace=trace-42");
  await click(button(m.root, "Disconnect"));
  expect(m.root.textContent).toContain("Disconnected.");
  expect(byPart(m.root, "tool-test-line")).toHaveLength(0);
});

test("an unavailable saved model needs an explicit replacement even when only one is left", async () => {
  const connected = client("codex", "Codex", {
    state: "configured",
    connected_by_pluxy: true,
    model: "gone",
  });
  const w = world({
    clients: [connected],
    models: ["shared"],
    test: () => ({ status: 422, error: { code: "unserved", message: "no account can serve gone" } }),
    connect: () => ({ status: 200, body: { client: { ...connected, model: "shared" }, files: [] } }),
  });
  const m = await open("#/tools/codex", w);
  await click(button(m.root, "Send a test request"));
  const line = byPart(m.root, "tool-test-line")[0];
  expect(line?.textContent).toContain("gone");
  expect(line?.textContent).not.toContain("your home");
  expect(buttons(m.root).map((b) => b.textContent.trim())).not.toContain("Connect again");
  const picker = combobox(fact(m.root, "Model"), "Model Codex starts with");
  if (!picker) throw new Error("no picker for the one other model");
  await click(picker);
  const saved = options(m.root).find((o) => o.textContent.includes("gone"));
  expect(saved && attribute(saved, "aria-disabled")).toBe("true");
  const shared = options(m.root).find((o) => o.textContent.includes("shared"));
  if (!shared) throw new Error("the available model is missing");
  await click(shared);
  expect(w.calls.filter((c) => c.path.endsWith("/connect"))).toHaveLength(0);
  await click(button(m.root, "Connect again"));
  expect(w.calls.filter((c) => c.path.endsWith("/connect")).map((c) => c.body)).toEqual([
    { label: "Codex", model: "shared" },
  ]);
  expect(w.calls.filter((c) => c.path.endsWith("/test"))).toHaveLength(1);
});

test("Test waits for Connect again to finish, whether it succeeds or fails", async () => {
  const connected = client("codex", "Codex", {
    state: "configured",
    connected_by_pluxy: true,
    model: "lost",
  });
  for (const ok of [false, true]) {
    const held = Promise.withResolvers<void>();
    const w = world({
      clients: [connected],
      models: ["shared"],
      waitForConnect: held.promise,
      connect: () =>
        ok
          ? { status: 200, body: { client: { ...connected, model: "shared" }, files: [] } }
          : { status: 422, error: { code: "refused", message: "Failed to update settings" } },
    });
    const m = await open("#/tools/codex", w);
    await pickModel(fact(m.root, "Model"), "Model Codex starts with", "shared");
    await click(button(m.root, "Connect again"));
    expect(button(m.root, "Send a test request").disabled).toBe(true);
    await act(async () => held.resolve());
    await settle();
    expect(button(m.root, "Send a test request").disabled).toBe(false);
    expect(w.calls.filter((c) => c.path.endsWith("/test"))).toHaveLength(0);
    await m.unmount();
  }
});

test("a model removed after selection cannot be sent by Connect again", async () => {
  const connected = client("codex", "Codex", {
    state: "configured",
    connected_by_pluxy: true,
    model: "lost",
  });
  const models = ["first"];
  const w = world({ clients: [connected], models });
  const m = await open("#/tools/codex", w);
  const choose = (name: string) => pickModel(fact(m.root, "Model"), "Model Codex starts with", name);
  await choose("first");
  models.splice(0, 1, "now-served");
  await w.emit({ type: "config.changed" });
  expect(buttons(m.root).map((b) => b.textContent.trim())).not.toContain("Connect again");
  await choose("now-served");
  await click(button(m.root, "Connect again"));
  expect(w.calls.filter((c) => c.path.endsWith("/connect")).map((c) => c.body)).toEqual([
    { label: "Codex", model: "now-served" },
  ]);
});

test("a failed test cannot suggest Connect again without a choice of models in pluxy", async () => {
  for (const managed of [true, false]) {
    const w = world({
      clients: [{ ...CLAUDE, state: "configured", connected_by_pluxy: managed, model: "gone" }],
      models: managed ? [] : ["other"],
      test: () => ({ status: 422, error: { code: "unserved", message: "no account can serve gone" } }),
    });
    const m = await open("#/tools/claude-code", w);
    await click(button(m.root, "Send a test request"));
    const line = byPart(m.root, "tool-test-line")[0];
    expect(line?.textContent).toContain("gone");
    expect(line?.textContent).not.toContain("Connect again");
    await m.unmount();
  }
});

test("a saved connection that fails its check can be repaired without changing the model", async () => {
  const connected = { ...CLAUDE, state: "configured" as const, connected_by_pluxy: true };
  const w = world({
    clients: [connected],
    models: ["claude-sonnet-4-5"],
    test: () => ({
      status: 422,
      error: { code: "needs_connect", message: "the saved client key does not match" },
    }),
    connect: () => ({ status: 200, body: { client: connected, files: [] } }),
  });
  const m = await open("#/tools/claude-code", w);
  await click(button(m.root, "Send a test request"));
  expect(m.root.textContent).toContain("Connect it again");
  const retry = button(m.root, "Connect again");
  expect(attribute(retry, "data-variant")).toBe("primary");
  expect(byPart(m.root, "state-chip")[0]?.textContent).toBe("Check settings");
  await click(retry);
  expect(w.calls.filter((c) => c.path === "/setup/clients/claude-code/connect")).toHaveLength(1);
  expect(byPart(m.root, "tool-test-line")).toHaveLength(0);
  expect(byPart(m.root, "state-chip")[0]?.textContent).toBe("Connected");
  expect(buttons(m.root).map((b) => b.textContent.trim())).not.toContain("Connect again");
});

test("with privacy on, the test line masks the account's name", async () => {
  const w = world({
    clients: [{ ...CLAUDE, state: "configured", connected_by_pluxy: true }],
    privacy: true,
    test: () => ({
      status: 200,
      body: {
        result: {
          ok: true,
          tool: "claude-code",
          api: "messages",
          model: "claude-sonnet-4-5",
          account_name: "Work Claude",
          status: 200,
          latency_ms: 1420,
        },
      },
    }),
  });
  const m = await open("#/tools/claude-code", w);
  await click(button(m.root, "Send a test request"));
  const line = byPart(m.root, "tool-test-line")[0] as FakeNode;
  expect(line.textContent).toContain("1.4 s");
  expect(testFact(line, "Through")).not.toBe("");
  expect(line.textContent).not.toContain("Work Claude");
});

test("test request failure shows the error and the right fix sentence for each status, and 422 route errors", async () => {
  const cases: { status: number; error?: string; fix?: string; notFix?: string }[] = [
    {
      status: 401,
      error: "unauthorized",
      fix: "Claude Code's key is not one pluxy accepts. Connect it again to give it a new one.",
    },
    {
      status: 403,
      fix: "Claude Code's key is not one pluxy accepts. Connect it again to give it a new one.",
    },
    {
      status: 404,
      error: "model not found",
      fix: "No account serves claude-sonnet-4-5. Pick another model and connect again.",
    },
    {
      status: 404,
      error:
        'no account serves model "claude-sonnet-4-5". pluxy serves: claude-opus-5-5, gpt-6.1-sol and 9 more (pluxy model list shows them all). Set the…',
      fix: "Pick another model and connect again.",
      notFix: "No account serves claude-sonnet-4-5.",
    },
    {
      status: 429,
      error: "rate limited",
      fix: "Every account that serves claude-sonnet-4-5 is busy or out of quota right now. Try again later.",
    },
    {
      status: 503,
      error: "unavailable",
      fix: "Every account that serves claude-sonnet-4-5 is busy or out of quota right now. Try again later.",
    },
    {
      status: 500,
      error: "boom",
      notFix: "Connect it again",
    },
    {
      status: 502,
      error: "the upstream said no.",
      notFix: "no..",
    },
  ];
  for (const c of cases) {
    const w = world({
      clients: [{ ...CLAUDE, state: "configured", connected_by_pluxy: true }],
      test: () => ({
        status: 200,
        body: {
          result: {
            ok: false,
            tool: "claude-code",
            api: "messages",
            model: "claude-sonnet-4-5",
            status: c.status,
            latency_ms: 300,
            error: c.error,
          },
        },
      }),
    });
    const m = await open("#/tools/claude-code", w);
    await click(button(m.root, "Send a test request"));
    const line = byPart(m.root, "tool-test-line")[0] as FakeNode;
    const expectedReason = (c.error ?? `pluxy answered ${c.status}`).replace(/\.$/, "");
    const ending = expectedReason.endsWith("…") ? "" : ".";
    expect(attribute(line, "data-tone")).toBe("bad");
    expect(line.textContent).toContain("The test request failed");
    expect(testReason(line)).toBe(`${expectedReason}${ending}`);
    expect(line.textContent).not.toContain("….");
    if (c.fix) expect(line.textContent).toContain(c.fix);
    if (c.notFix) expect(line.textContent).not.toContain(c.notFix);
    await m.unmount();
  }

  const w422 = world({
    clients: [{ ...CLAUDE, state: "configured", connected_by_pluxy: true }],
    privacy: true,
    test: () => ({
      status: 422,
      error: { code: "unprocessable", message: "no key found for alice@example.com" },
    }),
  });
  const m422 = await open("#/tools/claude-code", w422);
  await click(button(m422.root, "Send a test request"));
  const line422 = byPart(m422.root, "tool-test-line")[0] as FakeNode;
  expect(line422.textContent).toContain("The test request failed");
  expect(line422.textContent).toContain("no key found for");
  expect(line422.textContent).not.toContain("alice@example.com");
});

test("refused callout shows default reason, then failed Connect reason, and Look again rescans", async () => {
  const w = world({
    clients: [{ ...CLAUDE, state: "refused", can_connect: true }],
    connect: () => ({
      status: 422,
      error: { code: "refused", message: "settings.json is a symbolic link" },
    }),
  });
  const m = await open("#/tools/claude-code", w);
  const callout = byPart(m.root, "tool-callout")[0] as FakeNode;
  expect(attribute(callout, "data-tone")).toBe("bad");
  expect(callout.textContent).toContain("pluxy won't change ~/.claude/settings.json.");
  expect(callout.textContent).toContain(
    "pluxy found something in it that it does not change, such as a link or another user's file.",
  );
  expect(callout.textContent).toContain("Fix the file, then press Look again.");

  await click(button(m.root, "Connect"));
  expect(byPart(m.root, "tool-callout")[0]?.textContent).toContain("settings.json is a symbolic link");

  await click(button(m.root, "Look again"));
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/setup/scan")).toBe(true);
});

test("by-hand steps are open when the tool cannot be connected by core, and behind details when it can", async () => {
  const w = world({ clients: [CLAUDE, OPENCODE] });

  const mClaude = await open("#/tools/claude-code", w);
  const details = all(mClaude.root, "details").find((d) => attribute(d, "data-part") === "tool-by-hand");
  expect(details).toBeDefined();
  expect(all(details as FakeNode, "summary")[0]?.textContent).toContain("Set it up by hand instead");
  await mClaude.unmount();

  const mOpenCode = await open("#/tools/opencode", w);
  expect(all(mOpenCode.root, "details")).toHaveLength(0);
  expect(all(mOpenCode.root, "h2").map((h) => h.textContent)).toContain("Set it up by hand");
  expect(byPart(mOpenCode.root, "tool-steps")).toHaveLength(1);
});

test("needs-update callout offers Set it up again for by-hand tools and Connect for connectable tools", async () => {
  const w1 = world({ clients: [{ ...OPENCODE, state: "needs-update" }] });
  const m1 = await open("#/tools/opencode", w1);
  const c1 = byPart(m1.root, "tool-callout")[0] as FakeNode;
  expect(c1.textContent).toContain("OpenCode's settings point at another address, not at this pluxy.");
  expect(buttons(c1).map((b) => b.textContent.trim())).toContain("Set it up again");
  await m1.unmount();

  const w2 = world({ clients: [{ ...CLAUDE, state: "needs-update" }] });
  const m2 = await open("#/tools/claude-code", w2);
  const c2 = byPart(m2.root, "tool-callout")[0] as FakeNode;
  expect(buttons(c2).map((b) => b.textContent.trim())).toContain("Connect");
});

test("a connect that did not finish says its settings are still in the file and offers to take them out", async () => {
  const w = world({
    clients: [{ ...CLAUDE, state: "not-configured", connected_by_pluxy: true, settings_left: true }],
  });
  const m = await open("#/tools/claude-code", w);
  expect(byPart(m.root, "state-chip")[0]?.textContent).toBe("Not connected");
  const callout = byPart(m.root, "tool-callout")[0] as FakeNode;
  expect(callout.textContent).toContain(
    "Connecting did not finish, and pluxy's settings are still in Claude Code's file.",
  );
  const labels = buttons(m.root).map((b) => b.textContent.trim());
  expect(labels.filter((l) => l === "Remove pluxy's settings").length).toBe(1);
  expect(labels).not.toContain("Disconnect");
  expect(attribute(button(m.root, "Connect again"), "data-variant")).toBe("primary");
  await m.unmount();

  const by = world({ clients: [{ ...CLAUDE, state: "not-configured", settings_left: true }] });
  const other = await open("#/tools/claude-code", by);
  expect(buttons(other.root).map((b) => b.textContent.trim())).not.toContain("Remove pluxy's settings");
});

test("app-only tool shows the desktop app line and no actions", async () => {
  const w = world({ clients: [DESKTOP] });
  const m = await open("#/tools/claude-desktop", w);
  expect(m.root.textContent).toContain("Claude Desktop is set up from the desktop app on this computer.");
  expect(byPart(m.root, "tool-actions")).toHaveLength(0);
  expect(buttons(m.root)).toHaveLength(0);
});

test("shows the no-accounts warning at the top when there are no accounts", async () => {
  const w = world({ accounts: 0 });
  const m = await open("#/tools/claude-code", w);
  expect(m.root.textContent).toContain(
    "pluxy has no accounts yet, so a coding tool you set up here will get errors.",
  );
  const addLink = all(m.root, "a").find((a) => a.textContent === "Add an account") as FakeNode;
  expect(attribute(addLink, "href")).toBe("#/add-account");
});

test("localPage option replaces the kit view for that tool and falls back when undefined", async () => {
  const w = world();
  const m = await open("#/tools/claude-code", w, {
    localPage: (c) =>
      c.id === "claude-code" ? <div data-part="local-custom">{`Local view for ${c.id}`}</div> : undefined,
  });
  expect(byPart(m.root, "tool-hero")).toHaveLength(0);
  expect(byPart(m.root, "local-custom")[0]?.textContent).toBe("Local view for claude-code");
  expect(byPart(m.root, "tool-actions")).toHaveLength(0);
  expect(m.root.textContent).not.toContain("What Connect changes");

  const other = await open("#/tools/opencode", w, {
    localPage: (c) =>
      c.id === "claude-code" ? <div data-part="local-custom">{`Local view for ${c.id}`}</div> : undefined,
  });
  expect(byPart(other.root, "tool-hero")).toHaveLength(1);
  expect(byPart(other.root, "local-custom")).toHaveLength(0);
});

test("unknown tool id shows the not-found pane with a link back to Tools", async () => {
  const w = world();
  const m = await open("#/tools/nonexistent", w);
  expect(m.root.textContent).toContain("No tool called nonexistent.");
  const back = all(m.root, "a").find((a) => a.textContent === "Back to Tools") as FakeNode;
  expect(attribute(back, "href")).toBe("#/tools");
});

test("both model pickers name each chat model's provider", async () => {
  const w = world({
    models: ["claude-sonnet-4-5", "grok-4", "gpt-6.1-sol"],
    groups: [
      { extension: "pluxy/claude", models: ["claude-sonnet-4-5"] },
      { extension: "pluxy/codex", models: ["gpt-6.1-sol"] },
      { extension: "pluxy/xai", models: ["grok-4"] },
    ],
  });
  const m = await open("#/tools/claude-code", w);
  const pickers = buttons(m.root).filter(
    (b) =>
      attribute(b, "role") === "combobox" && attribute(b, "aria-label") === "Model Claude Code starts with",
  );
  expect(pickers).toHaveLength(2);
  for (const picker of pickers) {
    await click(picker);
    expect(
      options(m.root).map((o) => [all(o, "span")[1]?.textContent, all(o, "span")[2]?.textContent]),
    ).toEqual([
      ["claude-sonnet-4-5", "Claude"],
      ["gpt-6.1-sol", "ChatGPT (Codex)"],
      ["grok-4", "Grok (xAI)"],
    ]);
    await click(picker);
  }
});

test("changes list shows the client's moved config path when its folder was moved", async () => {
  const moved = client("claude-code", "Claude Code", {
    config: "/srv/claude/settings.json",
    can_connect: true,
  });
  const w = world({ clients: [moved], baseUrl: "http://127.0.0.1:8317" });
  const m = await open("#/tools/claude-code", w);
  expect(factValue(m.root, "Address")).toBe("http://127.0.0.1:8317");
  expect(factValue(m.root, "Settings file")).toBe("/srv/claude/settings.json");
  const hidden = await open("#/tools/claude-code", world({ clients: [moved], privacy: true }));
  expect(hidden.root.textContent).not.toContain("/srv/");
  expect(byPart(hidden.root, "tool-steps")[0]?.textContent).toContain("…/claude/settings.json");
});

function testFact(line: FakeNode, label: string): string {
  const row = all(line, "div").find(
    (d) => all(d, "dt")[0]?.textContent === label && d.childNodes.length === 2,
  );
  return row ? (all(row, "dd")[0]?.textContent ?? "") : "";
}

function testReason(line: FakeNode): string {
  return all(line, "p").find((n) => hasClass(n, "tool-test-reason"))?.textContent ?? "";
}

const agentSection = (root: FakeNode) => byPart(root, "tool-agent-section")[0];

test("a connectable tool's page says what agent tools do, ticks them for Connect, and sends the choice", async () => {
  const fresh = { ...CLAUDE, agent_tools: "off" as const };
  const w = world({
    clients: [fresh],
    connect: () => ({
      status: 200,
      body: {
        client: { ...fresh, state: "configured", connected_by_pluxy: true, agent_tools: "off" },
        files: [],
      },
    }),
  });
  const m = await open("#/tools/claude-code", w);
  const section = agentSection(m.root) as FakeNode;
  expect(section.textContent).toContain("Agent tools");
  expect(section.textContent).toContain(
    "Claude Code's agent can ask pluxy about quota, models, routes and failed requests.",
  );
  const box = all(section, "input")[0] as FakeNode;
  expect(attribute(box, "type")).toBe("checkbox");
  expect(box.checked).toBe(true);
  box.checked = false;
  await act(async () => {
    box.dispatchEvent(new Event("change"));
  });
  await settle();
  await click(button(m.root, "Connect"));
  expect(w.calls.find((c) => c.path === "/setup/clients/claude-code/connect")?.body).toEqual({
    label: "Claude Code",
    agent_tools: false,
  });
});

test("a tool pluxy connected shows the agent tools switch, and turning it off says so in the section", async () => {
  let on = true;
  const connected = () => ({
    ...CLAUDE,
    state: "configured" as const,
    connected_by_pluxy: true,
    agent_tools: on ? ("on" as const) : ("off" as const),
  });
  const w = world({
    clients: [connected()],
    agentTools: (call) => {
      on = (call.body as { on: boolean }).on;
      w.setClients([connected()]);
      return { status: 200, body: { client: connected(), files: [] } };
    },
  });
  const m = await open("#/tools/claude-code", w);
  const sw = all(agentSection(m.root) as FakeNode, "input")[0] as FakeNode;
  expect(attribute(sw, "role")).toBe("switch");
  expect(sw.checked).toBe(true);
  sw.checked = false;
  await act(async () => {
    sw.dispatchEvent(new Event("change"));
  });
  await settle();
  expect(w.calls.find((c) => c.path === "/setup/clients/claude-code/agent-tools")?.body).toEqual({
    on: false,
  });
  const after = agentSection(m.root) as FakeNode;
  expect((all(after, "input")[0] as FakeNode).checked).toBe(false);
  expect(after.textContent).toContain("Agent tools are off. Start Claude Code again so it reads the change.");
});

test("only supported tools show agent tools, including tools set up outside pluxy", async () => {
  const cannot = world({
    clients: [{ ...CLAUDE, id: "opencode", name: "OpenCode", agent_tools: "unsupported" }],
  });
  expect(agentSection((await open("#/tools/opencode", cannot)).root)).toBeUndefined();
  const outside = world({ clients: [{ ...CLAUDE, state: "configured", agent_tools: "off" }] });
  const m = await open("#/tools/claude-code", outside);
  expect(agentSection(m.root)).toBeDefined();
  expect(attribute(agentSwitch(m.root), "role")).toBe("switch");
  expect(agentSwitch(m.root).checked).toBe(false);
});

const agentSwitch = (root: FakeNode) => all(agentSection(root) as FakeNode, "input")[0] as FakeNode;
const turnSwitch = async (root: FakeNode, on: boolean) => {
  const sw = agentSwitch(root);
  sw.checked = on;
  await act(async () => {
    sw.dispatchEvent(new Event("change"));
  });
  await settle();
};
const connectedClaude = (on: boolean): SetupClient => ({
  ...CLAUDE,
  state: "configured",
  connected_by_pluxy: true,
  agent_tools: on ? "on" : "off",
});

test("the agent tools switch shows on or off for each tool pluxy connected, and is absent for one that cannot have them or does not say", async () => {
  const codex = client("codex", "Codex", {
    can_connect: true,
    state: "configured",
    connected_by_pluxy: true,
    agent_tools: "off",
  });
  const pi = client("pi", "Pi", {
    can_connect: true,
    state: "configured",
    connected_by_pluxy: true,
    agent_tools: "unsupported",
  });
  const omp = client("omp", "Oh My Pi", { can_connect: true, state: "configured", connected_by_pluxy: true });
  const w = world({ clients: [connectedClaude(true), codex, pi, omp] });
  const claude = await open("#/tools/claude-code", w);
  const line = byPart(claude.root, "tool-agent")[0] as FakeNode;
  expect(attribute(line, "data-state")).toBe("on");
  expect(attribute(agentSwitch(claude.root), "role")).toBe("switch");
  expect(agentSwitch(claude.root).checked).toBe(true);
  const describedBy = (root: FakeNode, box: FakeNode) =>
    descend(root).find((n) => attribute(n, "id") === attribute(box, "aria-describedby"))?.textContent;
  expect(describedBy(claude.root, agentSwitch(claude.root))).toBe(
    "Claude Code's agent can ask pluxy about quota, models, routes and failed requests. These checks run without asking and can't change your settings.",
  );
  const off = await open("#/tools/codex", w);
  expect(attribute(byPart(off.root, "tool-agent")[0] as FakeNode, "data-state")).toBe("off");
  expect(attribute(agentSwitch(off.root), "role")).toBe("switch");
  expect(agentSwitch(off.root).checked).toBe(false);
  expect(agentSection((await open("#/tools/pi", w)).root)).toBeUndefined();
  expect(agentSection((await open("#/tools/omp", w)).root)).toBeUndefined();
});

test("turning agent tools off then on reads the tools again and says to start the tool again; a refusal says why and leaves it on", async () => {
  let on = true;
  const w = world({
    clients: [connectedClaude(true)],
    setup: () => ({
      status: 200,
      body: {
        first_run: false,
        scanning: false,
        scanned_at: SCANNED,
        found: {
          clients: [connectedClaude(on)],
          sign_ins: [],
          imports: [],
          core: { listen: "127.0.0.1:8317", reachable_from_network: false },
        },
        picks: [],
        pools: [],
        skipped: [],
      },
    }),
    agentTools: (call) => {
      on = (call.body as { on: boolean }).on;
      return {
        status: 200,
        body: { client: connectedClaude(on), files: [{ path: "~/.claude.json", change: "changed" }] },
      };
    },
  });
  const m = await open("#/tools/claude-code", w);
  const before = w.calls.length;
  await turnSwitch(m.root, false);
  const sent = w.calls.slice(before);
  expect(sent[0]).toEqual({
    method: "POST",
    path: "/setup/clients/claude-code/agent-tools",
    body: { on: false },
  });
  expect(sent.some((c) => c.method === "GET" && c.path === "/setup")).toBe(true);
  expect(attribute(byPart(m.root, "tool-agent")[0] as FakeNode, "data-state")).toBe("off");
  expect(agentSwitch(m.root).checked).toBe(false);
  expect((agentSection(m.root) as FakeNode).textContent).toContain(
    "Agent tools are off. Start Claude Code again so it reads the change.",
  );

  await turnSwitch(m.root, true);
  expect(w.calls.filter((c) => c.path.endsWith("/agent-tools")).map((c) => c.body)).toEqual([
    { on: false },
    { on: true },
  ]);
  expect(agentSwitch(m.root).checked).toBe(true);
  expect((agentSection(m.root) as FakeNode).textContent).toContain(
    "Agent tools are on. Start Claude Code again so it reads the change.",
  );

  const refused = world({
    clients: [connectedClaude(true)],
    agentTools: () => ({
      status: 409,
      error: { code: "conflict", message: "pluxy did not connect Claude Code: connect it first." },
    }),
  });
  const r = await open("#/tools/claude-code", refused);
  await turnSwitch(r.root, false);
  expect((agentSection(r.root) as FakeNode).textContent).toContain(
    "Could not turn off agent tools for Claude Code. pluxy did not connect Claude Code: connect it first.",
  );
  expect(agentSwitch(r.root).checked).toBe(true);
});

test("agent tools turned off elsewhere show off on the open tool page once core says the tool changed", async () => {
  const w = world({ clients: [connectedClaude(true)] });
  const m = await open("#/tools/claude-code", w);
  expect(agentSwitch(m.root).checked).toBe(true);
  w.setClients([connectedClaude(false)]);
  await w.emit({
    type: "client.changed",
    data: {
      id: "claude-code",
      name: "Claude Code",
      state: "configured",
      connected_by_pluxy: true,
      agent_tools: "off",
    },
  });
  expect(attribute(byPart(m.root, "tool-agent")[0] as FakeNode, "data-state")).toBe("off");
  expect(agentSwitch(m.root).checked).toBe(false);
});

test("a tool connected another way whose agent tools are on shows the switch, so they can be turned off", async () => {
  const byTheApp: SetupClient = {
    ...CLAUDE,
    state: "configured",
    connected_by_pluxy: false,
    agent_tools: "on",
  };
  const w = world({
    clients: [byTheApp],
    agentTools: () => ({ status: 200, body: { client: { ...byTheApp, agent_tools: "off" }, files: [] } }),
  });
  const m = await open("#/tools/claude-code", w);
  expect(attribute(byPart(m.root, "tool-agent")[0] as FakeNode, "data-state")).toBe("on");
  expect(attribute(agentSwitch(m.root), "role")).toBe("switch");
  await turnSwitch(m.root, false);
  expect(
    w.calls.filter((c) => c.path === "/setup/clients/claude-code/agent-tools").map((c) => c.body),
  ).toEqual([{ on: false }]);
});
