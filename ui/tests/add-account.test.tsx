import { afterEach, expect, jest, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { type Account, api, type Gate, type LoginMethod, type LoginMethodsExtension } from "../kit/api";
import type { Host, Method, Reply } from "../kit/host";
import { LoginFlow } from "../kit/loginFlow";
import { AddAccountPage, groupMethods, methodWords, poolHint } from "../kit/pages/addAccount";
import { forgetWindows } from "../kit/parts/hooks";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

afterEach(() => {
  forgetWindows();
  restoreDom();
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
});

const apiKey: LoginMethod = {
  method: "api_key",
  kind: "api_key",
  label: "API key",
  inputs: [
    { name: "api_key", label: "API key", secret: true },
    { name: "base_url", label: "Base URL", optional: true },
  ],
};
const browser: LoginMethod = { method: "browser", kind: "browser", label: "Claude subscription" };
const device: LoginMethod = { method: "device", kind: "device", label: "ChatGPT sign-in" };
const EXTENSIONS: LoginMethodsExtension[] = [
  { extension: "pluxy/claude", methods: [browser, apiKey] },
  { extension: "pluxy/codex", methods: [device] },
  { extension: "pluxy/gemini", methods: [apiKey] },
  { extension: "pluxy/devin", methods: [] },
];

const ok = (body: unknown = {}): Reply<unknown> => ({ status: 200, body });
const failure = (status: number, code: string, message: string, login?: string): Reply<unknown> => ({
  status,
  error: { code, message, ...(login ? { login } : {}) },
});
const login = (state: string, more: Record<string, unknown> = {}) => ({
  id: "login-1",
  account: "acc_1a2b3c4d",
  extension: "pluxy/claude",
  method: "browser",
  state,
  ...more,
});
const BROWSER_PROMPT = {
  kind: "browser",
  url: "https://claude.example/sign-in?x=1",
  expires_in: 600,
  inputs: [{ name: "redirect_url", label: "Address the browser ended on" }],
};
const account = (more: Partial<Account> = {}): Account => ({
  id: "acc_1a2b3c4d",
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  ...more,
});

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(
  init: {
    methods?: Reply<unknown>[];
    accounts?: Account[];
    reply?: (call: Call) => Reply<unknown> | Promise<Reply<unknown>> | undefined;
    privacy?: boolean;
  } = {},
) {
  const calls: Call[] = [];
  const methods = init.methods ?? [ok({ extensions: EXTENSIONS })];
  const host = {
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      const call = { method, path, body };
      calls.push(call);
      const given = init.reply?.(call);
      if (given) return given;
      if (method === "GET" && path === "/devices") return sharing([]);
      if (method === "GET" && path === "/link") return local;
      if (method === "GET" && path === "/login-methods")
        return (methods.length > 1 ? methods.shift() : methods[0]) as Reply<unknown>;
      if (method === "GET" && path === "/accounts") return ok({ accounts: init.accounts ?? [] });
      if (method === "PATCH" && path.startsWith("/accounts/")) return ok({ account: account() });
      return { status: 204 };
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const wrap = (tree: ComponentChildren) => (
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={privacyMasks(init.privacy ?? false)}>{tree}</PrivacyContext.Provider>
    </KitContext.Provider>
  );
  return {
    calls,
    wrap,
    mount: (tree: ComponentChildren) => mountIn(wrap(tree)),
    posts: () => calls.filter((c) => c.method === "POST" && c.path === "/accounts"),
    changes: () => calls.filter((c) => c.method !== "GET").map((c) => `${c.method} ${c.path}`),
  };
}

async function click(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
}

async function type(node: FakeNode, value: string) {
  node.value = value;
  await act(async () => {
    node.dispatchEvent(new Event("input"));
  });
}

async function submit(form: FakeNode) {
  await act(async () => {
    form.dispatchEvent(new Event("submit", { cancelable: true }));
  });
  await settle();
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

const attr = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const buttons = (root: FakeNode) => all(root, "button");
const labelled = (root: FakeNode, text: string) => buttons(root).find((b) => b.textContent === text);
const must = <T,>(found: T | undefined, what: string): T => {
  if (found === undefined) throw new Error(`no ${what}`);
  return found;
};
const start = (root: FakeNode, method: string, recommended = false) =>
  must(
    buttons(root).find(
      (b) => attr(b, "aria-label") === `Start: ${method}${recommended ? " (Recommended)" : ""}`,
    ),
    `Start button for ${method}`,
  );
const withAttr = (root: FakeNode, name: string, value: string): FakeNode[] => {
  const found: FakeNode[] = [];
  const walk = (node: FakeNode) => {
    if (attr(node, name) === value) found.push(node);
    for (const child of node.childNodes) walk(child);
  };
  walk(root);
  return found;
};
const choosingService = (root: FakeNode) => withAttr(root, "data-part", "provider-tile").length > 0;

const choosingWay = (root: FakeNode) => {
  const rows = withAttr(root, "data-part", "method");
  return rows.length > 0 && rows.every((row) => attr(row, "data-open") === undefined);
};

const tile = (root: FakeNode, title: string) =>
  buttons(root).find((b) => attr(b, "data-part") === "provider-tile" && b.textContent.includes(title));
const PROVIDER_OF: Record<string, string> = {
  "Claude subscription": "Claude",
  "API key": "Claude",
  "ChatGPT sign-in": "ChatGPT (Codex)",
};
async function begin(root: FakeNode, method: string, provider = PROVIDER_OF[method] ?? "Claude") {
  const picked = tile(root, provider);
  if (picked) await click(picked);
  await click(start(root, method, method === "Claude subscription"));
}
const field = (root: FakeNode, label: string) =>
  must(
    all(root, "label")
      .find((l) => l.textContent.startsWith(label))
      ?.childNodes.flatMap((c) => all(c, "input"))[0],
    `input ${label}`,
  );
const advance = async (ms: number) => {
  await act(async () => {
    jest.advanceTimersByTime(ms);
  });
  await settle();
};

const computer = (name: string, limited_to?: string[]) => ({
  id: name,
  name,
  match: "amber-otter-maple",
  linked_at: "2026-12-01T12:00:00Z",
  online: name !== "Travel",
  limited_to,
});
const computers = [computer("Studio"), computer("Travel"), computer("Desk", ["work"]), computer("Lab", [])];
const sharing = (devices = computers) =>
  ok({ devices, accounts: [], requests: [], linking: { open: false }, addresses: [], reachable: false });
const local = ok({ state: "none", core_id: "abc", name: "Home" });

test("before choosing a method and entering a key, sharing names only computers set to receive new accounts", async () => {
  const pending = deferred<Reply<unknown>>();
  const w = world({ reply: (c) => (c.path === "/devices" ? pending.promise : undefined) });
  const page = await w.mount(<AddAccountPage />);
  expect(page.text()).toContain("Checking account sharing");
  expect(choosingService(page.root)).toBe(false);
  await click(must(labelled(page.root, "Continue without checking"), "continue while checking"));
  expect(choosingService(page.root)).toBe(true);
  expect(page.text()).toContain("Checking account sharing");
  pending.resolve(sharing());
  await settle();
  const check = () => {
    expect(page.text()).toContain("2 of 4 linked computers");
    expect(page.text()).not.toContain(keepLabel);
    expect(page.text()).toContain("Studio");
    expect(page.text()).toContain("Travel");
    expect(page.text()).not.toContain("Desk");
    expect(page.text()).not.toContain("Lab");
    const manage = must(
      all(page.root, "a").find((a) => a.textContent === "Manage sharing"),
      "manage",
    );
    expect(attr(manage, "href")).toBe("#/devices?view=list");
  };
  check();
  await click(must(tile(page.root, "Claude"), "Claude"));
  check();
  await click(start(page.root, "API key"));
  check();
  expect(field(page.root, "API key")).toBeDefined();
  expect(w.changes()).toEqual([]);
  await page.unmount();
});

test("sharing updates in place and discards stale names when the settings cannot be checked", async () => {
  jest.useFakeTimers();
  let reply: Reply<unknown> | Promise<Reply<unknown>> = sharing();
  const w = world({ reply: (c) => (c.path === "/devices" ? reply : undefined) });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "API key");
  const input = field(page.root, "API key");
  expect(page.text()).toContain("Travel");
  const pending = deferred<Reply<unknown>>();
  reply = pending.promise;
  await advance(5000);
  expect(page.text()).not.toContain("Travel");
  expect(page.text()).toContain("Checking account sharing");
  expect(field(page.root, "API key")).toBe(input);
  pending.resolve(failure(503, "offline", "unreachable"));
  await settle();
  expect(page.text()).not.toContain("Travel");
  expect(page.text()).toContain("Could not check account sharing.");
  reply = sharing([computer("Desk", [])]);
  await click(must(labelled(page.root, "Try again"), "retry sharing"));
  expect(page.text()).toContain("No linked computer is set to receive new accounts.");
  expect(field(page.root, "API key")).toBe(input);
  expect(w.changes()).toEqual([]);
  await page.unmount();
});

test("private mode keeps the sharing count without naming computers", async () => {
  const w = world({ privacy: true, reply: (c) => (c.path === "/devices" ? sharing() : undefined) });
  const page = await w.mount(<AddAccountPage />);
  expect(page.text()).toContain("2 of 4 linked computers");
  for (const d of computers) expect(page.text()).not.toContain(d.name);
  await page.unmount();
});

const linkedLaptop = {
  state: "linked",
  core_id: "abc",
  name: "Laptop",
  home: { name: "Studio", address: "https://studio.example" },
};
const linkedDevice = ok({ ...linkedLaptop, connection: "online" });
const keepLabel = "Keep on this computer";
async function keepHere(root: FakeNode) {
  const box = field(root, keepLabel);
  expect(box.checked).toBe(false);
  box.checked = true;
  await act(async () => {
    box.dispatchEvent(new Event("change"));
  });
}

async function pickFiles(section: FakeNode, ...names: string[]) {
  const picker = must(all(section, "input")[0], "file picker");
  Object.defineProperty(picker, "files", {
    configurable: true,
    value: names.map((name) => new File(["{}"], name)),
  });
  await act(async () => {
    picker.dispatchEvent(new Event("change"));
  });
  await settle();
}

test("a CLIProxyAPI import keeps the selected placement for every file in the batch", async () => {
  const first = deferred<Reply<unknown>>();
  const done = ok({ imported: [], skipped: [] });
  const w = world({
    reply: (c) => {
      if (c.path === "/link") return linkedDevice;
      if (c.path === "/accounts/import") return first.promise;
    },
  });
  const page = await w.mount(<AddAccountPage />);
  const section = must(withAttr(page.root, "data-part", "auth-import")[0], "import");
  const keep = field(page.root, keepLabel);
  await keepHere(page.root);
  await pickFiles(section);
  expect(w.changes()).toEqual([]);
  await pickFiles(section, "one.json", "skip.txt", "two.json");
  expect(keep.disabled).toBe(true);
  expect(section.textContent).toContain("Accounts you import now stay on this computer.");
  first.resolve(done);
  await settle();
  expect(keep.disabled).toBe(false);
  expect(keep.checked).toBe(true);
  expect(w.calls.filter((c) => c.path === "/accounts/import").map((c) => c.body)).toEqual([
    { name: "one.json", content: "{}", only_here: true },
    { name: "two.json", content: "{}", only_here: true },
  ]);
  await page.unmount();
});

test("CLIProxyAPI imports keep the default at home and on a linked computer with the switch off", async () => {
  for (const link of [local, linkedDevice]) {
    const w = world({
      reply: (c) => {
        if (c.path === "/link") return link;
        if (c.path === "/accounts/import") return ok({ imported: [], skipped: [] });
      },
    });
    const page = await w.mount(<AddAccountPage />);
    const section = must(withAttr(page.root, "data-part", "auth-import")[0], "import");
    expect(section.textContent.includes("Accounts you import now may move to your home.")).toBe(
      link === linkedDevice,
    );
    await pickFiles(section, "default.json");
    expect(w.calls.find((c) => c.path === "/accounts/import")?.body).toEqual({
      name: "default.json",
      content: "{}",
    });
    await page.unmount();
  }
});

test("a subscription can stay here before sign-in opens, and Add another restores the default", async () => {
  const w = world({ reply: (c) => (c.path === "/link" ? linkedDevice : loginDone(c)) });
  const page = await w.mount(<AddAccountPage />);
  expect(page.text()).toContain("all accounts");
  expect(page.text()).toContain("Studio · Online");
  await keepHere(page.root);
  await begin(page.root, "Claude subscription");
  expect(w.posts()[0]?.body).toMatchObject({ method: "browser", only_here: true });
  await click(must(labelled(page.root, "Add another"), "add another"));
  expect(field(page.root, keepLabel).checked).toBe(false);
  await begin(page.root, "Claude subscription");
  expect(w.posts()[1]?.body).toEqual({ extension: "pluxy/claude", method: "browser", input: {} });
  await page.unmount();
});

test("a key keeps its placement through a failed check and a change of link", async () => {
  jest.useFakeTimers();
  let link = linkedDevice;
  const sent = deferred<Reply<unknown>>();
  const w = world({
    reply: (c) => {
      if (c.path === "/link") return link;
      if (c.method === "POST" && c.path === "/accounts") return sent.promise;
    },
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "API key");
  await type(field(page.root, "API key"), "example");
  await keepHere(page.root);
  const preview = must(withAttr(page.root, "data-part", "sharing-preview")[0], "sharing");
  expect(all(preview, "a")).toHaveLength(0);
  expect(preview.textContent).toContain("Studio · Online");
  link = ok({ ...linkedLaptop, connection: "offline" });
  await advance(5000);
  expect(page.text()).toContain("Studio · Offline");
  expect(field(page.root, keepLabel).checked).toBe(true);
  link = failure(503, "offline", "unreachable");
  await advance(5000);
  expect(page.text()).toContain("Could not check account sharing.");
  expect(page.text()).not.toContain("Studio");
  expect(field(page.root, keepLabel).checked).toBe(true);
  link = local;
  await click(must(labelled(page.root, "Try again"), "retry"));
  expect(field(page.root, keepLabel).checked).toBe(true);
  link = linkedDevice;
  await advance(5000);
  expect(field(page.root, keepLabel).checked).toBe(true);
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).not.toContain(keepLabel);
  expect(w.posts().map((p) => p.body)).toEqual([
    { extension: "pluxy/claude", method: "api_key", input: { api_key: "example" }, only_here: true },
  ]);
  sent.resolve(ok({ login: login("done") }));
  await page.unmount();
});

test("private mode shows the home connection without the name or address", async () => {
  const w = world({ privacy: true, reply: (c) => (c.path === "/link" ? linkedDevice : undefined) });
  const page = await w.mount(<AddAccountPage />);
  expect(page.text()).toContain("Your home · Online");
  expect(page.text()).not.toContain(linkedLaptop.home.name);
  expect(page.text()).not.toContain(linkedLaptop.home.address);
  await page.unmount();
});

test("Setup can keep a new sign-in here even when sharing cannot be checked", async () => {
  const w = world({
    reply: (c) => (c.path === "/link" ? failure(503, "offline", "unreachable") : loginDone(c)),
  });
  const page = await w.mount(<AddAccountPage embedded providers={[{ id: "pluxy/claude" }]} />);
  await keepHere(page.root);
  await begin(page.root, "Claude subscription");
  expect(w.posts()[0]?.body).toMatchObject({ only_here: true });
  await page.unmount();
});

test("only a linked device offers to keep an account here when sharing is known", async () => {
  const page = await world().mount(<AddAccountPage />);
  expect(withAttr(page.root, "data-part", "sharing-preview")).toHaveLength(0);
  expect(page.text()).not.toContain(keepLabel);
  await page.unmount();
  const w = world({
    reply: (c) => {
      if (c.path === "/devices") return sharing();
      if (c.path === "/link") return linkedDevice;
    },
  });
  const linked = await w.mount(<AddAccountPage />);
  expect(linked.text()).toContain("your home");
  expect(linked.text()).toContain(keepLabel);
  expect(linked.text()).not.toContain("Travel");
  await linked.unmount();
});

test("a provider is named as AccountRow names it, never by its package ID, and given providers show alone, in order", () => {
  const all3 = groupMethods(EXTENSIONS);
  expect(all3.map((g) => [g.extension, g.title, g.rows.map((r) => r.id)])).toEqual([
    ["pluxy/claude", "Claude", ["pluxy/claude/browser", "pluxy/claude/api_key"]],
    ["pluxy/codex", "ChatGPT (Codex)", ["pluxy/codex/device"]],
    ["pluxy/gemini", "Gemini", ["pluxy/gemini/api_key"]],
  ]);
  const two = groupMethods(EXTENSIONS, [
    { id: "pluxy/gemini" },
    { id: "pluxy/claude" },
    { id: "pluxy/missing" },
  ]);
  expect(two.map((g) => [g.extension, g.title])).toEqual([
    ["pluxy/gemini", "Gemini"],
    ["pluxy/claude", "Claude"],
  ]);
});

test("providers carry the guided setup's own names: a title replaces the plain name, in the given order", async () => {
  const ext = (extension: string, methods: LoginMethod[]) => ({ extension, methods });
  const extensions = [
    ext("pluxy/claude", [browser]),
    ext("pluxy/codex", [device]),
    ext("pluxy/openai-compatible", [apiKey]),
    ext("acme/custom", [apiKey]),
  ];
  const providers = [
    { id: "pluxy/openai-compatible", title: "Another service with an API key" },
    { id: "pluxy/codex", title: "ChatGPT (Codex)" },
    { id: "acme/custom", title: "Acme AI" },
    { id: "pluxy/claude" },
  ];
  expect(groupMethods(extensions, providers).map((g) => [g.extension, g.title])).toEqual([
    ["pluxy/openai-compatible", "Another service with an API key"],
    ["pluxy/codex", "ChatGPT (Codex)"],
    ["acme/custom", "Acme AI"],
    ["pluxy/claude", "Claude"],
  ]);
  const w = world({ methods: [ok({ extensions })] });
  const page = await w.mount(<AddAccountPage embedded providers={providers} />);
  const headings = all(page.root, "h2").map((h) => h.textContent);
  expect(headings).toEqual(["Another service with an API key", "ChatGPT (Codex)", "Acme AI", "Claude"]);
  expect(page.text()).not.toContain("OpenAI Compatible");
});

test("Add an account asks for no ID: the providers are tiles, and a provider's ways are rows with Start", async () => {
  const w = world();
  const page = await w.mount(<AddAccountPage />);
  const text = page.text();
  expect(text).toContain("Add an account");
  expect(choosingWay(page.root)).toBe(false);
  for (const word of ["Claude", "ChatGPT (Codex)", "Gemini"]) expect(text).toContain(word);
  expect(withAttr(page.root, "data-part", "provider-tile")).toHaveLength(3);
  expect(buttons(page.root).filter((b) => b.textContent === "Start")).toHaveLength(0);
  await click(must(tile(page.root, "Claude"), "Claude tile"));
  const ways = page.text();
  expect(choosingService(page.root)).toBe(false);
  expect(choosingWay(page.root)).toBe(true);
  for (const word of [
    "Claude subscription",
    "Sign in with your account in your browser.",
    "Paste an API key from the service.",
    "Recommended",
  ])
    expect(ways).toContain(word);
  expect(ways).not.toContain("Get a code to enter on another device");
  expect(ways).not.toContain("ChatGPT");
  expect(withAttr(page.root, "data-part", "method")).toHaveLength(2);
  expect(withAttr(page.root, "class", "method-badge")).toHaveLength(1);
  expect(attr(start(page.root, "Claude subscription", true), "aria-label")).toBe(
    "Start: Claude subscription (Recommended)",
  );
  expect(attr(start(page.root, "API key"), "aria-label")).toBe("Start: API key");
  expect(text).not.toContain("pluxy/");
  expect(ways).not.toContain("pluxy/");
  expect(ways).not.toMatch(/Account ID|acc_/);
  expect(
    all(page.root, "input").filter((i) => !["file", "checkbox"].includes(attr(i, "type") ?? "")),
  ).toEqual([]);
  expect(buttons(page.root).filter((b) => b.textContent === "Start")).toHaveLength(2);
  await click(must(labelled(page.root, "All AI services"), "All AI services"));
  expect(choosingWay(page.root)).toBe(false);
  expect(withAttr(page.root, "data-part", "provider-tile")).toHaveLength(3);
});

test("every AI service is one tile, the four main kinds first, with no More", async () => {
  const ext = (extension: string) => ({ extension, methods: [apiKey] });
  const names = [
    "pluxy/xai",
    "pluxy/kimi",
    "pluxy/gemini",
    "pluxy/openai-compatible",
    "pluxy/codex",
    "pluxy/claude",
    "pluxy/devin",
  ];
  const w = world({ methods: [ok({ extensions: names.map(ext) })] });
  const page = await w.mount(<AddAccountPage />);
  const titles = () =>
    withAttr(page.root, "data-part", "provider-tile").map((n) => attr(n, "data-extension"));
  expect(buttons(page.root).some((b) => b.textContent.includes("More"))).toBe(false);
  expect(titles()).toEqual([
    "pluxy/claude",
    "pluxy/codex",
    "pluxy/xai",
    "pluxy/gemini",
    "pluxy/kimi",
    "pluxy/openai-compatible",
    "pluxy/devin",
  ]);
  await click(must(tile(page.root, "Kimi Code"), "Kimi Code tile"));
  expect(choosingWay(page.root)).toBe(false);
  expect(labelled(page.root, "Start")).toBeUndefined();
  expect(
    withAttr(page.root, "data-part", "method-group").flatMap((g) => all(g, "h2").map((h) => h.textContent)),
  ).toEqual(["Kimi Code"]);
});

test("one provider with ways has no tile step, and a provider with none is not offered", async () => {
  const w = world({
    methods: [
      ok({
        extensions: [
          { extension: "pluxy/claude", methods: [browser] },
          { extension: "pluxy/devin", methods: [] },
        ],
      }),
    ],
  });
  const page = await w.mount(<AddAccountPage />);
  expect(choosingWay(page.root)).toBe(true);
  expect(choosingService(page.root)).toBe(false);
  expect(labelled(page.root, "All AI services")).toBeUndefined();
  expect(page.text()).not.toContain("Recommended");
  expect(attr(start(page.root, "Claude subscription"), "data-variant")).toBe("primary");
});

test("the ways are grouped by how they are paid, and only a method named api_key counts as paid per use", async () => {
  const token: LoginMethod = {
    method: "token",
    kind: "api_key",
    label: "Access token",
    inputs: [{ name: "token", label: "Token", secret: true }],
  };
  const w = world({
    methods: [ok({ extensions: [{ extension: "pluxy/claude", methods: [browser, apiKey, token] }] })],
  });
  const page = await w.mount(<AddAccountPage />);
  const groups = withAttr(page.root, "data-part", "method-pay").map((g) => [
    attr(g, "data-pay"),
    all(g, "h3")[0]?.textContent,
    all(g, "strong").map((n) => n.textContent.replace("Recommended", "").trim()),
  ]);
  expect(groups).toEqual([
    ["subscription", "With your subscription", ["Claude subscription"]],
    ["key", "With an API key, paid per use", ["API key"]],
    ["other", "Other ways", ["Access token"]],
  ]);
});

test("a way that declares its access is grouped by it, whatever it is pasted as", async () => {
  const setupToken: LoginMethod = {
    method: "setup_token",
    kind: "api_key",
    access: "subscription",
    label: "Setup token",
    inputs: [{ name: "setup_token", label: "Token from claude setup-token", secret: true }],
  };
  const w = world({
    methods: [
      ok({
        extensions: [
          {
            extension: "pluxy/claude",
            methods: [browser, { ...apiKey, access: "key" }, setupToken],
          },
        ],
      }),
    ],
  });
  const page = await w.mount(<AddAccountPage />);
  const groups = withAttr(page.root, "data-part", "method-pay").map((g) => [
    attr(g, "data-pay"),
    all(g, "strong").map((n) => n.textContent.replace("Recommended", "").trim()),
  ]);
  expect(groups).toEqual([
    ["subscription", ["Claude subscription", "Setup token"]],
    ["key", ["API key"]],
  ]);
});

test("each way says what it is for, and ways most people never need wait under Other ways", async () => {
  const codex = (method: string, label: string, about: string, more = false): LoginMethod => ({
    method,
    kind: "browser",
    access: "subscription",
    label,
    about,
    ...(more ? { more } : {}),
  });
  const w = world({
    methods: [
      ok({
        extensions: [
          {
            extension: "pluxy/codex",
            methods: [
              codex("browser", "ChatGPT in your browser", "Sign in as Codex does."),
              codex("siwc", "ChatGPT for other apps", "Names pluxy as the app using your plan.", true),
            ],
          },
        ],
      }),
    ],
  });
  const page = await w.mount(<AddAccountPage />);
  const [main] = all(page.root, "ul").filter((u) => attr(u, "aria-label") === "Ways to add it");
  expect(main?.textContent).toContain("ChatGPT in your browser");
  expect(main?.textContent).toContain("Sign in as Codex does.");
  expect(main?.textContent).not.toContain("ChatGPT for other apps");
  const [more] = withAttr(page.root, "data-part", "method-more");
  expect(all(more as FakeNode, "summary")[0]?.textContent).toBe("1 other way");
  expect(more?.textContent).toContain("ChatGPT for other apps");
  expect(more?.textContent).toContain("Names pluxy as the app using your plan.");
});

test("one way to pay shows no group heading", async () => {
  const w = world({ methods: [ok({ extensions: [{ extension: "pluxy/gemini", methods: [apiKey] }] })] });
  const page = await w.mount(<AddAccountPage />);
  expect(all(page.root, "h3")).toHaveLength(0);
  expect(withAttr(page.root, "data-part", "method-pay")).toHaveLength(1);
});

test("the quota-only choice sits below the ways, and goes once a way is picked", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await click(must(tile(page.root, "Claude"), "Claude tile"));
  const group = must(withAttr(page.root, "data-part", "method-group")[0], "method group");
  const order = group.childNodes.map((n) => attr(n, "data-part") ?? attr(n, "class"));
  expect(order.at(-1)).toBe("quota-only-choice");
  expect(quotaOnlyBox(page.root)).toHaveLength(1);
  await click(start(page.root, "API key"));
  expect(quotaOnlyBox(page.root)).toHaveLength(0);
});

test("a service that is not installed is a tile that installs it before offering its ways", async () => {
  const w = world({
    methods: [ok({ extensions: [{ extension: "pluxy/codex", methods: [device] }] })],
    reply: (c) =>
      c.method === "GET" && c.path === "/setup"
        ? ok({
            picks: [
              {
                id: "pluxy/claude",
                kind: "provider",
                title: "Claude",
                summary: "",
                installed: false,
                suggested: false,
              },
            ],
          })
        : c.method === "POST" && c.path === "/setup/apply"
          ? ok({ results: [{ id: "pluxy/claude", status: "done" }] })
          : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  expect(page.text()).toContain("Not installed yet: pluxy installs it first");
  const missing = must(
    withAttr(page.root, "data-missing", "").find((n) => attr(n, "data-extension") === "pluxy/claude"),
    "Claude tile to install",
  );
  expect(w.calls.some((c) => c.path === "/setup/apply")).toBe(false);
  await click(missing);
  expect(page.text()).toContain("Install Claude?");
  expect(w.calls.some((c) => c.path === "/setup/apply")).toBe(false);
  await click(must(labelled(page.root, "Install and continue"), "Install and continue"));
  const [applied] = w.calls.filter((c) => c.path === "/setup/apply");
  expect(applied?.body).toEqual({ picks: ["pluxy/claude"] });
});

const CLAUDE_GATE: Gate = {
  id: "pluxy/claude",
  version: "1.0.0",
  title: "Claude",
  summary: "Talks to Claude.",
  kinds: ["provider"],
  permissions: ["network.outbound"],
  sha256: "ab".repeat(32),
  source: { kind: "registry", registry: "community", id: "pluxy/claude" },
  tier: "unverified",
  notice: "It runs as you.",
};

async function unverifiedService(gate: Gate = CLAUDE_GATE, consented?: (call: Call) => Reply<unknown>) {
  const w = world({
    methods: [ok({ extensions: [{ extension: "pluxy/codex", methods: [device] }] })],
    reply: (c) => {
      if (c.method === "GET" && c.path === "/setup")
        return ok({
          picks: [
            {
              id: "pluxy/claude",
              kind: "provider",
              title: "Claude",
              summary: "",
              installed: false,
              suggested: false,
            },
          ],
        });
      if (c.method !== "POST" || c.path !== "/setup/apply") return undefined;
      if ((c.body as { consents?: unknown }).consents === undefined)
        return ok({ results: [{ id: "pluxy/claude", status: "unverified", gate }] });
      return consented?.(c) ?? ok({ results: [{ id: "pluxy/claude", status: "done" }] });
    },
  });
  const page = await w.mount(<AddAccountPage />);
  const missing = must(
    withAttr(page.root, "data-missing", "").find((n) => attr(n, "data-extension") === "pluxy/claude"),
    "Claude tile to install",
  );
  await click(missing);
  await click(must(labelled(page.root, "Install and continue"), "Install and continue"));
  return { w, page };
}

const consentDialog = (root: FakeNode) => must(withAttr(root, "data-part", "dialog")[0], "consent dialog");
const applied = (w: { calls: Call[] }) => w.calls.filter((c) => c.path === "/setup/apply").map((c) => c.body);

test("an unverified service asks through the consent dialog with core's facts before anything is installed", async () => {
  const { w, page } = await unverifiedService();
  expect(page.text()).toContain("pluxy cannot check who made Claude.");
  expect(withAttr(page.root, "data-part", "dialog")).toHaveLength(0);
  await click(must(labelled(page.root, "Install anyway"), "Install anyway"));
  const shown = consentDialog(page.root).textContent;
  expect(shown).toContain("Install Claude?");
  expect(shown).toContain("version 1.0.0");
  expect(shown).toContain("Talks to Claude.");
  expect(applied(w)).toEqual([{ picks: ["pluxy/claude"] }]);
});

test("confirming the dialog sends the consent bound to the gate's digest and version, with no allow_unverified", async () => {
  const { w, page } = await unverifiedService();
  await click(must(labelled(page.root, "Install anyway"), "Install anyway"));
  await click(must(labelled(consentDialog(page.root), "Install anyway"), "dialog Install anyway"));
  expect(applied(w)).toEqual([
    { picks: ["pluxy/claude"] },
    {
      picks: ["pluxy/claude"],
      consents: [{ id: "pluxy/claude", version: "1.0.0", expect_sha256: "ab".repeat(32) }],
    },
  ]);
  expect(withAttr(page.root, "data-part", "dialog")).toHaveLength(0);
  expect(page.text()).toContain("Installed. Starting Claude…");
});

test("Cancel in the dialog installs nothing", async () => {
  const { w, page } = await unverifiedService();
  await click(must(labelled(page.root, "Install anyway"), "Install anyway"));
  await click(must(labelled(consentDialog(page.root), "Cancel"), "Cancel"));
  expect(withAttr(page.root, "data-part", "dialog")).toHaveLength(0);
  expect(applied(w)).toEqual([{ picks: ["pluxy/claude"] }]);
  expect(labelled(page.root, "Install anyway")).toBeDefined();
});

test("a package that changed since its gate keeps the dialog open with core's message", async () => {
  const changed =
    "registry community now offers pluxy/claude 1.0.0 with other files than the ones you were shown. Nothing was installed; look at it again before installing";
  const { page } = await unverifiedService(CLAUDE_GATE, () =>
    ok({ results: [{ id: "pluxy/claude", status: "error", error: changed }] }),
  );
  await click(must(labelled(page.root, "Install anyway"), "Install anyway"));
  await click(must(labelled(consentDialog(page.root), "Install anyway"), "dialog Install anyway"));
  expect(consentDialog(page.root).textContent).toContain(changed);
  expect(page.text()).not.toContain("Installed. Starting Claude…");
});

test("a gate with no digest shows its facts and points to Extensions, with nothing to confirm", async () => {
  const { w, page } = await unverifiedService({ ...CLAUDE_GATE, sha256: undefined });
  await click(must(labelled(page.root, "Install anyway"), "Install anyway"));
  const open = consentDialog(page.root);
  expect(open.textContent).toContain("version 1.0.0");
  expect(open.textContent).toContain("Install it from the Extensions page.");
  expect(labelled(open, "Install anyway")).toBeUndefined();
  expect(applied(w)).toHaveLength(1);
});

test("sign-in methods: loading, failed with Try again, and no provider with Open Extensions", async () => {
  const slow = world({ methods: [ok()] });
  slow.calls.length = 0;
  const host = world({
    reply: (c) => (c.path === "/login-methods" ? (new Promise(() => {}) as never) : undefined),
  });
  const loading = await host.mount(<AddAccountPage />);
  expect(loading.text()).toContain("Loading sign-in methods…");
  expect(loading.text()).not.toContain("There is no AI service");
  await loading.unmount();

  const broken = world({
    methods: [failure(502, "bad_gateway", "core hiccup"), ok({ extensions: EXTENSIONS })],
  });
  const failed = await broken.mount(<AddAccountPage />);
  expect(failed.text()).toContain("Could not read the sign-in methods.");
  await click(must(labelled(failed.root, "Try again"), "Try again"));
  expect(choosingService(failed.root)).toBe(true);

  const none = world({ methods: [ok({ extensions: [{ extension: "pluxy/devin", methods: [] }] })] });
  const empty = await none.mount(<AddAccountPage />);
  expect(empty.text()).toContain("There is no AI service to sign in with yet.");
  expect(empty.text()).toContain("Add one in Extensions.");
  const link = all(empty.root, "a").find((a) => a.textContent === "Open Extensions");
  expect(attr(must(link, "Open Extensions"), "href")).toBe("#/extensions");
});

test("an API-key account is added with no id sent, and its sign-in form keeps the key secret", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("done", { method: "api_key" }) })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "API key");
  const key = field(page.root, "API key");
  expect(attr(key, "type")).toBe("password");
  expect(attr(key, "autoComplete") ?? attr(key, "autocomplete")).toBe("new-password");
  expect(labelled(page.root, "Load from file")).toBeDefined();
  await type(key, "sk-test-1");
  await submit(must(all(page.root, "form")[0], "form"));
  const [post] = w.posts();
  expect(post?.body).toEqual({
    extension: "pluxy/claude",
    method: "api_key",
    input: { api_key: "sk-test-1" },
  });
  expect(post?.body).not.toHaveProperty("id");
});

const quotaOnlyBox = (root: FakeNode) =>
  all(root, "input").filter(
    (i) => attr(i, "type") === "checkbox" && i.parentNode?.textContent === "Only show its quota",
  );

test("Only show its quota is offered unticked, and a ticked box adds the account as quota only", async () => {
  const w = world({
    accounts: [
      account({ id: "peer", kind: "api_key", label: "Work" }),
      account({ kind: "api_key", quota_only: true }),
    ],
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("done", { method: "api_key" }) })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await click(must(tile(page.root, "Claude"), "Claude tile"));
  const [box] = quotaOnlyBox(page.root);
  if (!box) throw new Error("no Only show its quota box");
  expect(box.checked).toBe(false);
  expect(page.text()).toContain("pluxy shows the account's quota and sends it no requests.");
  box.checked = true;
  await act(async () => {
    box.dispatchEvent(new Event("change"));
  });
  expect(page.text()).not.toContain("in one pool");
  await click(start(page.root, "API key"));
  await type(field(page.root, "API key"), "sk-test-1");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(w.posts().map((p) => p.body)).toEqual([
    { extension: "pluxy/claude", method: "api_key", input: { api_key: "sk-test-1" }, quota_only: true },
  ]);
  expect(page.text()).toContain("pluxy shows the account's quota and sends it no requests.");
  expect(page.text()).not.toContain("pools it with");
});

test("a quota reader's provider says its accounts only show their quota, with no box to tick", async () => {
  const w = world({
    reply: (c) =>
      c.method === "GET" && c.path === "/packages"
        ? ok({ packages: [{ id: "pluxy/claude", kinds: ["quota_reader"] }] })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await click(must(tile(page.root, "Claude"), "Claude tile"));
  expect(quotaOnlyBox(page.root)).toHaveLength(0);
  expect(page.text()).toContain("Accounts of Claude only show their quota; pluxy sends them no requests.");
});

test("Add another and another provider start with Only show its quota unticked", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("done", { method: "api_key" }) })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  const tick = async () => {
    const [box] = quotaOnlyBox(page.root);
    if (!box) throw new Error("no Only show its quota box");
    box.checked = true;
    await act(async () => {
      box.dispatchEvent(new Event("change"));
    });
  };
  await click(must(tile(page.root, "Claude"), "Claude tile"));
  await tick();
  await click(start(page.root, "API key"));
  await type(field(page.root, "API key"), "sk-test-1");
  await submit(must(all(page.root, "form")[0], "form"));
  await click(must(labelled(page.root, "Add another"), "Add another"));
  expect(quotaOnlyBox(page.root).map((b) => b.checked)).toEqual([false]);

  await tick();
  await click(must(labelled(page.root, "All AI services"), "All AI services"));
  await click(must(tile(page.root, "Gemini"), "Gemini tile"));
  expect(quotaOnlyBox(page.root).map((b) => b.checked)).toEqual([false]);
});

test("embedded, the add flow offers no quota-only box", async () => {
  const page = await world().mount(<AddAccountPage embedded providers={[{ id: "pluxy/gemini" }]} />);
  expect(quotaOnlyBox(page.root)).toHaveLength(0);
});

test("optional inputs sit under More options; required ones do not", async () => {
  const w = world();
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "API key");
  const more = must(all(page.root, "details")[0], "More options");
  expect(must(all(more, "summary")[0], "summary").textContent).toBe("More options");
  const inside = all(more, "input").map((i) => attr(i, "type"));
  expect(inside).toEqual(["text"]);
  expect(more.textContent).toContain("Base URL");
  expect(more.textContent).not.toContain("API key");
  expect(all(more, "input").includes(field(page.root, "API key"))).toBe(false);
  expect(attr(field(page.root, "Base URL"), "required")).toBeUndefined();
});

test("Cancel stops a browser sign-in and goes back to the methods at once", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("Waiting for sign-in…");
  expect(labelled(page.root, "Open sign-in page")).toBeDefined();
  expect(labelled(page.root, "Copy link")).toBeDefined();
  expect(page.text()).toContain("Address the browser ended on");
  expect(labelled(page.root, "Continue")).toBeDefined();
  await click(must(labelled(page.root, "Cancel"), "Cancel"));
  expect(w.changes()).toContain("DELETE /logins/login-1");
  expect(choosingWay(page.root)).toBe(true);
  expect(page.text()).not.toContain("Sign-in cancelled");
  expect(buttons(page.root).filter((b) => b.textContent === "Start")).toHaveLength(2);
  expect(w.posts()).toHaveLength(1);
});

test("a browser method whose only start input is optional starts at once and sends no input", async () => {
  const withPort: LoginMethod = {
    ...browser,
    inputs: [{ name: "callback_port", label: "Callback port", optional: true }],
  };
  const w = world({
    methods: [
      ok({
        extensions: [{ extension: "pluxy/claude", methods: [withPort, apiKey] }, ...EXTENSIONS.slice(1)],
      }),
    ],
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("Waiting for sign-in…");
  expect(page.text()).not.toContain("Callback port");
  expect(w.posts()).toHaveLength(1);
  expect(w.posts()[0]?.body).toMatchObject({ extension: "pluxy/claude", method: "browser", input: {} });
});

test("a refused Cancel says why and stays", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : c.method === "DELETE"
          ? failure(400, "invalid_request", "Action refused")
          : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  await click(must(labelled(page.root, "Cancel"), "Cancel"));
  expect(page.text()).toContain("Action refused");
  expect(choosingWay(page.root)).toBe(false);
});

test("a device sign-in shows its code large, with Copy code and Open sign-in page, and the time left", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({
            login: login("pending", {
              method: "device",
              prompt: {
                kind: "device",
                user_code: "TEST-1234",
                verification_uri: "https://x.example/device",
                expires_in: 90,
              },
            }),
          })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "ChatGPT sign-in");
  const code = must(
    all(page.root, "strong").find((n) => attr(n, "data-part") === "device-code"),
    "code",
  );
  expect(code.textContent).toBe("TEST-1234");
  expect(labelled(page.root, "Copy code")).toBeDefined();
  expect(labelled(page.root, "Open sign-in page")).toBeDefined();
  expect(labelled(page.root, "Copy link")).toBeUndefined();
  expect(page.text()).toMatch(/Time left: 1:30/);
});

test("when the sign-in is done: Added, the name pluxy has, Save name, Open account and Add another", async () => {
  const w = world({
    accounts: [account({ label: "alice@example.com" })],
    reply: (c) => (c.method === "POST" && c.path === "/accounts" ? ok({ login: login("done") }) : undefined),
  });
  let added = "";
  const page = await w.mount(<AddAccountPage onSuccess={(id) => (added = id)} />);
  await begin(page.root, "Claude subscription");
  expect(added).toBe("acc_1a2b3c4d");
  expect(page.text()).toContain("Added alice@example.com.");
  const name = field(page.root, "Name");
  expect(name.value).toBe("alice@example.com");
  expect(labelled(page.root, "Save name")?.disabled).toBe(true);
  const open = all(page.root, "a").find((a) => a.textContent === "Open account");
  expect(attr(must(open, "Open account"), "href")).toBe("#/accounts/acc_1a2b3c4d");

  await type(name, "  Work Claude ");
  expect(labelled(page.root, "Save name")?.disabled).toBe(false);
  await submit(must(all(page.root, "form")[0], "form"));
  const patch = w.calls.find((c) => c.method === "PATCH");
  expect(patch).toEqual({ method: "PATCH", path: "/accounts/acc_1a2b3c4d", body: { label: "Work Claude" } });
  expect(page.text()).toContain("Saved.");
  expect(labelled(page.root, "Save name")?.disabled).toBe(true);

  await click(must(labelled(page.root, "Add another"), "Add another"));
  expect(choosingWay(page.root)).toBe(true);
  expect(w.posts()).toHaveLength(1);
});

test("an API-key account has no name yet: the field is empty with an example, and a name is optional", async () => {
  const w = world({
    accounts: [account()],
    reply: (c) => (c.method === "POST" && c.path === "/accounts" ? ok({ login: login("done") }) : undefined),
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  const name = field(page.root, "Name");
  expect(name.value).toBe("");
  expect(attr(name, "placeholder")).toBe("For example: Work OpenRouter");
  expect(page.text()).toContain("Added your Claude account.");
  expect(page.text()).not.toContain("acc_");
  expect(labelled(page.root, "Save name")?.disabled).toBe(true);
  expect(w.changes()).toEqual(["POST /accounts"]);
});

test("a name over 64 characters is refused before anything is sent; a name may be taken away", async () => {
  const w = world({
    accounts: [account({ label: "alice@example.com" })],
    reply: (c) => (c.method === "POST" && c.path === "/accounts" ? ok({ login: login("done") }) : undefined),
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  await type(field(page.root, "Name"), "x".repeat(65));
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).toContain("Use at most 64 characters.");
  expect(w.changes()).toEqual(["POST /accounts"]);
  await type(field(page.root, "Name"), "");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(w.calls.find((c) => c.method === "PATCH")?.body).toEqual({ label: "" });
});

test("a name core refuses is said, masked in privacy mode", async () => {
  const w = world({
    privacy: true,
    accounts: [account({ label: "alice@example.com" })],
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("done") })
        : c.method === "PATCH"
          ? failure(409, "conflict", "alice@example.com is taken")
          : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).not.toContain("alice");
  await type(field(page.root, "Name"), "Work");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).not.toContain("alice");
  expect(page.text()).toContain("is taken");
});

test("embedded: no page title, no CLIProxyAPI import and nothing to fill in once added; providers narrows the ways", async () => {
  const w = world({
    accounts: [account({ label: "alice@example.com" })],
    reply: (c) => (c.method === "POST" && c.path === "/accounts" ? ok({ login: login("done") }) : undefined),
  });
  const page = await w.mount(<AddAccountPage embedded providers={[{ id: "pluxy/gemini" }]} />);
  expect(page.text()).not.toContain("Add an account");
  expect(page.text()).not.toContain("Import from CLIProxyAPI");
  expect(page.text()).toContain("Gemini");
  expect(page.text()).not.toContain("Claude");
  expect(page.text()).not.toContain("Codex");
  expect(buttons(page.root).some((b) => b.textContent === "Start")).toBe(false);
  expect(buttons(page.root).filter((b) => b.textContent === "Cancel")).toHaveLength(0);
  await type(field(page.root, "API key"), "k");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).toContain("Added");
  expect(page.text()).not.toContain("Open account");
  expect(labelled(page.root, "Save name")).toBeUndefined();
  expect(labelled(page.root, "Add another")).toBeUndefined();
});

test("the page without embedded ends with the CLIProxyAPI import, quiet", async () => {
  const w = world();
  const page = await w.mount(<AddAccountPage />);
  expect(page.text()).toContain("Import from CLIProxyAPIIts sign-in files (.json), from its auth folder");
  expect(attr(must(labelled(page.root, "Choose files…"), "Choose files…"), "data-variant")).toBe("quiet");
});

test("with privacy on the Name field starts empty, shows the name only masked as its example, and never saves the mask", async () => {
  const w = world({
    privacy: true,
    accounts: [account({ label: "alice@example.com" })],
    reply: (c) => (c.method === "POST" && c.path === "/accounts" ? ok({ login: login("done") }) : undefined),
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  const name = field(page.root, "Name");
  expect(page.text()).not.toContain("alice");
  expect(name.value).toBe("");
  expect(attr(name, "placeholder")).toBe("al***@e***.com");
  expect(labelled(page.root, "Save name")?.disabled).toBe(true);
  await type(name, "x");
  expect(labelled(page.root, "Save name")?.disabled).toBe(false);
  await type(name, "");
  expect(labelled(page.root, "Save name")?.disabled).toBe(true);
  await type(name, "Work Claude");
  expect(labelled(page.root, "Save name")?.disabled).toBe(false);
  await submit(must(all(page.root, "form")[0], "form"));
  const patch = w.calls.find((c) => c.method === "PATCH");
  expect(patch?.body).toEqual({ label: "Work Claude" });
  expect(JSON.stringify(patch?.body)).not.toContain("***");
});

test("the guided setup's provider title names an unnamed account: Added your {title} account", async () => {
  const w = world({
    accounts: [account({ extension: "pluxy/codex" })],
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("done", { extension: "pluxy/codex", method: "device" }) })
        : undefined,
  });
  const page = await w.mount(
    <AddAccountPage embedded providers={[{ id: "pluxy/codex", title: "ChatGPT (Codex)" }]} />,
  );
  await begin(page.root, "ChatGPT sign-in");
  expect(page.text()).toContain("Added your ChatGPT (Codex) account.");
});

test("Cancel is there while the sign-in starts, leaves at once, and cancels the login when it arrives", async () => {
  const start1 = deferred<Reply<unknown>>();
  const w = world({
    reply: (c) => (c.method === "POST" && c.path === "/accounts" ? start1.promise : undefined),
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("Generating sign-in link…");
  await click(must(labelled(page.root, "Cancel"), "Cancel while starting"));
  expect(choosingWay(page.root)).toBe(true);
  expect(w.changes()).toEqual(["POST /accounts"]);
  start1.resolve(ok({ login: login("pending", { prompt: BROWSER_PROMPT }) }));
  await settle();
  expect(w.changes()).toEqual(["POST /accounts", "DELETE /logins/login-1"]);
  expect(choosingWay(page.root)).toBe(true);
});

test("Cancel says Cancelling… and cannot be pressed again while the request to cancel is out", async () => {
  const gone = deferred<Reply<unknown>>();
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : c.method === "DELETE"
          ? gone.promise
          : c.method === "GET" && c.path === "/logins/login-1"
            ? ok({ login: login("cancelled") })
            : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  await click(must(labelled(page.root, "Cancel"), "Cancel"));
  const waiting = must(labelled(page.root, "Cancelling…"), "Cancelling…");
  expect(waiting.disabled).toBe(true);
  expect(labelled(page.root, "Cancel")).toBeUndefined();
  expect(choosingWay(page.root)).toBe(false);
  gone.resolve({ status: 204 });
  await settle();
  expect(choosingWay(page.root)).toBe(true);
  expect(w.changes().filter((c) => c.startsWith("DELETE"))).toHaveLength(1);
});

test("a sign-in that finished before Cancel reached core goes to the done screen, not the methods", async () => {
  const w = world({
    accounts: [account({ label: "alice@example.com" })],
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : c.method === "GET" && c.path === "/logins/login-1"
          ? ok({ login: login("done") })
          : undefined,
  });
  let added = "";
  const page = await w.mount(<AddAccountPage onSuccess={(id) => (added = id)} />);
  await begin(page.root, "Claude subscription");
  await click(must(labelled(page.root, "Cancel"), "Cancel"));
  expect(w.changes()).toContain("DELETE /logins/login-1");
  expect(added).toBe("acc_1a2b3c4d");
  expect(page.text()).toContain("Added alice@example.com.");
  expect(choosingWay(page.root)).toBe(false);
  expect(labelled(page.root, "Add another")).toBeDefined();
});

test("Load from file puts text in the field and refuses a file that is not text, before it reaches the field", async () => {
  const w = world();
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "API key");
  const picker = all(page.root, "input").find(
    (i) => attr(i, "type") === "file" && attr(i, "aria-label") === "Load from file",
  );
  const choose = async (bytes: number[]) => {
    const input = must(picker, "file input") as FakeNode & { files?: unknown[] };
    const buffer = new Uint8Array(bytes).buffer;
    input.files = [
      {
        size: bytes.length,
        arrayBuffer: async () => buffer,
        text: async () => new TextDecoder().decode(buffer),
      },
    ];
    await act(async () => {
      input.dispatchEvent(new Event("change"));
    });
    await settle();
  };
  await choose([...new TextEncoder().encode("sk-from-file\n")]);
  expect(field(page.root, "API key").value).toBe("sk-from-file\n");
  await choose([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0xff, 0xfe]);
  expect(page.text()).toContain("That file is not text.");
  expect(field(page.root, "API key").value).toBe("sk-from-file\n");
  await choose([0x50, 0x4b, 0x00, 0x00, 0x01]);
  expect(page.text()).toContain("That file is not text.");
  expect(field(page.root, "API key").value).toBe("sk-from-file\n");
});

function flow(w: ReturnType<typeof world>, props: Partial<Parameters<typeof LoginFlow>[0]> = {}) {
  const seen = { reset: 0, success: [] as string[] };
  return {
    seen,
    mount: () =>
      w.mount(
        <LoginFlow
          extension="pluxy/claude"
          method={browser}
          onSuccess={(id) => seen.success.push(id)}
          onReset={() => seen.reset++}
          {...props}
        />,
      ),
  };
}

test("signing in to an account again sends to that account, and its different-account failure has its own sentence", async () => {
  const core =
    'the login signed in to a different account (its email differs from account "acc_1a2b3c4d"\'s); to use the other account, add it as a new one';
  const w = world({
    reply: (c) =>
      c.path === "/accounts/acc_1a2b3c4d/login"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : c.method === "GET" && c.path === "/logins/login-1"
          ? ok({ login: login("failed", { error: { code: "different_account", message: core } }) })
          : undefined,
  });
  jest.useFakeTimers();
  const f = flow(w, { existingAccountId: "acc_1a2b3c4d" });
  const page = await f.mount();
  expect(w.calls.map((c) => `${c.method} ${c.path}`)).toContain("POST /accounts/acc_1a2b3c4d/login");
  expect(w.posts()).toEqual([]);
  await advance(2000);
  expect(page.text()).toContain(
    "That was a different Claude account, so this one keeps its old sign-in. To use the other one, add it as a new account.",
  );
  expect(page.text()).not.toContain("Sign-in did not finish");
  const details = must(all(page.root, "details")[0], "Details");
  expect(must(all(details, "summary")[0], "summary").textContent).toBe("Details");
  expect(details.textContent).toContain("the login signed in to a different account");
  await click(must(labelled(page.root, "Try again"), "Try again"));
  expect(f.seen.reset).toBe(1);
});

test("adding an account pluxy already has adds none and offers to update the one it has", async () => {
  const core =
    'this sign-in is for account "Work", which pluxy already has, so no account was added; update that account\'s sign-in with it instead';
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : c.method === "GET" && c.path === "/logins/login-1"
          ? ok({
              login: login("failed", { error: { code: "same_account", message: core }, same_as: "acc_work" }),
            })
          : c.method === "POST" && c.path === "/logins/login-1/update-account"
            ? ok({ login: login("done", { account: "acc_work" }) })
            : undefined,
  });
  jest.useFakeTimers();
  const f = flow(w);
  const page = await f.mount();
  await advance(2000);
  expect(page.text()).toContain("pluxy already has this Claude account, so no second one was added.");
  expect(page.text()).not.toContain("Sign-in did not finish");
  expect(w.calls.some((c) => c.path === "/logins/login-1/update-account")).toBe(false);
  await click(must(labelled(page.root, "Update its sign-in"), "Update its sign-in"));
  expect(
    w.calls.filter((c) => c.method === "POST" && c.path === "/logins/login-1/update-account"),
  ).toHaveLength(1);
  expect(f.seen.success).toEqual(["acc_work"]);
});

test("a same-account ending can also be left alone", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({
            login: login("failed", {
              error: { code: "same_account", message: "already has it" },
              same_as: "acc_work",
            }),
          })
        : undefined,
  });
  const f = flow(w);
  const page = await f.mount();
  await click(must(labelled(page.root, "Cancel"), "Cancel"));
  expect(f.seen.reset).toBe(1);
  expect(f.seen.success).toEqual([]);
  expect(w.calls.some((c) => c.path === "/logins/login-1/update-account")).toBe(false);
});

const FIRST_MESSAGE = "Open the link and sign in; pluxy finishes the sign-in by itself.";
const WRONG_PASTE = "That address holds no sign-in code. Paste the whole address. 9:00 left.";
const listening = (message = FIRST_MESSAGE, expires_in = 600) => ({
  kind: "browser",
  url: "https://claude.example/sign-in?x=1",
  expires_in,
  message,
  inputs: [{ name: "redirect_url", label: "Address the browser ended on", optional: true }],
});

function signInWorld(fromThisComputer: boolean | undefined, first: Record<string, unknown>) {
  const where = fromThisComputer === undefined ? {} : { from_this_computer: fromThisComputer };
  let current: Record<string, unknown> = login("pending", { prompt: first, ...where });
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: current })
        : c.method === "GET" && c.path === "/logins/login-1"
          ? ok({ login: current })
          : undefined,
  });
  return {
    w,
    next: (more: Record<string, unknown>) => {
      current = login("pending", { ...more, ...where });
    },
    done: () => {
      current = login("done", where);
    },
  };
}

const parts = (root: FakeNode, name: string) => withAttr(root, "data-part", name);
const pasteForm = (root: FakeNode) => must(parts(root, "paste-redirect")[0], "paste form");
const inputPosts = (w: ReturnType<typeof world>) =>
  w.calls.filter((c) => c.method === "POST" && c.path === "/logins/login-1/input").map((c) => c.body);

test("from another computer a browser sign-in is a numbered guide that ends in a required paste and Finish sign-in", async () => {
  const s = signInWorld(false, listening());
  const page = await flow(s.w).mount();
  const steps = must(all(page.root, "ol")[0], "guide");
  expect(all(steps, "li").map((li) => li.textContent)).toEqual([
    "Open the sign-in page and sign in.",
    "Your browser then shows a page that cannot be reached. That is expected: pluxy runs on another computer.",
    "Copy that page's whole address from the address bar and paste it here.",
  ]);
  expect(page.text()).not.toContain(FIRST_MESSAGE);
  expect(all(page.root, "p").filter((p) => attr(p, "role") === "alert")).toHaveLength(0);
  expect(labelled(page.root, "Open sign-in page")).toBeDefined();
  expect(labelled(page.root, "Copy link")).toBeDefined();
  expect(all(page.root, "details")).toHaveLength(0);
  const paste = field(pasteForm(page.root), "Address of the page that could not be reached");
  expect(attr(paste, "required")).toBeDefined();
  expect(page.text()).not.toContain("Address the browser ended on");
  expect(labelled(page.root, "Finish sign-in")).toBeDefined();
  expect(labelled(page.root, "Continue")).toBeUndefined();
  expect(page.text()).not.toContain("Waiting for sign-in…");
  expect(page.text()).toMatch(/Time left: 10:00/);
  expect(labelled(page.root, "Cancel")).toBeDefined();
  await type(paste, "http://localhost:1455/auth/callback?code=c&state=s");
  await submit(pasteForm(page.root));
  expect(inputPosts(s.w)).toEqual([
    { input: { redirect_url: "http://localhost:1455/auth/callback?code=c&state=s" } },
  ]);
});

test("from another computer a wrong paste shows the provider's message above the field and keeps the guide", async () => {
  const s = signInWorld(false, listening());
  jest.useFakeTimers();
  const page = await flow(s.w).mount();
  await type(field(page.root, "Address of the page that could not be reached"), "http://localhost:1455/");
  await submit(pasteForm(page.root));
  s.next({ prompt: listening(WRONG_PASTE, 540) });
  await advance(2000);
  const form = pasteForm(page.root);
  const notice = must(
    all(form, "p").find((p) => attr(p, "role") === "alert"),
    "notice in the paste form",
  );
  expect(notice.textContent).toBe(WRONG_PASTE);
  expect(form.childNodes[0]).toBe(notice);
  expect(all(page.root, "ol")).toHaveLength(1);
  expect(field(form, "Address of the page that could not be reached").value).toBe("");
  expect(page.text()).toMatch(/Time left: 9:00/);
});

test("on pluxy's computer with every input optional, the sign-in waits by itself and the paste is folded under Page could not be reached?", async () => {
  const s = signInWorld(true, listening());
  jest.useFakeTimers();
  let added = "";
  const page = await flow(s.w, { onSuccess: (id) => (added = id) }).mount();
  expect(page.text()).toContain(FIRST_MESSAGE);
  expect(all(page.root, "ol")).toHaveLength(0);
  expect(labelled(page.root, "Open sign-in page")).toBeDefined();
  expect(labelled(page.root, "Copy link")).toBeDefined();
  expect(page.text()).toContain("Waiting for sign-in…");
  expect(page.text()).toMatch(/Time left: 10:00/);
  const fold = must(all(page.root, "details")[0], "disclosure");
  expect(must(all(fold, "summary")[0], "summary").textContent).toBe("Page could not be reached?");
  expect(attr(fold, "open")).toBeUndefined();
  const form = pasteForm(page.root);
  expect(all(fold, "form")).toEqual([form]);
  expect(attr(field(form, "Address of the page that could not be reached"), "required")).toBeDefined();
  expect(parts(fold, "more-options")).toHaveLength(0);
  expect(labelled(page.root, "Finish sign-in")).toBeDefined();
  s.done();
  await advance(2000);
  expect(added).toBe("acc_1a2b3c4d");
  expect(inputPosts(s.w)).toEqual([]);
});

test("an older core that does not say where the panel is counts as pluxy's computer", async () => {
  const page = await flow(signInWorld(undefined, listening()).w).mount();
  expect(must(all(page.root, "details")[0], "disclosure").textContent).toContain(
    "Page could not be reached?",
  );
  expect(all(page.root, "ol")).toHaveLength(0);
});

test("on pluxy's computer a wrong paste opens the fold, says what was wrong there, and keeps the first message", async () => {
  const s = signInWorld(true, listening());
  jest.useFakeTimers();
  const page = await flow(s.w).mount();
  await type(field(page.root, "Address of the page that could not be reached"), "nonsense");
  await submit(pasteForm(page.root));
  expect(inputPosts(s.w)).toEqual([{ input: { redirect_url: "nonsense" } }]);
  s.next({ prompt: listening(WRONG_PASTE, 540) });
  await advance(2000);
  const fold = must(all(page.root, "details")[0], "disclosure");
  expect(attr(fold, "open")).toBeDefined();
  const notice = must(
    all(fold, "p").find((p) => attr(p, "role") === "alert"),
    "notice in the fold",
  );
  expect(notice.textContent).toBe(WRONG_PASTE);
  expect(page.text()).toContain(FIRST_MESSAGE);
  expect(page.text().split(WRONG_PASTE)).toHaveLength(2);
  expect(page.text()).toMatch(/Time left: 9:00/);
});

test("on pluxy's computer with the paste required, the provider's message says why and the paste form is open", async () => {
  const busy =
    "Port 1455 is in use, so the sign-in cannot finish by itself. Paste the address the browser ends on.";
  const s = signInWorld(true, { ...BROWSER_PROMPT, message: busy });
  const page = await flow(s.w).mount();
  expect(page.text()).toContain(busy);
  expect(all(page.root, "ol")).toHaveLength(0);
  expect(all(page.root, "details")).toHaveLength(0);
  const form = pasteForm(page.root);
  expect(attr(field(form, "Address the browser ended on"), "required")).toBeDefined();
  expect(labelled(page.root, "Continue")).toBeDefined();
  expect(labelled(page.root, "Finish sign-in")).toBeUndefined();
  expect(page.text()).toContain("Waiting for sign-in…");
  expect(labelled(page.root, "Cancel")).toBeDefined();
});

test("another failure reads Sign-in did not finish, with core's reason", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({
            login: login("failed", {
              error: { code: "invalid_request", message: "the provider refused this sign-in" },
            }),
          })
        : undefined,
  });
  const page = await flow(w, { method: apiKey, extension: "pluxy/claude" }).mount();
  await type(field(page.root, "API key"), "bad");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).toContain("Sign-in did not finish: the provider refused this sign-in");
});

test("a failed sign-in with a form brings the form back with what was typed and the reason above it", async () => {
  let attempts = 0;
  const w = world({
    reply: (c) => {
      if (c.method !== "POST" || c.path !== "/accounts") return undefined;
      attempts++;
      return attempts === 1
        ? ok({
            login: login("failed", {
              error: { code: "invalid_request", message: "this service needs an API key" },
            }),
          })
        : ok({ login: login("done") });
    },
  });
  const page = await flow(w, { method: apiKey, extension: "pluxy/claude" }).mount();
  await type(field(page.root, "API key"), "sk-typed");
  await type(field(page.root, "Base URL"), "https://api.example.com/v1");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).toContain("Sign-in did not finish: this service needs an API key");
  expect(page.text()).not.toContain("Try again");
  expect(field(page.root, "API key").value).toBe("sk-typed");
  expect(field(page.root, "Base URL").value).toBe("https://api.example.com/v1");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(attempts).toBe(2);
  expect(w.calls.filter((c) => c.method === "POST" && c.path === "/accounts").at(-1)?.body).toMatchObject({
    input: { api_key: "sk-typed", base_url: "https://api.example.com/v1" },
  });
});

test("a key the service may not need is still shown, not hidden under More options", async () => {
  const optionalKey: LoginMethod = {
    method: "api_key",
    kind: "api_key",
    label: "Key for any service",
    inputs: [
      { name: "base_url", label: "Service address" },
      { name: "api_key", label: "API key", secret: true, optional: true },
      { name: "wire_api", label: "How pluxy talks to it", optional: true },
    ],
  };
  const w = world({
    methods: [ok({ extensions: [{ extension: "pluxy/openai-compatible", methods: [optionalKey] }] })],
  });
  const page = await w.mount(<AddAccountPage />);
  const more = must(all(page.root, "details")[0], "More options");
  expect(more.textContent).toContain("How pluxy talks to it");
  expect(more.textContent).not.toContain("API key");
  expect(all(more, "input").includes(field(page.root, "API key"))).toBe(false);
  expect(attr(field(page.root, "API key"), "type")).toBe("password");
  expect(attr(field(page.root, "API key"), "required")).toBeUndefined();
  expect(attr(field(page.root, "Service address"), "required")).toBeDefined();
});

test("a provider with one way and a form opens it at once: no list, no Start, one way back", async () => {
  const only: LoginMethod = {
    method: "api_key",
    kind: "api_key",
    label: "Key",
    inputs: [{ name: "api_key", label: "API key", secret: true }],
  };
  const w = world({
    methods: [
      ok({
        extensions: [
          { extension: "pluxy/claude", methods: [browser, apiKey] },
          { extension: "pluxy/gemini", methods: [only] },
        ],
      }),
    ],
  });
  const page = await w.mount(<AddAccountPage />);
  await click(must(tile(page.root, "Gemini"), "Gemini tile"));
  expect(choosingWay(page.root)).toBe(false);
  expect(buttons(page.root).some((b) => b.textContent === "Start")).toBe(false);
  expect(field(page.root, "API key")).toBeDefined();
  expect(buttons(page.root).filter((b) => b.textContent === "Cancel")).toHaveLength(0);
  await click(must(labelled(page.root, "Back"), "Back"));
  expect(tile(page.root, "Gemini")).toBeDefined();
  expect(tile(page.root, "Claude")).toBeDefined();
});

test("a sign-in already running for the account is said in plain words", async () => {
  const w = world({
    reply: (c) =>
      c.path === "/accounts/acc_1a2b3c4d/login"
        ? failure(
            409,
            "login_running",
            'conflict: a login for account "acc_1a2b3c4d" is already running (login-3)',
            "login-3",
          )
        : undefined,
  });
  const page = await flow(w, { existingAccountId: "acc_1a2b3c4d" }).mount();
  expect(page.text()).toContain("A sign-in for this account is already running.");
  expect(page.text()).not.toContain("conflict");
});

test("three failed checks in a row stop the sign-in, in the words of the spec", async () => {
  const w = world({
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : c.method === "GET" && c.path === "/logins/login-1"
          ? failure(503, "unavailable", "Login unavailable")
          : undefined,
  });
  jest.useFakeTimers();
  const page = await flow(w).mount();
  await advance(2000);
  await advance(4000);
  await advance(8000);
  expect(page.text()).toContain("Could not check the sign-in three times in a row. Login unavailable");
  expect(labelled(page.root, "Try again")).toBeDefined();
});

test("with privacy on, the different-account Details hide the account's ID and e-mail address", async () => {
  const core =
    'the login signed in to a different account (its email differs from account "acc_1a2b3c4d"\'s); to use the other account, add it as a new one';
  const w = world({
    privacy: true,
    reply: (c) =>
      c.path === "/accounts/acc_1a2b3c4d/login"
        ? ok({ login: login("pending", { prompt: BROWSER_PROMPT }) })
        : c.method === "GET" && c.path === "/logins/login-1"
          ? ok({ login: login("failed", { error: { code: "different_account", message: core } }) })
          : undefined,
  });
  jest.useFakeTimers();
  const f = flow(w, { existingAccountId: "acc_1a2b3c4d", identities: ["alice@example.com"] });
  const page = await f.mount();
  await advance(2000);
  const details = must(all(page.root, "details")[0], "Details");
  expect(details.textContent).toContain("the login signed in to a different account");
  expect(page.text()).not.toContain("acc_1a2b3c4d");
  expect(page.text()).toContain("ac***4d");
});

test("with privacy on, another failure's reason hides the ID of the account that was just added", async () => {
  const w = world({
    privacy: true,
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({
            login: login("failed", {
              error: { code: "invalid_request", message: 'account "acc_1a2b3c4d" refused it' },
            }),
          })
        : undefined,
  });
  const page = await flow(w, { method: apiKey }).mount();
  await type(field(page.root, "API key"), "bad");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).toContain("Sign-in did not finish");
  expect(page.text()).not.toContain("acc_1a2b3c4d");
});

const loginDone = (c: Call) =>
  c.method === "POST" && c.path === "/accounts" ? ok({ login: login("done") }) : undefined;

test("a new subscription kept aside by a higher-priority API key says which goes first", async () => {
  const w = world({
    accounts: [account({ id: "key", kind: "api_key", priority: 1 }), account({ kind: "oauth" })],
    reply: loginDone,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("Kept aside. Your API keys have priority.");
  expect(withAttr(page.root, "href", "#/routing")[0]?.textContent).toBe("Order & fallbacks");
});

test("a new key is kept aside when a subscription has equal priority", async () => {
  const w = world({
    accounts: [account({ id: "sub", kind: "oauth" }), account({ kind: "api_key" })],
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("done", { method: "api_key" }) })
        : undefined,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "API key");
  await type(field(page.root, "API key"), "sk-test-1");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).toContain("Kept aside. Your subscriptions have priority.");
});

test("an unfamiliar priority group is not described as subscriptions or API keys", async () => {
  const w = world({
    accounts: [account({ id: "peer", kind: "other", priority: 2 }), account({ kind: "oauth" })],
    reply: loginDone,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("pluxy keeps this account aside.");
  expect(page.text()).not.toMatch(/subscriptions|API keys/);
});

test("a pooled account keeps its peer's name hidden in privacy mode", async () => {
  const w = world({
    accounts: [account({ id: "peer", kind: "oauth", label: "work@example.com" }), account({ kind: "oauth" })],
    privacy: true,
    reply: loginDone,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("pluxy pools it with ");
  expect(page.text()).not.toContain("work@example.com");
});

test("a turned-off account on the success page does not join the pool", async () => {
  const w = world({
    accounts: [
      account({ id: "peer", kind: "oauth", label: "Work" }),
      account({ kind: "oauth", disabled: true }),
    ],
    reply: loginDone,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("This account is turned off.");
  expect(page.text()).not.toContain("pools it with");
});

test("a new account says pluxy checked it with the service, once the check has passed", async () => {
  const w = world({
    accounts: [account({ check: { state: "ok", detail: "the upstream lists 2 models" } })],
    reply: loginDone,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("pluxy checked it with the service, and it works.");
  expect(page.text()).not.toContain("upstream");
});

test("a new account whose check failed says why, and one still being checked says so and asks again", async () => {
  const failed = world({
    accounts: [
      account({
        check: { state: "failed", error: { code: "unauthorized", message: "the service refused the key" } },
      }),
    ],
    reply: loginDone,
  });
  const page = await failed.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  expect(page.text()).toContain("pluxy could not check it with the service: the service refused the key");
  expect(page.text()).not.toContain("and it works");
  restoreDom();

  jest.useFakeTimers();
  let asked = 0;
  const w = world({
    accounts: [account()],
    reply: (c) => {
      if (c.method === "GET" && c.path === "/accounts") {
        asked++;
        return ok({
          accounts: [account({ check: { state: asked < 3 ? "checking" : "ok" } })],
        });
      }
      return loginDone(c);
    },
  });
  const later = await w.mount(<AddAccountPage />);
  await begin(later.root, "Claude subscription");
  expect(later.text()).toContain("Checking it with the service…");
  expect(later.text()).not.toContain("and it works");
  await advance(1000);
  await advance(1000);
  await advance(1000);
  expect(later.text()).toContain("pluxy checked it with the service, and it works.");
  expect(later.text()).not.toContain("Checking it with the service…");
});

test("an account with an address and no name starts with an empty name field, so the name shown is the name saved", async () => {
  const w = world({
    accounts: [
      account({ extension: "pluxy/openai-compatible", settings: { base_url: "http://127.0.0.1:18500/v1" } }),
    ],
    reply: loginDone,
  });
  const page = await w.mount(<AddAccountPage />);
  await begin(page.root, "Claude subscription");
  const name = field(page.root, "Name");
  expect(name.value).toBe("");
  expect(labelled(page.root, "Save name")?.disabled).toBe(true);
  await type(name, "Work gateway");
  expect(labelled(page.root, "Save name")?.disabled).toBe(false);
  expect(w.changes()).toEqual(["POST /accounts"]);
  await submit(must(all(page.root, "form")[0], "form"));
  expect(w.calls.find((c) => c.method === "PATCH")?.body).toEqual({ label: "Work gateway" });
});

test("the sentence for an unnamed account in a long-named kind reads as English: Added your account for another service", async () => {
  const w = world({
    accounts: [account({ extension: "pluxy/gemini" })],
    reply: (c) =>
      c.method === "POST" && c.path === "/accounts"
        ? ok({ login: login("done", { extension: "pluxy/gemini", method: "api_key" }) })
        : undefined,
  });
  const page = await w.mount(
    <AddAccountPage
      embedded
      providers={[
        {
          id: "pluxy/gemini",
          title: "Another service with an API key",
          account: "account for another service",
        },
      ]}
    />,
  );
  await type(field(page.root, "API key"), "k");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(page.text()).toContain("Added your account for another service.");
  expect(page.text()).not.toContain("Another service with an API key account");
});

test("the end card names the plan in a plan pill when the account carries one or the quota read returns it", async () => {
  const carried = world({
    accounts: [
      account({
        label: "studio-max",
        quota: {
          quota: { plan: "Ultra", limits: [] },
          fetched_at: new Date().toISOString(),
        },
      }),
    ],
    reply: loginDone,
  });
  const first = await carried.mount(<AddAccountPage />);
  await begin(first.root, "Claude subscription");
  const max = "Claude Ultra: a subscription of about US$200 a month, with 20 times Pro's usage";
  expect(first.text()).toContain(`Added studio-max (Claude, Ultra${max})`);
  const pill = must(withAttr(first.root, "data-part", "plan-pill")[0], "plan pill");
  expect(pill.childNodes.map((n) => n.textContent)).toEqual(["Ultra", max]);
  expect(attr(pill, "title")).toBe(max);
  expect(attr(pill, "data-tier")).toBe("200");
  forgetWindows();
  restoreDom();

  jest.useFakeTimers();
  const fetched = world({
    accounts: [account({ label: "work-pro" })],
    reply: (c) => {
      if (c.method === "GET" && c.path.startsWith("/accounts/acc_1a2b3c4d/quota")) {
        return ok({ quota: { plan: "Pro", limits: [] }, fetched_at: new Date().toISOString() });
      }
      return loginDone(c);
    },
  });
  const second = await fetched.mount(<AddAccountPage />);
  await begin(second.root, "Claude subscription");
  await advance(50);
  expect(
    fetched.calls.some((c) => c.method === "GET" && c.path.startsWith("/accounts/acc_1a2b3c4d/quota")),
  ).toBe(true);
  const pro = "Claude Pro: a subscription of about US$20 a month";
  expect(second.text()).toContain(`Added work-pro (Claude, Pro${pro})`);
  const proPill = must(withAttr(second.root, "data-part", "plan-pill")[0], "plan pill");
  expect(proPill.childNodes.map((n) => n.textContent)).toEqual(["Pro", pro]);
  expect(attr(proPill, "title")).toBe(pro);
  expect(attr(proPill, "data-tier")).toBe("20");
});

test("the end card's plan pill takes core's tier, from the account and from a quota read", async () => {
  const carried = world({
    accounts: [
      account({
        label: "studio-max",
        quota: {
          quota: { plan: "Pro", plan_tier: "100", limits: [] },
          fetched_at: new Date().toISOString(),
        },
      }),
    ],
    reply: loginDone,
  });
  const first = await carried.mount(<AddAccountPage />);
  await begin(first.root, "Claude subscription");
  const pill = must(withAttr(first.root, "data-part", "plan-pill")[0], "plan pill");
  expect(attr(pill, "data-tier")).toBe("100");
  forgetWindows();
  restoreDom();

  jest.useFakeTimers();
  const fetched = world({
    accounts: [account({ label: "work-pro" })],
    reply: (c) => {
      if (c.method === "GET" && c.path.startsWith("/accounts/acc_1a2b3c4d/quota")) {
        return ok({
          quota: { plan: "Pro", plan_tier: "80", limits: [] },
          fetched_at: new Date().toISOString(),
        });
      }
      return loginDone(c);
    },
  });
  const second = await fetched.mount(<AddAccountPage />);
  await begin(second.root, "Claude subscription");
  await advance(50);
  const read = must(withAttr(second.root, "data-part", "plan-pill")[0], "plan pill");
  expect(attr(read, "data-tier")).toBe("80");
});

const proxyField = async (root: FakeNode) => {
  await click(must(all(root, "summary")[0], "Sign in through a proxy"));
  return field(root, "Proxy address");
};
const keepBox = (root: FakeNode) =>
  must(
    all(root, "input").find(
      (i) =>
        attr(i, "type") === "checkbox" &&
        i.parentNode?.textContent === "Keep using it for this account's requests",
    ),
    "keep checkbox",
  );

test("the proxy is folded away: untouched, a sign-in carries no proxy and the page has no field for one", async () => {
  const w = world();
  const page = await w.mount(<AddAccountPage />);
  await click(must(tile(page.root, "Claude"), "Claude tile"));
  expect(page.text()).toContain("Sign in through a proxy");
  expect(page.text()).not.toContain("Proxy address");
  await click(start(page.root, "Claude subscription", true));
  expect(w.posts()[0]?.body).toEqual({ extension: "pluxy/claude", method: "browser", input: {} });
  expect(page.text()).not.toContain("Sign in through a proxy");
});

test("a proxy given before a sign-in that starts at once goes with it, and is saved only when ticked", async () => {
  for (const keep of [false, true]) {
    restoreDom();
    const w = world();
    const page = await w.mount(<AddAccountPage />);
    await click(must(tile(page.root, "Claude"), "Claude tile"));
    await type(await proxyField(page.root), " socks5://127.0.0.1:1080 ");
    if (keep) {
      const box = keepBox(page.root);
      box.checked = true;
      await act(async () => {
        box.dispatchEvent(new Event("change"));
      });
    }
    await click(start(page.root, "Claude subscription", true));
    expect(w.posts()[0]?.body).toEqual({
      extension: "pluxy/claude",
      method: "browser",
      input: {},
      login_proxy_url: "socks5://127.0.0.1:1080",
      ...(keep ? { proxy_url: "socks5://127.0.0.1:1080" } : {}),
    });
  }
});

test("a proxy given before a sign-in with a form goes with it when the form is sent", async () => {
  const w = world();
  const page = await w.mount(<AddAccountPage />);
  await click(must(tile(page.root, "Claude"), "Claude tile"));
  await type(await proxyField(page.root), "direct");
  await click(start(page.root, "API key"));
  await type(field(page.root, "API key"), "sk-test");
  await submit(must(all(page.root, "form")[0], "form"));
  expect(w.posts()[0]?.body).toMatchObject({ method: "api_key", login_proxy_url: "direct" });
});

test("an address core would refuse is said in plain words and nothing is started", async () => {
  const w = world();
  const page = await w.mount(<AddAccountPage />);
  await click(must(tile(page.root, "Claude"), "Claude tile"));
  const address = await proxyField(page.root);
  await type(address, "127.0.0.1:1080");
  await click(start(page.root, "Claude subscription", true));
  expect(page.text()).toContain(
    "Use an http, https, socks5 or socks5h address, such as socks5://127.0.0.1:1080",
  );
  expect(w.changes()).toEqual([]);
  await type(address, "http://127.0.0.1:3128");
  expect(page.text()).not.toContain("Use an http, https, socks5 or socks5h address");
  await click(start(page.root, "Claude subscription", true));
  expect(w.posts()[0]?.body).toMatchObject({ login_proxy_url: "http://127.0.0.1:3128" });
});

test("a pasted key's prompt keeps an acronym at the start of its label", () => {
  const method = (label: string): LoginMethod => ({
    method: "ollama",
    kind: "api_key",
    label: "Ollama Cloud API key",
    inputs: [{ name: "api_key", label, secret: true }],
  });
  expect(methodWords(method("API key"))).toBe("Paste the API key.");
  expect(methodWords(method("Session token"))).toBe("Paste the session token.");
});

test("a subscription is said to be kept aside only when API keys are set to go first, and a key whenever there are subscriptions", () => {
  const key = account({ id: "key", kind: "api_key" });
  const sub = account({ id: "sub", kind: "oauth" });
  const hint = (kind: "subscription" | "key", accounts: Account[]) =>
    poolHint(kind, "pluxy/claude", "Claude", accounts)?.line;
  expect(hint("subscription", [key])).toBeUndefined();
  expect(hint("subscription", [{ ...key, priority: 1 }])).toBe("Kept aside. Your API keys have priority.");
  expect(hint("subscription", [sub])).toContain("It joins your Claude subscription in one pool");
  expect(hint("key", [sub])).toBe("Kept aside. Your subscriptions have priority.");
  expect(hint("key", [key])).toBe("It joins your Claude API key in one pool.");
});
