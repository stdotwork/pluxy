import { afterEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api, type CoreSettings, type ServedModel, type Status } from "../kit/api";
import { MANAGEMENT_API } from "../kit/compat";
import type { Host, Method, Reply } from "../kit/host";
import { type AboutOptions, AboutPage } from "../kit/pages/about";
import { groupModels, ModelsPage } from "../kit/pages/models";
import { NetworkPage, programAddresses } from "../kit/pages/network";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, openInfo, restoreDom, settle } from "./fakeDom";
import { RefreshFrame } from "./refreshFrame";
import { SETTINGS_SCHEMA } from "./settingsSchema";

const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
});

const COMMIT = "0123456789abcdef0123456789abcdef01234567";
const status = (more: Partial<Status> = {}): Status => ({
  safe_mode: false,
  desired: { revision: 3, at: "2026-11-25T22:00:00Z" },
  active: { revision: 3, at: "2026-11-25T22:00:00Z" },
  extensions: [],
  version: "0.1.0",
  commit: COMMIT,
  built: "2026-11-20T10:00:00Z",
  ...more,
});
const SETTINGS: CoreSettings = {
  routing: {
    strategy: "round-robin",
    session_affinity: { enabled: false, ttl_ms: 3_600_000 },
    force_model_prefix: false,
    max_attempts: 0,
    max_accounts: 0,
    max_wait_ms: 0,
    request_retry: null,
    disable_cooling: false,
    transient_error_cooldown_ms: 0,
    quota_response_mode: "retryable",
    nonstream_keepalive_ms: 15000,
    pause_provider_after: 5,
    max_provider_attempts: 3,
    quota_refresh_ms: 1_800_000,
    explain: true,
  },
  logs: { to_file: false, max_total_size_mb: 0, request_log: false, error_logs_max_files: 10 },
  usage: { enabled: true, max_events: 10000, max_age_ms: 86_400_000, keep_days: 90 },
  models: { catalogue_refresh: true, prices: {} },
  packages: { update_check: false, auto_update: false },
  update: { check: true },
  drop_policy: "report",
  token_count_estimate: true,
  proxy_url: "",
  trusted_proxies: [],
  cors: { allowed_origins: [] },
  tools: { env: {} },
  extensions: {},
  management_allow_remote: false,
  listen: "127.0.0.1:8317",
  tls: { enable: false, cert: "", key: "" },
  from_this_computer: true,
};
const model = (id: string, extension: string, more: Partial<ServedModel> = {}): ServedModel => ({
  id,
  upstream: id,
  extension,
  accounts: ["acc_1"],
  ...more,
});
const MODELS = [
  model("claude-sonnet", "pluxy/claude"),
  model("sonnet", "pluxy/claude", { upstream: "claude-sonnet" }),
  model("gpt-5", "pluxy/codex", { accounts: ["alice@example.com"] }),
];

interface Init {
  status?: Reply<unknown>;
  models?: Reply<unknown>;
  address?: string | null;
  privacy?: boolean;
  accounts?: unknown[];
  accountModels?: Record<string, Reply<unknown>>;
}

function world(init: Init = {}) {
  const calls: string[] = [];
  const copied: string[] = [];
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: {
      clipboard: {
        writeText: async (text: string) => {
          copied.push(text);
        },
      },
    },
  });
  const host = {
    call: async (method: Method, path: string): Promise<Reply<unknown>> => {
      calls.push(`${method} ${path}`);
      if (path === "/status") return init.status ?? { status: 200, body: status() };
      if (path === "/models") return init.models ?? { status: 200, body: { models: MODELS } };
      if (path === "/accounts")
        return { status: 200, body: { accounts: init.accounts ?? [{ id: "acc_1" }] } };
      const listed = init.accountModels?.[path];
      if (listed) return listed;
      if (path === "/settings/schema") return { status: 200, body: SETTINGS_SCHEMA };
      if (path === "/settings") return { status: 200, body: SETTINGS };
      if (path === "/config") return { status: 200, body: { format: "json", hash: "h1", content: "{}\n" } };
      return { status: 404 };
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    address: init.address === null ? undefined : (init.address ?? "http://127.0.0.1:8317"),
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const mount = async (ui: ComponentChildren) => {
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={privacyMasks(init.privacy ?? false)}>{ui}</PrivacyContext.Provider>
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  return {
    calls,
    copied,
    about: (options?: AboutOptions) =>
      mount(
        <RefreshFrame>
          <AboutPage options={options} />
        </RefreshFrame>,
      ),
    models: () =>
      mount(
        <RefreshFrame>
          <ModelsPage />
        </RefreshFrame>,
      ),
    network: () => mount(<NetworkPage />),
  };
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const card = (root: FakeNode, title: string) => {
  const found = all(root, "section").find((s) => attribute(s, "aria-label") === title);
  if (!found) throw new Error(`no section ${title}`);
  return found;
};
const buttonIn = (root: FakeNode, label: string, name?: string) => {
  const found = all(root, "button").find(
    (b) => b.textContent === label && (name === undefined || attribute(b, "aria-label") === name),
  );
  if (!found) throw new Error(`no button ${label} ${name ?? ""} in ${root.textContent.slice(0, 300)}`);
  return found;
};
const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
const notices = (root: FakeNode) =>
  descend(root)
    .filter((n) => attribute(n, "class")?.split(" ").includes("notice"))
    .map((n) => n.textContent);
const rows = (root: FakeNode) =>
  all(root, "tr")
    .filter((r) => attribute(r, "data-part") === "item")
    .map((r) =>
      all(r, "th")
        .concat(all(r, "td"))
        .map((c) => c.textContent),
    );
const modelRows = (group: FakeNode) =>
  descend(group)
    .filter((r) => attribute(r, "data-part") === "model-row")
    .map((r) => [
      descend(r).find((n) => attribute(n, "class") === "models-id mono")?.textContent,
      descend(r).find((n) => attribute(n, "class")?.startsWith("models-uses-text"))?.textContent ?? "",
      descend(r)
        .filter((n) => attribute(n, "data-part") === "model-accounts")
        .flatMap((list) => all(list, "li"))
        .map((li) => li.textContent)
        .join(", "),
      all(r, "button")
        .map((b) => attribute(b, "aria-label"))
        .join(", "),
    ]);

test("which pluxy this is: its version, its commit's first 12 characters, when it was built", async () => {
  const w = world();
  const m = await w.about();
  expect(all(m.root, "h2").map((h) => h.textContent)).not.toContain("About");
  const about = all(m.root, "section")[0] as FakeNode;
  const facts = all(about, "div").filter((d) => all(d, "dt").length === 1);
  expect(facts.map((f) => all(f, "dt")[0]?.textContent)).toEqual([
    "Version",
    "Built",
    "Address",
    "Settings file",
  ]);
  expect(about.textContent).toContain(`0.1.0 ${COMMIT.slice(0, 12)}`);
  expect(about.textContent).not.toContain(COMMIT.slice(13));
  expect(all(about, "time")).toHaveLength(1);
  expect(about.textContent).toContain("http://127.0.0.1:8317");
  expect(about.textContent).toContain("pluxy has read it as it is saved now.");
  expect(about.textContent).not.toContain("In use");
  for (const gone of ["Connection status", "Config revision", "Safe mode", "Core version"])
    expect(m.text()).not.toContain(gone);
});

const factRows = (root: FakeNode) =>
  Object.fromEntries(
    all(root, "div")
      .filter((d) => all(d, "dt").length === 1)
      .map((f) => [all(f, "dt")[0]?.textContent, all(f, "dd")[0]?.textContent]),
  );

test("About in the app shows the app's own version beside pluxy's, and the web panel shows only pluxy's", async () => {
  const inApp = await world({
    status: { status: 200, body: status({ management_api: MANAGEMENT_API.newest }) },
  }).about({
    appVersion: async () => "0.4.2",
  });
  expect(Object.keys(factRows(inApp.root))).toEqual([
    "pluxy",
    "This app",
    "Built",
    "Address",
    "Settings file",
  ]);
  expect(factRows(inApp.root)["This app"]).toBe("0.4.2");
  const panel = await world().about();
  expect(Object.keys(factRows(panel.root))).toEqual(["Version", "Built", "Address", "Settings file"]);
  const unread = await world().about({
    appVersion: async () => {
      throw new Error("no app");
    },
  });
  expect(Object.keys(factRows(unread.root))).toEqual(["pluxy", "Built", "Address", "Settings file"]);
});

test("About in the app labels pluxy's version pluxy before the app's own version has loaded", async () => {
  const loading = await world().about({ appVersion: () => new Promise<string | undefined>(() => {}) });
  expect(Object.keys(factRows(loading.root))).toEqual(["pluxy", "Built", "Address", "Settings file"]);
});

test("About in the app names the management API of each side only when core's is outside what the app speaks", async () => {
  const same = await world({
    status: { status: 200, body: status({ management_api: MANAGEMENT_API.newest }) },
  }).about({
    appVersion: async () => "0.4.2",
  });
  expect(factRows(same.root)["Management API"]).toBeUndefined();
  const newer = await world({
    status: { status: 200, body: status({ management_api: MANAGEMENT_API.newest + 1 }) },
  }).about({ appVersion: async () => "0.4.2" });
  expect(factRows(newer.root)["Management API"]).toBe(
    `pluxy speaks ${MANAGEMENT_API.newest + 1}; this app speaks ${MANAGEMENT_API.newest}.`,
  );
  const panel = await world({
    status: { status: 200, body: status({ management_api: MANAGEMENT_API.newest + 1 }) },
  }).about();
  expect(factRows(panel.root)["Management API"]).toBeUndefined();
});

test("About shows Start with the computer with pluxy service install, links to Where pluxy runs for the app, or leaves the row out", async () => {
  const w = world();
  const m = await w.about();
  expect(m.text()).toContain("Start with the computer");
  await openInfo(m.root, "About Start with the computer");
  expect(m.text()).toContain(
    "pluxy starts again after this computer restarts only when it runs as a service. On the computer pluxy runs on, run this once:",
  );
  expect(all(m.root, "code").map((c) => c.textContent)).toContain("pluxy service install");
  const copy = buttonIn(m.root, "Copy", "Copy pluxy service install");
  await press(copy);
  expect(w.copied).toEqual(["pluxy service install"]);
  expect(copy.textContent).toBe("Copied");

  const withoutHint = await world().about({ startWithComputer: "app" });
  expect(withoutHint.text()).toContain("Start with the computer");
  await openInfo(withoutHint.root, "About Start with the computer");
  expect(withoutHint.text()).toContain(
    "Turn on Keep pluxy running when the app is closed, under Where pluxy runs.",
  );
  expect(withoutHint.text()).not.toContain("pluxy service install");
  const link = all(withoutHint.root, "a").find((a) => a.textContent === "Open Where pluxy runs");
  expect(link && attribute(link, "href")).toBe("#/settings/connection");

  const hidden = await world().about({ startWithComputer: "hidden" });
  expect(hidden.text()).not.toContain("Start with the computer");
});

test("a settings file that is not in use says why", async () => {
  const w = world({
    status: {
      status: 200,
      body: status({
        desired: { revision: 4, at: "2026-11-25T22:05:00Z", error: "line 3: unknown key" },
      }),
    },
  });
  const m = await w.about();
  const about = all(m.root, "section")[0] as FakeNode;
  expect(about.textContent).toContain(
    "pluxy is not using the latest version of its settings file: line 3: unknown key. It keeps working with the version before.",
  );
  expect(about.textContent).not.toContain("has read it as it is saved now");
});

test("safe mode has its own notice", async () => {
  const w = world({ status: { status: 200, body: status({ safe_mode: true }) } });
  const m = await w.about();
  expect(notices(m.root)).toEqual([
    "pluxy was started in safe mode, so no extension runs and every request fails. Start pluxy again normally to leave it.",
  ]);
  const calm = await world().about();
  expect(notices(calm.root)).toEqual([]);
});

test("the five addresses for other programs, for http://127.0.0.1:8317", async () => {
  expect(programAddresses("http://127.0.0.1:8317").map((a) => [a.name, a.url])).toEqual([
    ["OpenAI API", "http://127.0.0.1:8317/v1"],
    ["Anthropic (Claude) API", "http://127.0.0.1:8317"],
    ["Gemini API", "http://127.0.0.1:8317"],
    ["Codex with an API key", "http://127.0.0.1:8317/v1"],
    ["Codex signed in with ChatGPT", "http://127.0.0.1:8317/backend-api/codex"],
  ]);
  const w = world();
  const m = await w.network();
  const addresses = card(m.root, "Addresses for other programs");
  expect(rows(addresses)).toEqual([
    ["OpenAI API", "http://127.0.0.1:8317/v1", "Copy"],
    ["Anthropic (Claude) API", "http://127.0.0.1:8317", "Copy"],
    ["Gemini API", "http://127.0.0.1:8317", "Copy"],
    ["Codex with an API key", "http://127.0.0.1:8317/v1", "Copy"],
    ["Codex signed in with ChatGPT", "http://127.0.0.1:8317/backend-api/codex", "Copy"],
  ]);
  await openInfo(m.root, "Addresses for other programs");
  expect(addresses.textContent).toContain(
    "Coding tools are set up in Tools. Other programs take the base URL for the API they speak and a key from Tools.",
  );
  const tools = all(addresses, "a").find((a) => a.textContent === "Tools");
  expect(attribute(tools as FakeNode, "href")).toBe("#/tools");
  const url = descend(addresses).find((n) => attribute(n, "class")?.includes("network-url"));
  expect(attribute(url as FakeNode, "title")).toBe("http://127.0.0.1:8317/v1");
  expect(m.text()).not.toContain("chatgpt_base_url");
});

test("without an address Network says it cannot tell and About omits Address", async () => {
  const w = world({ address: null });
  const net = await w.network();
  const addresses = card(net.root, "Addresses for other programs");
  expect(rows(addresses)).toEqual([]);
  expect(notices(addresses)).toEqual([
    "This page cannot tell pluxy's address. Tools shows the address pluxy listens on.",
  ]);
  const ab = await w.about();
  expect((all(ab.root, "section")[0] as FakeNode).textContent).not.toContain("Address");
});

test("Copy puts an address, or a model's name, on the clipboard and says Copied", async () => {
  const w = world();
  const net = await w.network();
  const addresses = card(net.root, "Addresses for other programs");
  const copy = buttonIn(addresses, "Copy", "Copy http://127.0.0.1:8317/backend-api/codex");
  await press(copy);
  expect(w.copied).toEqual(["http://127.0.0.1:8317/backend-api/codex"]);
  expect(copy.textContent).toBe("Copied");
  const mod = await w.models();
  const copyModel = all(mod.root, "button").find((b) => attribute(b, "aria-label") === "Copy gpt-5");
  if (!copyModel) throw new Error("no Copy gpt-5 button");
  await press(copyModel);
  expect(w.copied).toEqual(["http://127.0.0.1:8317/backend-api/codex", "gpt-5"]);
  const said = descend(copyModel.parentNode as FakeNode).find((n) => attribute(n, "aria-live") === "polite");
  expect(said?.textContent).toBe("Copied");
});

test("models are grouped by provider, one row per name a tool asks for, with Copy, the model it uses and its accounts", async () => {
  const w = world();
  const m = await w.models();
  const models = card(m.root, "Models your tools can ask for");
  expect(models.textContent).toContain("3 models");
  const groups = all(models, "section").filter((s) => attribute(s, "data-part") === "model-group");
  expect(groups.map((g) => attribute(g, "aria-label"))).toEqual(["Claude", "ChatGPT (Codex)"]);
  const claude = groups[0] as FakeNode;
  expect(claude.textContent).toContain("pluxy/claude");
  expect(claude.textContent).toContain("2 models");
  expect(modelRows(claude)).toEqual([
    ["claude-sonnet", "", "acc_1", "Copy claude-sonnet"],
    ["sonnet", "claude-sonnet", "acc_1", "Copy sonnet"],
  ]);
  expect(modelRows(groups[1] as FakeNode)).toEqual([["gpt-5", "", "alice@example.com", "Copy gpt-5"]]);
});

test("a pooled name lists its members, read from the accounts that pool, and each other name what it uses", async () => {
  const w = world({
    models: {
      status: 200,
      body: {
        models: [
          model("forced", "pluxy/openai-compatible", { upstream: "fake-model", accounts: ["pool"] }),
          model("plain", "pluxy/openai-compatible", { upstream: "alpha-model", accounts: ["pool"] }),
          model("pooled", "pluxy/openai-compatible", { upstream: "fake-model", accounts: ["pool"] }),
          model("think(high)", "pluxy/openai-compatible", { upstream: "fake-model", accounts: ["pool"] }),
        ],
      },
    },
    accounts: [
      { id: "plain" },
      {
        id: "pool",
        models: [
          { name: "fake-model", alias: "pooled" },
          { name: "alpha-model", alias: "pooled" },
          { name: "fake-model", alias: "forced" },
          { name: "alpha-model", alias: "plain" },
          { name: "fake-model", alias: "think(high)" },
        ],
      },
    ],
    accountModels: {
      "/accounts/pool/models": {
        status: 200,
        body: {
          models: [
            { id: "fake-model", names: ["pooled", "forced", "think(high)"] },
            { id: "alpha-model", names: ["pooled", "plain"] },
          ],
        },
      },
    },
  });
  const m = await w.models();
  const models = card(m.root, "Models your tools can ask for");
  expect(models.textContent).toContain("4 models");
  const [group] = all(models, "section").filter((s) => attribute(s, "data-part") === "model-group");
  expect((group as FakeNode).textContent).toContain("4 models");
  expect(modelRows(group as FakeNode)).toEqual([
    ["forced", "fake-model", "pool", "Copy forced"],
    ["plain", "alpha-model", "pool", "Copy plain"],
    ["pooled", "Pool: fake-model, alpha-model", "pool", "Copy pooled"],
    ["think(high)", "fake-model", "pool", "Copy think(high)"],
  ]);
  expect(w.calls).toContain("GET /accounts/pool/models");
  expect(w.calls).not.toContain("GET /accounts/plain/models");
});

test("with names hidden the accounts of a model are masked", async () => {
  const w = world({ privacy: true });
  const m = await w.models();
  expect(m.text()).not.toContain("alice@example.com");
});

test("groupModels gives each name its own row, with a pool's members before the model it was listed under", () => {
  expect(groupModels(MODELS)).toEqual([
    {
      extension: "pluxy/claude",
      rows: [
        { id: "claude-sonnet", uses: ["claude-sonnet"], accounts: ["acc_1"] },
        { id: "sonnet", uses: ["claude-sonnet"], accounts: ["acc_1"] },
      ],
    },
    { extension: "pluxy/codex", rows: [{ id: "gpt-5", uses: ["gpt-5"], accounts: ["alice@example.com"] }] },
  ]);
  expect(
    groupModels([model("fast", "pluxy/claude", { upstream: "opus" })], { fast: ["sonnet", "haiku"] }),
  ).toEqual([
    {
      extension: "pluxy/claude",
      rows: [{ id: "fast", uses: ["sonnet", "haiku", "opus"], accounts: ["acc_1"] }],
    },
  ]);
});

test("with no model it says so, and leads to Accounts and Extensions", async () => {
  const w = world({ models: { status: 200, body: { models: [] } } });
  const m = await w.models();
  const models = card(m.root, "Models your tools can ask for");
  expect(models.textContent).toContain("No models yet");
  expect(models.textContent).toContain(
    "Models appear once an account is added and its AI service's extension runs.",
  );
  const links = all(models, "a").map((a) => [a.textContent, attribute(a, "href")]);
  expect(links).toEqual([
    ["Open Accounts", "#/accounts"],
    ["Open Extensions", "#/extensions"],
  ]);
});

test("models that cannot be read say so, never that there are none, and Try again reads them", async () => {
  const failing = world({ models: { status: 500, error: { code: "internal", message: "no list today" } } });
  const m = await failing.models();
  const models = card(m.root, "Models your tools can ask for");
  expect(models.textContent).toContain("Could not read the models");
  expect(models.textContent).not.toContain("No models yet");
  expect(models.textContent).not.toContain("0 models");
  const before = failing.calls.filter((c) => c === "GET /models").length;
  await press(buttonIn(models, "Try again"));
  expect(failing.calls.filter((c) => c === "GET /models").length).toBe(before + 1);
});

test("Refresh reads status on About and models on Models", async () => {
  const w = world();
  const ab = await w.about();
  expect(w.calls.filter((c) => c === "GET /status")).toHaveLength(1);
  await press(buttonIn(ab.root, "Refresh"));
  expect(w.calls.filter((c) => c === "GET /status")).toHaveLength(2);
  const mod = await w.models();
  expect(w.calls.filter((c) => c === "GET /models")).toHaveLength(1);
  await press(buttonIn(mod.root, "Refresh"));
  expect(w.calls.filter((c) => c === "GET /models")).toHaveLength(2);
});
