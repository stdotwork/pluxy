import { afterEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import { type Account, api, type RouteLeftOut, type RoutePlan, type RouteStep } from "../kit/api";
import type { CoreSettings } from "../kit/api/settings";
import { resetWhen } from "../kit/base/meter";
import type { EventHub } from "../kit/events";
import type { CallOptions, Host, Method, Reply } from "../kit/host";
import { RoutingPage } from "../kit/pages/routing";
import { RoutingRulesPage } from "../kit/pages/routingRulesPage";
import { forgetWindows } from "../kit/parts";
import { clockText } from "../kit/time";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";
import { RefreshFrame } from "./refreshFrame";
import { SETTINGS_SCHEMA } from "./settingsSchema";

afterEach(() => {
  restoreDom();
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
  forgetWindows();
});

const account = (id: string, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  ...more,
});

const settings = (over: Partial<CoreSettings["routing"]> = {}): CoreSettings => ({
  routing: {
    strategy: "round-robin",
    session_affinity: { enabled: false, ttl_ms: 3_600_000 },
    force_model_prefix: false,
    max_attempts: 0,
    max_accounts: 0,
    max_wait_ms: 30_000,
    request_retry: null,
    disable_cooling: false,
    transient_error_cooldown_ms: 0,
    quota_response_mode: "retryable",
    nonstream_keepalive_ms: 15000,
    pause_provider_after: 5,
    max_provider_attempts: 3,
    quota_refresh_ms: 1_800_000,
    explain: true,
    ...over,
  },
  logs: { to_file: false, max_total_size_mb: 0, request_log: false, error_logs_max_files: 10 },
  usage: { enabled: true, max_events: 10000, max_age_ms: 86_400_000, keep_days: 90 },
  models: { catalogue_refresh: true, prices: {} },
  packages: { update_check: false, auto_update: false },
  update: { check: true },
  drop_policy: "report",
  token_count_estimate: false,
  proxy_url: "",
  trusted_proxies: [],
  cors: { allowed_origins: [] },
  tools: { env: {} },
  extensions: {},
  management_allow_remote: false,
  listen: "127.0.0.1:8317",
  tls: { enable: false, cert: "", key: "" },
  from_this_computer: true,
});

type Answer = Reply<unknown> | "pending";
type Answers = Record<string, Answer | ((call: Call) => Reply<unknown> | Promise<Reply<unknown>>)>;
const ok = (body: unknown): Reply<unknown> => ({ status: 200, body });
const hiccup: Reply<unknown> = { status: 502, error: { code: "bad_gateway", message: "core hiccup" } };

interface Call {
  method: Method;
  path: string;
  body?: unknown;
  ifMatch?: string;
}

async function mount(answers: Answers = {}, view: "order" | "rules" = "order", events?: EventHub) {
  const calls: Call[] = [];
  const base: Answers = {
    "GET /accounts": ok({
      accounts: [account("a1"), account("a2"), account("g1", { extension: "pluxy/gemini" })],
    }),
    "GET /settings": ok(settings()),
    "GET /settings/schema": ok(SETTINGS_SCHEMA),
    "GET /chains": ok({ chains: [] }),
    "GET /models": ok({ models: [] }),
    "GET /config": ok({ format: "json", hash: "x", content: "{}" }),
    "GET /status": ok({
      extensions: [{ id: "pluxy/claude" }, { id: "pluxy/gemini" }, { id: "pluxy/codex" }],
    }),
  };
  const host = {
    call: async (
      method: Method,
      path: string,
      body?: unknown,
      options?: CallOptions,
    ): Promise<Reply<unknown>> => {
      const call = { method, path, body, ifMatch: options?.ifMatch };
      calls.push(call);
      const answer = answers[`${method} ${path}`] ?? base[`${method} ${path}`];
      if (answer === "pending") return new Promise<Reply<unknown>>(() => {});
      return typeof answer === "function" ? answer(call) : (answer ?? ok({}));
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  } as unknown as Host;
  const kit = {
    host,
    events,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      {view === "rules" ? (
        <RoutingRulesPage />
      ) : (
        <RefreshFrame>
          <RoutingPage />
        </RefreshFrame>
      )}
    </KitContext.Provider>,
  );
  const changes = () => calls.filter((c) => c.method !== "GET").map((c) => ({ ...c }));
  return { ...page, calls, changes };
}
const mountRules = (answers: Record<string, Answer> = {}) => mount(answers, "rules");

const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;
const byLabel = (root: FakeNode, tag: string, label: string) => {
  const found = all(root, tag).find((n) => attr(n, "aria-label") === label);
  if (!found) throw new Error(`no ${tag} labelled ${label}`);
  return found;
};
const text = (root: FakeNode, tag: string) => all(root, tag).map((n) => n.textContent);
const hasClass = (n: FakeNode, name: string) => (attr(n, "class") ?? "").split(" ").includes(name);
const combobox = (root: FakeNode, label: string) => {
  const found = all(root, "button").find(
    (b) => attr(b, "role") === "combobox" && attr(b, "aria-label") === label,
  );
  if (!found) throw new Error(`no combobox labelled ${label}`);
  return found;
};
const shownOptions = (root: FakeNode) => all(root, "div").filter((d) => attr(d, "role") === "option");
async function choose(root: FakeNode, label: string, option: string) {
  const box = combobox(root, label);
  await act(async () => {
    box.dispatchEvent(new Event("click"));
  });
  const found = shownOptions(root).find((d) => d.textContent === option);
  if (!found) throw new Error(`no option ${option} in ${label}`);
  await act(async () => {
    found.dispatchEvent(new Event("click"));
  });
  expect(attr(box, "aria-expanded")).toBe("false");
  expect(box.textContent).toBe(option);
}
async function optionsOf(root: FakeNode, label: string) {
  const box = combobox(root, label);
  await act(async () => {
    box.dispatchEvent(new Event("click"));
  });
  const shown = shownOptions(root).map((d) => d.textContent);
  await act(async () => {
    box.dispatchEvent(new Event("click"));
  });
  return shown;
}
const chainsShown = (root: FakeNode) =>
  all(root, "div")
    .filter((n) => attr(n, "data-part") === "fallback")
    .map((f) => ({
      asked: all(f, "span").find((n) => hasClass(n, "fallback-ask"))?.textContent,
      steps: all(f, "span")
        .filter((n) => attr(n, "class") === "fallback-chip")
        .map((chip) => {
          const model = all(chip, "span").find((n) => hasClass(n, "fallback-chip-model"))?.textContent;
          const detail = all(chip, "span").find((n) => hasClass(n, "fallback-chip-detail"))?.textContent;
          return detail ? `${model} (${detail})` : model;
        }),
    }));
const editors = (root: FakeNode) =>
  all(root, "form").filter((n) => attr(n, "data-part") === "fallback-editor");

const toggle = (root: FakeNode, name: string) => {
  const label = all(root, "label").find((l) => l.textContent.startsWith(name));
  const box = label && all(label, "input")[0];
  if (!box) throw new Error(`no switch ${name}`);
  return box;
};
async function flip(box: FakeNode) {
  box.checked = !box.checked;
  await act(async () => {
    box.dispatchEvent(new Event("change"));
  });
  await settle();
}
async function enter(input: FakeNode, value: string) {
  input.value = value;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
  await act(async () => {
    input.dispatchEvent(Object.assign(new Event("keydown"), { key: "Enter" }));
  });
  await settle();
}

test("before anything is read the page says it is loading, once, and shows no empty state", async () => {
  const page = await mount({
    "GET /accounts": "pending",
    "GET /settings": "pending",
    "GET /chains": "pending",
  });
  expect(page.text().match(/Loading the order…/g)).toHaveLength(1);
  expect(page.text()).not.toContain("No accounts yet");
  expect(page.text()).not.toContain("No fallbacks yet");
});

test("when nothing can be read the page says so once, with core's error under Details and Try again", async () => {
  const page = await mount({ "GET /accounts": hiccup, "GET /settings": hiccup, "GET /chains": hiccup });
  expect(page.text()).toContain("Could not read the order.");
  expect(page.text()).toContain("core hiccup");
  expect(page.text()).toContain("Try again");
  expect(page.text()).not.toContain("No accounts yet");
  expect(page.text()).not.toContain("Fallbacks");
});

test("one section that cannot be read says so beside the others that work", async () => {
  const page = await mount({ "GET /chains": hiccup });
  expect(page.text()).toContain("Could not read the fallbacks.");
  expect(page.text()).toContain("How pluxy chooses");
  expect(page.text()).not.toContain("No fallbacks yet");
});

test("with no accounts the order says to add one first, and links to the page that does", async () => {
  const page = await mount({ "GET /accounts": ok({ accounts: [] }) });
  expect(page.text()).toContain("No accounts yet.");
  expect(page.text()).toContain(
    "Add an account first. Then this page shows which one pluxy uses first, and why.",
  );
  const add = all(page.root, "a").find((a) => a.textContent === "+ Add an account");
  expect(add && attr(add, "href")).toBe("#/add-account");
});

const configKeys = (root: FakeNode) =>
  all(root, "span").flatMap((n) => (attr(n, "class") === "setting-name" ? [attr(n, "title")] : []));

test("Rules rows carry JSON or YAML config keys matching the file format", async () => {
  const json = await mountRules();
  for (const key of [
    "routing.disable_cooling",
    "routing.pause_provider_after",
    "routing.nonstream_keepalive_ms",
    "routing.timeouts.total_ms",
  ])
    expect(configKeys(json.root)).toContain(key);
  const yaml = await mountRules({ "GET /config": ok({ format: "yaml", hash: "x", content: "" }) });
  expect(configKeys(yaml.root)).toContain("routing.cooldown.disable-cooling");
  expect(configKeys(yaml.root)).toContain("routing.retry.request-retry");
});

test("the provider pause, tries per AI service and waiting-answer rules show core's values and send theirs", async () => {
  const page = await mountRules();
  const pause = byLabel(page.root, "input", "Pause an AI service after this many failures in a row");
  const tries = byLabel(page.root, "input", "Tries at one AI service per round");
  const keepalive = byLabel(page.root, "input", "Keep a waiting answer open (seconds)");
  expect([pause.value, tries.value, keepalive.value]).toEqual(["5", "3", "15"]);

  await enter(pause, "0");
  await enter(tries, "1.5");
  expect(page.text()).toContain("Enter a whole number.");
  await enter(keepalive, "0.0005");
  expect(page.text()).toContain("Enter 0, or 0.001 or more.");
  await enter(keepalive, "3000000");
  expect(page.text()).toContain("Enter 2592000 or less.");
  await enter(keepalive, "2.5");
  expect(page.changes().map((c) => c.body)).toEqual([
    { routing: { pause_provider_after: 0 } },
    { routing: { nonstream_keepalive_ms: 2500 } },
  ]);
});

test("with a config.yaml the rules a config.yaml cannot hold are shown turned off, saying why", async () => {
  const page = await mountRules({ "GET /config": ok({ format: "yaml", hash: "x", content: "" }) });
  for (const label of [
    "Pause an AI service after this many failures in a row",
    "Tries at one AI service per round",
    "Keep a waiting answer open (seconds)",
  ]) {
    const row = all(page.root, "div").find(
      (d) =>
        attr(d, "data-part") === "setting-row" &&
        all(d, "input").some((i) => attr(i, "aria-label") === label),
    );
    expect(row && attr(row, "data-disabled")).toBe("");
    expect(row?.textContent).toContain("Your settings file is a CLIProxyAPI config.yaml");
  }
  const retries = all(page.root, "div").find(
    (d) => attr(d, "data-part") === "setting-row" && d.textContent.includes("Extra rounds"),
  );
  expect(retries && attr(retries, "data-disabled")).toBeUndefined();
});

test("upstream time limits show defaults when absent and saved values when set", async () => {
  const defaults = await mountRules();
  const header = byLabel(defaults.root, "input", "Wait for an AI service to start answering (seconds)");
  const idle = byLabel(defaults.root, "input", "Longest pause while an answer is coming in (seconds)");
  const total = byLabel(defaults.root, "input", "Longest total time for an answer (seconds)");
  expect([header.value, idle.value, total.value]).toEqual(["60", "300", "600"]);
  await defaults.unmount();

  const saved = await mountRules({
    "GET /settings": ok(settings({ timeouts: { header_ms: 15000, idle_ms: 90000, total_ms: 0 } })),
  });
  expect([
    byLabel(saved.root, "input", "Wait for an AI service to start answering (seconds)").value,
    byLabel(saved.root, "input", "Longest pause while an answer is coming in (seconds)").value,
    byLabel(saved.root, "input", "Longest total time for an answer (seconds)").value,
  ]).toEqual(["15", "90", "0"]);
  await saved.unmount();

  const partial = await mountRules({
    "GET /settings": ok(settings({ timeouts: { header_ms: 15000 } })),
  });
  expect([
    byLabel(partial.root, "input", "Wait for an AI service to start answering (seconds)").value,
    byLabel(partial.root, "input", "Longest pause while an answer is coming in (seconds)").value,
    byLabel(partial.root, "input", "Longest total time for an answer (seconds)").value,
  ]).toEqual(["15", "300", "600"]);
});

test("upstream time limits send nested routing.timeouts patches in milliseconds and refuse out-of-range input", async () => {
  const page = await mountRules();
  const header = byLabel(page.root, "input", "Wait for an AI service to start answering (seconds)");
  const idle = byLabel(page.root, "input", "Longest pause while an answer is coming in (seconds)");
  const total = byLabel(page.root, "input", "Longest total time for an answer (seconds)");

  await enter(header, "-1");
  expect(page.text()).toContain("Enter 0 or more.");
  await enter(idle, "0.0005");
  expect(page.text()).toContain("Enter 0, or 0.001 or more.");
  await enter(total, "3000000");
  expect(page.text()).toContain("Enter 2592000 or less.");
  expect(page.changes()).toEqual([]);

  await enter(header, "15");
  await enter(idle, "1.5");
  await enter(total, "0");
  expect(page.changes().map((c) => c.body)).toEqual([
    { routing: { timeouts: { header_ms: 15000 } } },
    { routing: { timeouts: { idle_ms: 1500 } } },
    { routing: { timeouts: { total_ms: 0 } } },
  ]);
});

test("with a config.yaml the upstream time limit rows are shown turned off, saying why", async () => {
  const page = await mountRules({ "GET /config": ok({ format: "yaml", hash: "x", content: "" }) });
  for (const label of [
    "Wait for an AI service to start answering (seconds)",
    "Longest pause while an answer is coming in (seconds)",
    "Longest total time for an answer (seconds)",
  ]) {
    const row = all(page.root, "div").find(
      (d) =>
        attr(d, "data-part") === "setting-row" &&
        all(d, "input").some((i) => attr(i, "aria-label") === label),
    );
    expect(row && attr(row, "data-disabled")).toBe("");
    expect(row?.textContent).toContain("Your settings file is a CLIProxyAPI config.yaml");
  }
});

test("Rest an account after it fails sends the inverse of disable-cooling", async () => {
  const page = await mountRules();
  const box = toggle(page.root, "Rest an account after it fails");
  expect(box.checked).toBe(true);
  await flip(box);
  expect(page.changes()[0]).toEqual({
    method: "PATCH",
    path: "/settings",
    body: { routing: { disable_cooling: true } },
  });
});

test("a switch turned back before the page has read core again is sent on the version its first change made", async () => {
  let stored: CoreSettings = { ...settings(), hash: "h0" };
  let saves = 0;
  let reads = 0;
  const page = await mount(
    {
      "GET /settings": () => {
        reads++;
        return reads === 2 ? (new Promise(() => {}) as unknown as Reply<unknown>) : ok(stored);
      },
      "PATCH /settings": (call: Call) => {
        const { base_hash, ...change } = call.body as {
          base_hash?: string;
          routing: Partial<CoreSettings["routing"]>;
        };
        if (base_hash !== stored.hash) return { status: 409, error: { code: "conflict", message: "stale" } };
        stored = { ...stored, routing: { ...stored.routing, ...change.routing }, hash: `h${++saves}` };
        return ok(stored);
      },
    },
    "rules",
  );
  const box = toggle(page.root, "Rest an account after it fails");
  await flip(box);
  expect(stored.routing.disable_cooling).toBe(true);
  await flip(box);
  expect(page.changes().map((c) => c.body)).toEqual([
    { routing: { disable_cooling: true }, base_hash: "h0" },
    { routing: { disable_cooling: false }, base_hash: "h1" },
  ]);
  expect(stored.routing.disable_cooling).toBe(false);
  expect(box.checked).toBe(true);
});

test("Show tools when a limit resets is the usage-limit quota response", async () => {
  const page = await mountRules();
  const box = toggle(page.root, "Show tools when a limit resets");
  expect(box.checked).toBe(false);
  await flip(box);
  expect(page.changes()[0]?.body).toEqual({
    routing: { quota_response_mode: "usage-limit" },
  });
});

test("a core that already shows the limit message reads the switch on, and off sends retryable", async () => {
  const on = settings();
  on.routing.quota_response_mode = "usage-limit";
  const page = await mountRules({ "GET /settings": ok(on) });
  const box = toggle(page.root, "Show tools when a limit resets");
  expect(box.checked).toBe(true);
  await flip(box);
  expect(page.changes()[0]?.body).toEqual({ routing: { quota_response_mode: "retryable" } });
});

test("Extra rounds shows Automatic when empty, and emptying it sends null", async () => {
  const set = settings();
  set.routing.request_retry = 3;
  const page = await mountRules({ "GET /settings": ok(set) });
  const input = byLabel(page.root, "input", "Extra rounds when every account fails");
  expect(attr(input, "placeholder")).toBe("Automatic");
  await enter(input, "");
  expect(page.changes()[0]?.body).toEqual({ routing: { request_retry: null } });
});

test("a number below its lowest value is refused before anything is sent, and keeps the typed text", async () => {
  const page = await mountRules();
  const input = byLabel(page.root, "input", "Accounts to try per round");
  await enter(input, "-3");
  expect(page.changes()).toEqual([]);
  expect(input.value).toBe("-3");
  expect(page.text()).toContain("Enter 0 or more.");
});

test("the release time is shown only while Keep a conversation on one account is on", async () => {
  const page = await mountRules();
  expect(page.text()).not.toContain("Release a quiet conversation after");
  const on = settings({ session_affinity: { enabled: true, ttl_ms: 3_600_000 } });
  const again = await mountRules({ "GET /settings": ok(on) });
  expect(again.text()).toContain("Release a quiet conversation after");
});

test("a rule that core refuses goes back to the saved value with core's message", async () => {
  const page = await mountRules({
    "PATCH /settings": { status: 400, error: { code: "bad", message: "no such strategy" } },
  });
  const box = toggle(page.root, "Rest an account after it fails");
  await flip(box);
  expect(page.text()).toContain("no such strategy");
  expect(box.checked).toBe(true);
});

test("a number rule that core refuses keeps the typed text with core's message", async () => {
  const page = await mountRules({
    "PATCH /settings": { status: 400, error: { code: "invalid_request", message: "too many accounts" } },
  });
  const input = byLabel(page.root, "input", "Accounts to try per round");
  await enter(input, "999");
  expect(input.value).toBe("999");
  expect(page.text()).toContain("too many accounts");
});

test("with a config.yaml settings file there is a notice and no way to add a fallback", async () => {
  const page = await mount({ "GET /config": ok({ format: "yaml", hash: "x", content: "" }) });
  expect(page.text()).toContain(
    "pluxy's settings file is CLIProxyAPI's config.yaml, which cannot hold fallbacks.",
  );
  expect(all(page.root, "button").some((b) => b.textContent === "+ Add a fallback")).toBe(false);
});

test("with no fallbacks the list says what happens without one", async () => {
  const page = await mount();
  expect(page.text()).toContain(
    "No fallbacks yet. When every account for a model is out, its requests wait or fail until one is back.",
  );
});

test("fallbacks are lines of the model asked for and its steps in order", async () => {
  const page = await mount({
    "GET /chains": ok({
      chains: [
        {
          name: "claude-opus-4-7",
          steps: [
            { model: "claude-opus-4-7" },
            { model: "claude-opus-4-7", provider: "pluxy/claude", kind: "api_key" },
            { model: "gpt-5.5", provider: "pluxy/codex" },
            { model: "g", provider: "pluxy/gemini", accounts: ["g1"] },
          ],
        },
      ],
    }),
  });
  expect(chainsShown(page.root)).toEqual([
    {
      asked: "claude-opus-4-7",
      steps: [
        "claude-opus-4-7",
        "claude-opus-4-7 (Claude, API keys)",
        "gpt-5.5 (ChatGPT (Codex))",
        "g (Gemini, only g1)",
      ],
    },
  ]);
});

test("the fallback editor lets each step pick an account kind and sends it on save", async () => {
  const page = await mount({
    "GET /accounts": ok({
      accounts: [
        account("c-sub", { extension: "pluxy/claude", kind: "oauth", label: "Work sub" }),
        account("c-key", { extension: "pluxy/claude", kind: "api_key", label: "Backup key" }),
      ],
    }),
  });
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  const [name] = editors(page.root)[0] ? all(editors(page.root)[0] as FakeNode, "input") : [];
  if (!name) throw new Error("no editor");
  name.value = "claude-sonnet-4-6";
  await act(async () => {
    name.dispatchEvent(new Event("input"));
  });
  const step2Model = byLabel(page.root, "input", "Model, step 2");
  step2Model.value = "claude-sonnet-4-6";
  await act(async () => {
    step2Model.dispatchEvent(new Event("input"));
  });
  await choose(page.root, "Provider, step 2", "Claude");
  await choose(page.root, "Account kind, step 2", "API keys");
  expect(stepAccounts(page.root, 2)).toEqual(["Backup key"]);
  await act(async () => {
    editors(page.root)[0]?.dispatchEvent(new Event("submit"));
  });
  await settle();
  expect(page.changes()).toEqual([
    {
      method: "PUT",
      path: "/chains/claude-sonnet-4-6",
      body: {
        steps: [
          { model: "claude-sonnet-4-6" },
          { model: "claude-sonnet-4-6", provider: "pluxy/claude", kind: "api_key" },
        ],
      },
    },
  ]);
});

const stepAccounts = (root: FakeNode, n: number) =>
  text(byLabel(root, "fieldset", `Only some accounts, step ${n}`), "label");
const kindChoices = (root: FakeNode, n: number) => optionsOf(root, `Account kind, step ${n}`);
const PROVIDER_LABEL: Record<string, string> = { "pluxy/claude": "Claude", "pluxy/gemini": "Gemini" };
const KIND_LABEL: Record<string, string> = {
  "": "Default kind",
  oauth: "Subscriptions",
  api_key: "API keys",
  service_account: "service_account",
};

async function openEditorOnStep2(page: { root: FakeNode }, provider: string) {
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  const [name] = all(editors(page.root)[0] as FakeNode, "input");
  if (!name) throw new Error("no editor");
  name.value = "claude-sonnet-4-6";
  await act(async () => {
    name.dispatchEvent(new Event("input"));
  });
  const model = byLabel(page.root, "input", "Model, step 2");
  model.value = "claude-sonnet-4-6";
  await act(async () => {
    model.dispatchEvent(new Event("input"));
  });
  await chooseProvider(page, provider);
}

async function chooseProvider(page: { root: FakeNode }, provider: string) {
  await choose(page.root, "Provider, step 2", PROVIDER_LABEL[provider] ?? provider);
}

async function chooseKind(page: { root: FakeNode }, n: number, kind: string) {
  await choose(page.root, `Account kind, step ${n}`, KIND_LABEL[kind] ?? kind);
}

const mixedAccounts = ok({
  accounts: [
    account("c-sub", { kind: "oauth", label: "Work sub" }),
    account("c-key", { kind: "api_key", label: "Backup key" }),
    account("c-quota", { kind: "oauth", label: "Watched sub", quota_only: true }),
    account("g-sa", { extension: "pluxy/gemini", kind: "service_account", label: "Vertex project" }),
    account("g-key", { extension: "pluxy/gemini", kind: "api_key", label: "Gemini key" }),
  ],
});

test("the kind choice offers the kinds of the chosen provider's accounts, or of all accounts without one", async () => {
  const page = await mount({ "GET /accounts": mixedAccounts });
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  expect(await kindChoices(page.root, 2)).toEqual([
    "Default kind",
    "Subscriptions",
    "API keys",
    "service_account",
  ]);
  await chooseProvider(page, "pluxy/claude");
  expect(await kindChoices(page.root, 2)).toEqual(["Default kind", "Subscriptions", "API keys"]);
  await chooseProvider(page, "pluxy/gemini");
  expect(await kindChoices(page.root, 2)).toEqual(["Default kind", "API keys", "service_account"]);
});

test("a kind narrows the accounts a step can name", async () => {
  const page = await mount({ "GET /accounts": mixedAccounts });
  await openEditorOnStep2(page, "pluxy/gemini");
  expect(stepAccounts(page.root, 2)).toEqual(["Gemini key", "Vertex project"]);
  await chooseKind(page, 2, "service_account");
  expect(stepAccounts(page.root, 2)).toEqual(["Vertex project"]);
  await chooseKind(page, 2, "");
  expect(stepAccounts(page.root, 2)).toEqual(["Gemini key", "Vertex project"]);
});

test("changing a step's kind drops the accounts it had chosen that are not of the new kind", async () => {
  const page = await mount({ "GET /accounts": mixedAccounts });
  await openEditorOnStep2(page, "pluxy/claude");
  const sub = all(byLabel(page.root, "fieldset", "Only some accounts, step 2"), "label").find((l) =>
    l.textContent.startsWith("Work sub"),
  );
  const box = sub && all(sub, "input")[0];
  if (!box) throw new Error("no Work sub checkbox");
  await flip(box);
  await chooseKind(page, 2, "oauth");
  expect(stepAccounts(page.root, 2)).toEqual(["Work sub"]);
  await chooseKind(page, 2, "api_key");
  expect(stepAccounts(page.root, 2)).toEqual(["Backup key"]);
  await act(async () => {
    editors(page.root)[0]?.dispatchEvent(new Event("submit"));
  });
  await settle();
  expect(page.changes()).toEqual([
    {
      method: "PUT",
      path: "/chains/claude-sonnet-4-6",
      body: {
        steps: [
          { model: "claude-sonnet-4-6" },
          { model: "claude-sonnet-4-6", provider: "pluxy/claude", kind: "api_key" },
        ],
      },
    },
  ]);
});

test("a saved kind no account has is still shown and kept when the step is saved", async () => {
  const page = await mount({
    "GET /accounts": mixedAccounts,
    "GET /chains": ok({
      chains: [
        {
          name: "m",
          steps: [{ model: "m" }, { model: "m", provider: "pluxy/claude", kind: "retired_kind" }],
        },
      ],
    }),
  });
  const fallback = all(page.root, "div").find((n) => attr(n, "data-part") === "fallback");
  if (!fallback) throw new Error("no fallback row");
  await act(async () => {
    button(fallback, "Edit").dispatchEvent(new Event("click"));
  });
  expect(await kindChoices(page.root, 2)).toEqual([
    "Default kind",
    "Subscriptions",
    "API keys",
    "retired_kind",
  ]);
  expect(combobox(page.root, "Account kind, step 2").textContent).toBe("retired_kind");
  await act(async () => {
    editors(page.root)[0]?.dispatchEvent(new Event("submit"));
  });
  await settle();
  expect(page.changes()).toEqual([
    {
      method: "PUT",
      path: "/chains/m",
      body: { steps: [{ model: "m" }, { model: "m", provider: "pluxy/claude", kind: "retired_kind" }] },
    },
  ]);
});

test("Save checks the editor and asks core nothing while something is wrong", async () => {
  const page = await mount();
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  await act(async () => {
    editors(page.root)[0]?.dispatchEvent(new Event("submit"));
  });
  await settle();
  expect(page.text()).toContain("Enter the model a tool asks for.");
  expect(page.changes()).toEqual([]);
});

test("a fallback refused because no account serves a step says what to do next", async () => {
  const page = await mount({
    "PUT /chains/m": {
      status: 422,
      error: { code: "unserved", message: "chain m: step 2, other: no account serves it" },
    },
  });
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  const [name] = editors(page.root)[0] ? all(editors(page.root)[0] as FakeNode, "input") : [];
  if (!name) throw new Error("no editor");
  name.value = "m";
  await act(async () => {
    name.dispatchEvent(new Event("input"));
  });
  const step2 = byLabel(page.root, "input", "Model, step 2");
  step2.value = "other";
  await act(async () => {
    step2.dispatchEvent(new Event("input"));
  });
  await act(async () => {
    editors(page.root)[0]?.dispatchEvent(new Event("submit"));
  });
  await settle();
  expect(page.text()).toContain(
    "pluxy could not save this fallback: step 2, other: no account serves it. Pick a model your accounts serve (Tools › Models lists them), or add an account that serves it first.",
  );
});

test("a fallback core refuses keeps the editor open with core's message", async () => {
  const page = await mount({
    "PUT /chains/m": { status: 422, error: { code: "refused", message: "no account serves step 2" } },
  });
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  const [name] = editors(page.root)[0] ? all(editors(page.root)[0] as FakeNode, "input") : [];
  if (!name) throw new Error("no editor");
  name.value = "m";
  await act(async () => {
    name.dispatchEvent(new Event("input"));
  });
  const step2 = byLabel(page.root, "input", "Model, step 2");
  step2.value = "other";
  await act(async () => {
    step2.dispatchEvent(new Event("input"));
  });
  await act(async () => {
    editors(page.root)[0]?.dispatchEvent(new Event("submit"));
  });
  await settle();
  expect(page.changes()).toEqual([
    {
      method: "PUT",
      path: "/chains/m",
      body: { steps: [{ model: "m" }, { model: "other" }] },
    },
  ]);
  expect(page.text()).toContain("pluxy could not save this fallback: no account serves step 2");
  expect(editors(page.root)).toHaveLength(1);
});

type Steps = { model: string }[];

function chainCore(start: Record<string, Steps>) {
  let version = 1;
  let chains = { ...start };
  const etag = () => `"v${version}"`;
  const list = () => Object.entries(chains).map(([name, steps]) => ({ name, steps }));
  const stale = (): Reply<unknown> => ({
    status: 412,
    error: { code: "precondition_failed", message: "the settings changed" },
    etag: etag(),
  });
  const write = (call: Call, change: () => Reply<unknown>): Reply<unknown> => {
    if (call.ifMatch !== etag()) return stale();
    const done = change();
    if (done.status < 300) version++;
    return { ...done, etag: etag() };
  };
  const answersFor = (name: string): Answers => ({
    "GET /chains": () => ({ status: 200, body: { chains: list() }, etag: etag() }),
    [`PUT /chains/${name}`]: (call) =>
      write(call, () => {
        const { steps } = call.body as { steps: Steps };
        chains = { ...chains, [name]: steps };
        return { status: 200, body: { name, steps } };
      }),
    [`DELETE /chains/${name}`]: (call) =>
      write(call, () => {
        if (!(name in chains))
          return { status: 404, error: { code: "not_found", message: "no such fallback" } };
        chains = Object.fromEntries(Object.entries(chains).filter(([key]) => key !== name));
        return { status: 204 };
      }),
  });
  return {
    answersFor,
    etag,
    has: (name: string) => name in chains,
    elsewhere(change: Record<string, Steps>) {
      chains = { ...chains, ...change };
      version++;
    },
    removedElsewhere(name: string) {
      chains = Object.fromEntries(Object.entries(chains).filter(([key]) => key !== name));
      version++;
    },
  };
}

const THEIRS: Steps = [{ model: "m" }, { model: "theirs" }];
const MINE: Steps = [{ model: "m" }, { model: "x" }];
const putsTo = (page: { calls: Call[] }, name: string) =>
  page.calls.filter((c) => c.method === "PUT" && c.path === `/chains/${name}`);
const deletesOf = (page: { calls: Call[] }, name: string) =>
  page.calls.filter((c) => c.method === "DELETE" && c.path === `/chains/${name}`);

async function openEditor(page: Awaited<ReturnType<typeof mount>>) {
  const row = all(page.root, "div").find((n) => attr(n, "data-part") === "fallback");
  if (!row) throw new Error("no fallback row");
  await act(async () => {
    button(row, "Edit").dispatchEvent(new Event("click"));
  });
}
async function saveEditor(page: Awaited<ReturnType<typeof mount>>) {
  await act(async () => {
    editors(page.root)[0]?.dispatchEvent(new Event("submit"));
  });
  await settle();
}
async function removeFallback(page: Awaited<ReturnType<typeof mount>>, name: string) {
  await act(async () => {
    byLabel(page.root, "button", `Remove the fallback for ${name}…`).dispatchEvent(new Event("click"));
  });
  await act(async () => {
    button(page.root, "Remove").dispatchEvent(new Event("click"));
  });
  await settle();
}

test("saving an existing fallback sends the version of the list it was shown", async () => {
  const core = chainCore({ m: MINE });
  const page = await mount(core.answersFor("m"));
  await openEditor(page);
  await saveEditor(page);
  expect(putsTo(page, "m")).toEqual([
    { method: "PUT", path: "/chains/m", body: { steps: MINE }, ifMatch: '"v1"' },
  ]);
  expect(editors(page.root)).toHaveLength(0);
});

test("a save refused as stale, where this fallback is unchanged, is sent again on the newer version and closes the editor", async () => {
  const core = chainCore({ m: MINE, other: [{ model: "o" }] });
  const page = await mount(core.answersFor("m"));
  await openEditor(page);
  core.elsewhere({ other: [{ model: "o2" }] });
  await saveEditor(page);
  expect(putsTo(page, "m").map((c) => c.ifMatch)).toEqual(['"v1"', '"v2"']);
  expect(editors(page.root)).toHaveLength(0);
  expect(page.text()).not.toContain("changed somewhere else");
  expect(core.etag()).toBe('"v3"');
});

test("a save refused as stale, where this fallback changed, sends nothing more, keeps the editor, shows the list as it is, and a second Save goes on the newer version", async () => {
  const core = chainCore({ m: MINE });
  const page = await mount(core.answersFor("m"));
  await openEditor(page);
  core.elsewhere({ m: THEIRS });
  await saveEditor(page);
  expect(putsTo(page, "m").map((c) => c.ifMatch)).toEqual(['"v1"']);
  expect(page.text()).toContain("This fallback was changed somewhere else since you opened it");
  expect(editors(page.root)).toHaveLength(1);
  expect(all(page.root, "span").some((n) => n.textContent === "theirs")).toBe(true);
  await saveEditor(page);
  expect(putsTo(page, "m").map((c) => c.ifMatch)).toEqual(['"v1"', '"v2"']);
  expect(putsTo(page, "m")[1]?.body).toEqual({ steps: MINE });
  expect(editors(page.root)).toHaveLength(0);
  expect(page.text()).not.toContain("changed somewhere else");
});

test("a fallback saved as new is sent on the version of the list too", async () => {
  const core = chainCore({ m: MINE });
  const page = await mount(core.answersFor("n"));
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  const [name] = all(editors(page.root)[0] as FakeNode, "input");
  if (!name) throw new Error("no editor");
  name.value = "n";
  await act(async () => {
    name.dispatchEvent(new Event("input"));
  });
  const step2 = byLabel(page.root, "input", "Model, step 2");
  step2.value = "other";
  await act(async () => {
    step2.dispatchEvent(new Event("input"));
  });
  await saveEditor(page);
  expect(putsTo(page, "n").map((c) => c.ifMatch)).toEqual(['"v1"']);
  expect(core.has("n")).toBe(true);
});

test("removing a fallback sends the version of the list it was shown", async () => {
  const core = chainCore({ m: MINE });
  const page = await mount(core.answersFor("m"));
  await removeFallback(page, "m");
  expect(deletesOf(page, "m")).toEqual([
    { method: "DELETE", path: "/chains/m", body: undefined, ifMatch: '"v1"' },
  ]);
  expect(core.has("m")).toBe(false);
});

test("a remove refused as stale, where this fallback is unchanged, is sent again on the newer version", async () => {
  const core = chainCore({ m: MINE, other: [{ model: "o" }] });
  const page = await mount(core.answersFor("m"));
  core.elsewhere({ other: [{ model: "o2" }] });
  await removeFallback(page, "m");
  expect(deletesOf(page, "m").map((c) => c.ifMatch)).toEqual(['"v1"', '"v2"']);
  expect(core.has("m")).toBe(false);
  expect(page.text()).not.toContain("changed somewhere else");
});

test("a remove refused as stale, where this fallback changed, sends nothing more, says so, and shows the list as it is", async () => {
  const core = chainCore({ m: MINE });
  const page = await mount(core.answersFor("m"));
  core.elsewhere({ m: THEIRS });
  await removeFallback(page, "m");
  expect(deletesOf(page, "m").map((c) => c.ifMatch)).toEqual(['"v1"']);
  expect(core.has("m")).toBe(true);
  expect(page.text()).toContain("This fallback was changed somewhere else since the list was read");
  expect(all(page.root, "span").some((n) => n.textContent === "theirs")).toBe(true);
});

test("a remove refused as stale, where this fallback was already removed elsewhere, is sent again, ends on its 404 without a notice, and the list reloads", async () => {
  const core = chainCore({ m: MINE, other: [{ model: "o" }] });
  const page = await mount(core.answersFor("m"));
  const reads = () => page.calls.filter((c) => c.method === "GET" && c.path === "/chains").length;
  const readsBefore = reads();
  core.removedElsewhere("m");
  await removeFallback(page, "m");
  expect(deletesOf(page, "m").map((c) => c.ifMatch)).toEqual(['"v1"', '"v2"']);
  expect(page.text()).not.toContain("changed somewhere else");
  expect(page.text()).not.toContain("could not remove");
  expect(reads()).toBeGreaterThan(readsBefore + 1);
  expect(all(page.root, "div").filter((n) => attr(n, "data-part") === "fallback")).toHaveLength(1);
});

test("a new fallback whose name was created elsewhere says so, becomes an edit of that fallback, and a second Save goes on the newer version", async () => {
  const core = chainCore({ m: MINE });
  const page = await mount(core.answersFor("n"));
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  const [name] = all(editors(page.root)[0] as FakeNode, "input");
  if (!name) throw new Error("no editor");
  name.value = "n";
  await act(async () => {
    name.dispatchEvent(new Event("input"));
  });
  const step2 = byLabel(page.root, "input", "Model, step 2");
  step2.value = "other";
  await act(async () => {
    step2.dispatchEvent(new Event("input"));
  });
  core.elsewhere({ n: [{ model: "n" }, { model: "theirs" }] });
  await saveEditor(page);
  expect(putsTo(page, "n").map((c) => c.ifMatch)).toEqual(['"v1"']);
  expect(page.text()).toContain("This fallback was changed somewhere else since you opened it");
  expect(editors(page.root)).toHaveLength(1);
  await saveEditor(page);
  expect(putsTo(page, "n").map((c) => c.ifMatch)).toEqual(['"v1"', '"v2"']);
  expect(putsTo(page, "n")[1]?.body).toEqual({ steps: [{ model: "n" }, { model: "other" }] });
  expect(page.text()).not.toContain("There is already a fallback");
  expect(editors(page.root)).toHaveLength(0);
});

test("a save refused as stale, where the list still has the same version, shows core's message from the refusal and sends once", async () => {
  const page = await mount({
    "GET /chains": () => ({ status: 200, body: { chains: [{ name: "m", steps: MINE }] }, etag: '"v1"' }),
    "PUT /chains/m": () => ({
      status: 412,
      error: { code: "precondition_failed", message: "a change is waiting to be loaded" },
      etag: '"v2"',
    }),
  });
  await openEditor(page);
  await saveEditor(page);
  expect(putsTo(page, "m").map((c) => c.ifMatch)).toEqual(['"v1"']);
  expect(page.text()).toContain("pluxy could not save this fallback: a change is waiting to be loaded");
  expect(editors(page.root)).toHaveLength(1);
});

test("editing an existing fallback opens the editor inline inside its row and renders step chips", async () => {
  const page = await mount({
    "GET /chains": ok({
      chains: [
        {
          name: "claude-opus-4-7",
          steps: [
            { model: "claude-opus-4-7", provider: "pluxy/claude" },
            { model: "gpt-5.5", provider: "pluxy/codex" },
          ],
        },
      ],
    }),
  });
  const fallback = all(page.root, "div").find((n) => attr(n, "data-part") === "fallback");
  if (!fallback) throw new Error("no fallback row");
  const chips = all(fallback, "span").filter((n) => attr(n, "class") === "fallback-chip");
  expect(chips).toHaveLength(2);
  const marks = all(fallback, "span").filter((n) => attr(n, "data-part") === "provider-mark");
  expect(marks).toHaveLength(2);
  await act(async () => {
    button(fallback, "Edit").dispatchEvent(new Event("click"));
  });
  expect(attr(fallback, "data-open")).toBe("");
  expect(all(fallback, "form").filter((n) => attr(n, "data-part") === "fallback-editor")).toHaveLength(1);
});

const refreshNotices = (root: FakeNode) =>
  all(root, "div")
    .filter((n) => attr(n, "data-part") === "refresh-notice")
    .map((n) => n.textContent);

test("a failed refresh over loaded data keeps the page under the notice of what failed", async () => {
  let failAccounts = false;
  const base: Record<string, Answer> = {
    "GET /accounts": ok({ accounts: [account("a1"), account("a2")] }),
    "GET /settings": ok(settings()),
    "GET /chains": ok({ chains: [] }),
    "GET /models": ok({
      models: [{ id: "claude-x", upstream: "claude-x", extension: "pluxy/claude", accounts: [] }],
    }),
    "GET /route?model=claude-x": ok(plan({ order: [step("a1")] })),
    "GET /route?model=claude-opus-4-7": ok(plan({ order: [step("a1")] })),
    "GET /config": ok({ format: "json", hash: "x", content: "{}" }),
    "GET /status": ok({ extensions: [{ id: "pluxy/claude" }] }),
  };
  const host = {
    call: async (method: Method, path: string): Promise<Reply<unknown>> => {
      if (method === "GET" && path === "/accounts" && failAccounts) return hiccup;
      const ans = base[`${method} ${path}`];
      return ans && ans !== "pending" ? ans : ok({});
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
  const live = await mountIn(
    <KitContext.Provider value={kit}>
      <RefreshFrame>
        <RoutingPage />
      </RefreshFrame>
    </KitContext.Provider>,
  );
  expect(live.text()).toContain("a1");
  failAccounts = true;
  await act(async () => {
    button(live.root, "Refresh").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(refreshNotices(live.root)).toEqual([expect.stringMatching(/^Could not refresh accounts\./)]);
  expect(live.text()).not.toContain("Could not refresh. Showing");
  expect(live.text()).toContain("a1");
});

test("one failed refresh across every read shows one notice, keeps an empty fallback list, and Try again reloads everything including limits", async () => {
  let failRefresh = false;
  const calls: string[] = [];
  const base: Record<string, Answer> = {
    "GET /accounts": ok({ accounts: [account("a1"), account("a2")] }),
    "GET /accounts/a1/quota": ok({
      quota: { plan: "Pro", limits: [{ id: "5h", window_seconds: 5 * 3600, used_percent: 15 }] },
    }),
    "GET /accounts/a2/quota": ok({
      quota: { plan: "Pro", limits: [{ id: "5h", window_seconds: 5 * 3600, used_percent: 15 }] },
    }),
    "GET /settings": ok(settings()),
    "GET /chains": ok({
      chains: [
        {
          name: "claude-opus-4-7",
          steps: [{ model: "claude-opus-4-7" }, { model: "gpt-5.5", provider: "pluxy/codex" }],
        },
      ],
    }),
    "GET /models": ok({
      models: [{ id: "claude-x", upstream: "claude-x", extension: "pluxy/claude", accounts: [] }],
    }),
    "GET /route?model=claude-x": ok(plan({ order: [step("a1")] })),
    "GET /route?model=claude-opus-4-7": ok(plan({ order: [step("a1")] })),
    "GET /config": ok({ format: "json", hash: "x", content: "{}" }),
    "GET /status": ok({ extensions: [{ id: "pluxy/claude" }] }),
  };
  const host = {
    call: async (method: Method, path: string): Promise<Reply<unknown>> => {
      calls.push(`${method} ${path}`);
      if (method === "GET" && failRefresh) return hiccup;
      const ans = base[`${method} ${path}`];
      return ans && ans !== "pending" ? ans : ok({});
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
  const live = await mountIn(
    <KitContext.Provider value={kit}>
      <RefreshFrame>
        <RoutingPage />
      </RefreshFrame>
    </KitContext.Provider>,
  );
  expect(live.text()).toContain("a1");
  expect(live.text()).toContain("claude-opus-4-7");

  failRefresh = true;
  await act(async () => {
    button(live.root, "Refresh").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(refreshNotices(live.root)).toEqual([expect.stringMatching(/^Could not refresh accounts, /)]);
  expect(live.text()).not.toContain("Could not refresh. Showing");
  expect(all(live.root, "button").filter((b) => b.textContent === "Try again")).toHaveLength(1);
  expect(live.text()).toContain("a1");
  expect(live.text()).toContain("claude-opus-4-7");

  failRefresh = false;
  calls.length = 0;
  await act(async () => {
    button(live.root, "Try again").dispatchEvent(new Event("click"));
  });
  await settle();
  for (const path of [
    "GET /accounts",
    "GET /settings",
    "GET /chains",
    "GET /models",
    "GET /config",
    "GET /status",
    "GET /accounts/a1/quota?max_age=120s",
  ]) {
    expect(calls).toContain(path);
  }
  expect(live.text()).not.toContain("Could not refresh");

  base["GET /chains"] = ok({ chains: [] });
  await act(async () => {
    button(live.root, "Refresh").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(live.text()).toContain("No fallbacks yet.");
  failRefresh = true;
  await act(async () => {
    button(live.root, "Refresh").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(refreshNotices(live.root)).toEqual([expect.stringMatching(/^Could not refresh accounts, /)]);
  expect(live.text()).not.toContain("Could not refresh. Showing");
  expect(live.text()).toContain("No fallbacks yet.");
  expect(live.text()).not.toContain("Could not read the fallbacks.");
});

const step = (id: string, more: Partial<RouteStep> = {}): RouteStep => ({
  id,
  account: `acc_${id}`,
  provider: "pluxy/claude",
  model: "claude-x",
  priority: 0,
  pick: "first",
  ...more,
});

const left = (id: string, reason: string, more: Partial<RouteLeftOut> = {}): RouteLeftOut => ({
  id,
  account: `acc_${id}`,
  provider: "pluxy/claude",
  model: "claude-x",
  state: "ok",
  reason,
  ...more,
});

const plan = (more: Partial<RoutePlan> = {}): RoutePlan => ({
  model: "claude-x",
  strategy: "round-robin",
  affinity: false,
  order: [],
  left_out: [],
  ...more,
});

test("rules in milliseconds show seconds or minutes and send milliseconds, and -1 stays -1", async () => {
  const page = await mountRules();
  const wait = byLabel(page.root, "input", "Longest wait for a free account (seconds)");
  expect(wait.value).toBe("30");
  await enter(wait, "5");
  const rest = byLabel(page.root, "input", "Rest after an AI service error (seconds)");
  await enter(rest, "-1");
  const refresh = byLabel(page.root, "input", "Read each account's limits again after (minutes)");
  expect(refresh.value).toBe("30");
  await enter(refresh, "10");
  expect(page.changes().map((c) => c.body)).toEqual([
    { routing: { max_wait_ms: 5000 } },
    { routing: { transient_error_cooldown_ms: -1 } },
    { routing: { quota_refresh_ms: 600_000 } },
  ]);
});

test("Say in replies how pluxy routed them sends routing.explain", async () => {
  const page = await mountRules();
  const box = toggle(page.root, "Say in replies how pluxy routed them");
  expect(box.checked).toBe(true);
  await flip(box);
  expect(page.changes()[0]?.body).toEqual({ routing: { explain: false } });
});

const managedOnHome = (home: string) => ({
  ...SETTINGS_SCHEMA,
  settings: SETTINGS_SCHEMA.settings.map((s) => (s.name.startsWith("routing.") ? { ...s, home } : s)),
});

test("on a device its home manages, every rule is shown turned off, naming your home", async () => {
  const page = await mountRules({ "GET /settings/schema": ok(managedOnHome("studio")) });
  const rows = all(page.root, "div").filter(
    (d) =>
      attr(d, "data-part") === "setting-row" &&
      all(d, "input").length + all(d, "button").filter((b) => attr(b, "role") === "combobox").length > 0,
  );
  expect(rows.length).toBeGreaterThan(10);
  for (const row of rows) {
    expect(attr(row, "data-disabled")).toBe("");
    expect(row.textContent).toContain("Managed on your home studio. Change it there.");
  }
});

test("on a device its home manages, fallbacks are listed with no way to add, edit or remove one", async () => {
  const page = await mount({
    "GET /chains": ok({
      home: "studio",
      chains: [
        {
          name: "smart",
          steps: [{ model: "claude-opus-4-7" }, { model: "gpt-5.5", provider: "pluxy/codex" }],
        },
      ],
    }),
  });
  expect(page.text()).toContain(
    "Managed on your home studio: change fallbacks there, and this pluxy follows.",
  );
  expect(chainsShown(page.root)).toEqual([
    { asked: "smart", steps: ["claude-opus-4-7", "gpt-5.5 (ChatGPT (Codex))"] },
  ]);
  const labels = all(page.root, "button").map((b) => attr(b, "aria-label") ?? b.textContent);
  expect(labels).not.toContain("+ Add a fallback");
  expect(labels).not.toContain("Edit the fallback for smart");
  expect(labels.some((l) => l.startsWith("Remove"))).toBe(false);
});

const SERVED = {
  "GET /models": ok({
    models: [{ id: "claude-x", upstream: "claude-x", extension: "pluxy/claude", accounts: [] }],
  }),
};
const picture = (root: FakeNode) => {
  const found = all(root, "section").find((n) => attr(n, "data-part") === "route-picture");
  if (!found) throw new Error("no picture");
  return found;
};
const answer = (root: FakeNode) =>
  all(picture(root), "p").find((n) => attr(n, "class") === "rp-answer")?.textContent;
const rows = (root: FakeNode) =>
  all(picture(root), "li")
    .filter((n) => attr(n, "data-part") === "route-step")
    .map((n) => [
      attr(n, "data-account"),
      all(n, "span").find((x) => attr(x, "class") === "rp-why")?.textContent,
    ]);
const routeCalls = (calls: Call[]) => calls.filter((c) => c.path.startsWith("/route?")).map((c) => c.path);
const soon = (minutes: number) => new Date(Date.now() + minutes * 60_000).toISOString();
const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
const claudeUse = (models: string[]) => ({
  total_requests: models.length,
  models: models.map((name, i) => ({
    name,
    total_requests: 9 - i,
    success_count: 9 - i,
    failure_count: 0,
    success_rate: 1,
  })),
  keys: [{ name: "k1", label: "Claude Code", total_requests: 4 }],
});

test("the page opens on the model asked for most, and a tool brings the one it asks for most", async () => {
  const page = await mount({
    "GET /models": ok({
      models: ["claude-x", "claude-y"].map((id) => ({
        id,
        upstream: id,
        extension: "pluxy/claude",
        accounts: [],
      })),
    }),
    "GET /usage?since=7d": ok(claudeUse(["claude-y", "claude-x"])),
    "GET /usage?since=7d&key=k1": ok(claudeUse(["claude-x"])),
    "GET /route?model=claude-y": ok(plan({ model: "claude-y", order: [step("a1")] })),
    "GET /route?model=claude-x&key=k1": ok(plan({ order: [step("a2")] })),
    "GET /client-keys": ok({
      keys: [{ id: "k1", masked: "x", label: "Claude Code", tools: ["claude-code"] }],
    }),
  });
  await settle();
  expect(combobox(page.root, "Model").textContent).toBe("claude-y");
  await press(combobox(page.root, "Tool"));
  await press(shownOptions(page.root).find((o) => o.textContent.startsWith("Claude Code")) as FakeNode);
  await settle();
  expect(combobox(page.root, "Model").textContent).toBe("claude-x");
  expect(rows(page.root).map(([id]) => id)).toEqual(["a2"]);
});

const TOOL_KEYS = ok({
  keys: [
    { id: "k1", masked: "x", label: "Claude Code", tools: ["claude-code"] },
    { id: "k2", masked: "y", label: "Codex", tools: ["codex"] },
  ],
});
const ONE_MODEL = ok({
  models: [{ id: "claude-x", upstream: "claude-x", extension: "pluxy/claude", accounts: [] }],
});
const ruleMenu = (root: FakeNode, account: string) =>
  all(root, "button").find((b) =>
    [`Who may use ${account}`, `Who may use ${account}: `].some((l) =>
      l.endsWith(" ") ? attr(b, "aria-label")?.startsWith(l) : attr(b, "aria-label") === l,
    ),
  ) as FakeNode;
const pickRule = async (root: FakeNode, account: string, item: string) => {
  await press(ruleMenu(root, account));
  const found = all(root, "button").find((b) => attr(b, "role") === "menuitem" && b.textContent === item);
  if (!found) throw new Error(`no ${item} for ${account}`);
  await press(found);
};

test("with a tool picked, an account can be kept only for it or let in", async () => {
  const page = await mount({
    "GET /accounts": ok({ accounts: [account("a1"), account("a2", { only_for: ["codex"] })] }),
    "GET /usage?since=7d": ok(claudeUse(["claude-x"])),
    "GET /usage?since=7d&key=k1": ok(claudeUse(["claude-x"])),
    "GET /client-keys": TOOL_KEYS,
    "GET /models": ONE_MODEL,
    "GET /route?model=claude-x": ok(plan({ order: [step("a1"), step("a2")] })),
    "GET /route?model=claude-x&key=k1": ok(
      plan({
        order: [step("a1")],
        left_out: [
          { id: "a2", account: "acc_2", provider: "pluxy/claude", state: "ok", reason: "kept_for_others" },
        ],
      }),
    ),
  });
  await settle();
  expect(all(page.root, "button").some((b) => (attr(b, "aria-label") ?? "").startsWith("Who may use"))).toBe(
    false,
  );
  await press(combobox(page.root, "Tool"));
  await press(shownOptions(page.root).find((o) => o.textContent.startsWith("Claude Code")) as FakeNode);
  await settle();
  const kept = all(page.root, "li").find((n) => attr(n, "data-part") === "route-kept");
  expect(kept?.textContent).toContain("Only Codex");
  await pickRule(page.root, "a2", "Let Claude Code use it");
  await pickRule(page.root, "a1", "Only for Claude Code");
  expect(page.changes().map((c) => [c.path, c.body])).toEqual([
    ["/accounts/a2", { only_for: ["codex", "claude-code"], not_for: null }],
    ["/accounts/a1", { only_for: ["claude-code"], not_for: null }],
  ]);
});

test("when every account is kept for other tools the page says so", async () => {
  const page = await mount({
    "GET /accounts": ok({ accounts: [account("a2", { only_for: ["codex"] })] }),
    "GET /usage?since=7d": ok(claudeUse(["claude-x"])),
    "GET /client-keys": TOOL_KEYS,
    "GET /models": ONE_MODEL,
    "GET /route?model=claude-x": ok(
      plan({
        order: [],
        left_out: [
          { id: "a2", account: "acc_2", provider: "pluxy/claude", state: "ok", reason: "kept_for_others" },
        ],
      }),
    ),
  });
  await settle();
  expect(page.text()).toContain("Every account for this model is kept for other tools.");
});

const textField = (root: FakeNode, label: string) => {
  const found = all(root, "label").find((l) => text(l, "span").includes(label));
  const input = found && all(found, "input")[0];
  if (!input) throw new Error(`no field ${label}`);
  return input;
};
const send = async (node: FakeNode, type: string) => {
  await act(async () => {
    node.dispatchEvent(new Event(type));
  });
  await settle();
};

test("text typed in the picture's fields outlives a redraw, and leaving a field unchanged shows what was asked", async () => {
  const page = await mount({
    ...SERVED,
    "GET /route?model=claude-x": ok(plan({ order: [step("a1")] })),
    "GET /route?model=typed": ok(plan({ model: "typed", order: [step("a2")] })),
    "GET /route?model=typed&session=talk": ok(plan({ model: "typed", order: [step("g1")] })),
  });
  await settle();
  const refresh = async () => press(button(page.root, "Refresh"));
  const model = textField(page.root, "Model name");
  expect(model.value).toBe("claude-x");
  model.value = "typed ";
  await send(model, "input");
  await refresh();
  expect(model.value).toBe("typed ");
  await send(model, "change");
  expect(model.value).toBe("typed");
  expect(rows(page.root).map(([id]) => id)).toEqual(["a2"]);

  const session = textField(page.root, "Conversation");
  session.value = "talk";
  await send(session, "input");
  await refresh();
  expect(session.value).toBe("talk");
  await send(session, "change");
  expect(rows(page.root).map(([id]) => id)).toEqual(["g1"]);

  model.value = "";
  await send(model, "input");
  await send(model, "blur");
  expect(model.value).toBe("typed");
});

test("the picture lists the accounts in core's order with why, then the resting ones with when they are back", async () => {
  const [next, later, back] = [soon(60), soon(180), soon(30)];
  const page = await mount({
    ...SERVED,
    "GET /settings": ok(settings({ strategy: "soonest-reset", max_wait_ms: 0 })),
    "GET /accounts": ok({
      accounts: ["a1", "a2", "a3", "a4"]
        .map((id) => account(id, { kind: "oauth" }))
        .concat(account("k1", { kind: "api_key" })),
    }),
    "GET /route?model=claude-x": ok(
      plan({
        strategy: "soonest-reset",
        order: [
          step("a2", { pick: "soonest-reset", rank: { reset: next } }),
          step("a1", { pick: "only-free", rank: { reset: later } }),
        ],
        left_out: [
          left("a4", "disabled"),
          left("a3", "exhausted", { until: back }),
          left("k1", "other_pool", { rule: "pluxy/claude oauth" }),
        ],
      }),
    ),
  });
  expect(answer(page.root)).toBe("Goes to a2 first, then 1 more account.");
  expect(rows(page.root)).toEqual([
    ["a2", `Most to spare, resets ${resetWhen(Date.parse(next), Date.now())}`],
    ["a1", `Resets ${resetWhen(Date.parse(later), Date.now())}`],
    ["a3", `Limit used up, back ${clockText(Date.parse(back), Date.now())}`],
    ["a4", "Turned off"],
  ]);
  const text = picture(page.root).textContent;
  expect(text).toContain("Kept aside: paid per use");
  expect(text).toContain("When they are all outThe request fails");
});

test("one button sends a model to the API key once the subscriptions are out", async () => {
  const page = await mount({
    ...SERVED,
    "GET /accounts": ok({
      accounts: [account("a1", { kind: "oauth" }), account("k1", { kind: "api_key" })],
    }),
    "GET /route?model=claude-x": ok(
      plan({ order: [step("a1")], left_out: [left("k1", "other_pool", { rule: "pluxy/claude oauth" })] }),
    ),
  });
  await press(button(page.root, "Then use k1"));
  expect(page.text()).toContain(
    "When the others are out, claude-x requests go to k1, which is paid per use.",
  );
  expect(page.changes()).toEqual([]);
  await press(button(page.root, "Use it"));
  expect(page.changes().map((c) => [c.method, c.path, c.body])).toEqual([
    [
      "PUT",
      "/chains/claude-x",
      { steps: [{ model: "claude-x" }, { model: "claude-x", provider: "pluxy/claude", kind: "api_key" }] },
    ],
  ]);
});

test("moving an account under one, then the next puts exactly that account in the new place", async () => {
  const page = await mount({
    ...SERVED,
    "GET /settings": ok(settings({ strategy: "fill-first" })),
    "GET /accounts": ok({ accounts: ["a1", "a2", "a3"].map((id) => account(id, { kind: "oauth" })) }),
    "GET /route?model=claude-x": ok(
      plan({
        strategy: "fill-first",
        order: ["a1", "a2", "a3"].map((id) => step(id, { pick: "fill-first" })),
      }),
    ),
  });
  expect(rows(page.root).map(([, why]) => why)).toEqual([
    "Used until it runs out",
    "Next, when the ones above run out",
    "Next, when the ones above run out",
  ]);
  await press(byLabel(page.root, "button", "Move a3 up"));
  expect(page.changes().map((c) => [c.path, c.body])).toEqual([
    ["/accounts/a1", { priority: 2 }],
    ["/accounts/a3", { priority: 1 }],
  ]);
});

test("a fallback's steps follow each other, and a conversation's account goes first", async () => {
  const page = await mount({
    ...SERVED,
    "GET /route?model=claude-x": ok(
      plan({
        chain: [{ model: "claude-x" }, { model: "gpt", provider: "pluxy/codex" }],
        order: [step("a1", { step: 1 }), step("c1", { step: 2, provider: "pluxy/codex", model: "gpt" })],
      }),
    ),
    "GET /route?model=claude-x&session=conv-1": ok(
      plan({
        affinity: true,
        session: "conv-1",
        bound: { id: "a2", account: "acc_a2", model: "claude-x", expires: soon(45) },
        order: [step("a2", { pick: "session" }), step("a1")],
      }),
    ),
  });
  expect(answer(page.root)).toBe("Goes to a1 first, then 1 more account, fallback included.");
  expect(text(picture(page.root), "h3")).toEqual([
    "First: claude-x",
    "When those are out: gpt on ChatGPT (Codex)",
  ]);
  const session = all(page.root, "input").find((n) => attr(n, "placeholder") === "Session ID") as FakeNode;
  session.value = "conv-1";
  await act(async () => {
    session.dispatchEvent(new Event("change"));
  });
  await settle();
  expect(routeCalls(page.calls)).toContain("/route?model=claude-x&session=conv-1");
  expect(rows(page.root)[0]).toEqual(["a2", "Keeps this conversation's cache"]);
  expect(all(page.root, "button").some((b) => attr(b, "aria-label")?.startsWith("Move "))).toBe(false);
});

test("a model whose accounts are all out says who is back first, and one nobody offers says so", async () => {
  const back = soon(20);
  const out = await mount({
    ...SERVED,
    "GET /route?model=claude-x": ok(plan({ left_out: [left("a1", "exhausted", { until: back })] })),
  });
  expect(answer(out.root)).toBe(
    `Every account for this model is out right now. a1 is back first, ${clockText(Date.parse(back), Date.now())}.`,
  );
  await out.unmount();
  const none = await mount({
    ...SERVED,
    "GET /route?model=claude-x": ok(plan({ left_out: [left("a1", "not_offered")] })),
  });
  expect(answer(none.root)).toContain("No account offers claude-x.");
});

test("a virtual model says its router picks, and a route core cannot work out says why", async () => {
  const page = await mount({
    ...SERVED,
    "GET /route?model=claude-x": ok(plan({ virtual: "acme/auto/auto" })),
  });
  expect(answer(page.root)).toBe(
    "acme/auto/auto picks the real model for each request, so there is no fixed order.",
  );
  await page.unmount();
  const broken = await mount({ ...SERVED, "GET /route?model=claude-x": hiccup });
  expect(broken.text()).toContain("Could not work out the order.");
  expect(broken.text()).toContain("core hiccup");
});

test("choosing a strategy saves it, and one a home manages cannot be changed here", async () => {
  const page = await mount(SERVED);
  const choice = (root: FakeNode, value: string) =>
    all(root, "input").find((n) => attr(n, "value") === value || n.value === value) as FakeNode;
  await act(async () => {
    choice(page.root, "fill-first").dispatchEvent(new Event("change"));
  });
  await settle();
  expect(page.changes().map((c) => c.body)).toEqual([{ routing: { strategy: "fill-first" } }]);
  await page.unmount();
  const managed = await mount({ ...SERVED, "GET /settings/schema": ok(managedOnHome("studio")) });
  expect(managed.text()).toContain("Managed on your home studio. Change it there.");
});

test("a failed order refresh identifies the last result and lets me retry it", async () => {
  jest.useFakeTimers();
  let reply = ok(plan({ order: [step("a1")] }));
  const page = await mount({ ...SERVED, "GET /route?model=claude-x": () => reply }, "order", {
    subscribe: (_types, _on, following) => {
      following?.(true);
      return () => {};
    },
  });
  const live = () => all(page.root, "span").some((n) => attr(n, "data-state") === "live");
  expect(live()).toBe(true);
  expect(rows(page.root).map(([id]) => id)).toEqual(["a1"]);
  reply = hiccup;
  await act(async () => {
    jest.advanceTimersByTime(15_000);
  });
  await settle();
  expect(rows(page.root).map(([id]) => id)).toEqual(["a1"]);
  expect(routeCalls(page.calls)).toHaveLength(2);
  expect(picture(page.root).textContent).toContain("Could not refresh. Showing what pluxy said at ");
  expect(picture(page.root).textContent).not.toContain("at ?");
  expect(live()).toBe(false);
  expect(page.text()).toContain("Last updated");
  reply = ok(plan({ order: [step("a2")] }));
  await press(button(page.root, "Try again"));
  await settle();
  expect(rows(page.root).map(([id]) => id)).toEqual(["a2"]);
  expect(page.text()).not.toContain("Could not refresh");
  expect(live()).toBe(true);
});

test("a negative fraction cannot set the rest after a service error", async () => {
  const page = await mountRules();
  const rest = byLabel(page.root, "input", "Rest after an AI service error (seconds)");
  await enter(rest, "-0.5");
  expect(page.changes()).toEqual([]);
  expect(page.text()).toContain("Enter 0 or more seconds, or -1 to skip the wait.");
  await enter(rest, "0.5");
  expect(page.changes().map((c) => c.body)).toEqual([{ routing: { transient_error_cooldown_ms: 500 } }]);
});

for (const status of [200, 409, 412, 502]) {
  test(`a late fallback save (${status}) leaves another editor and its error alone`, async () => {
    const delayed = Promise.withResolvers<Reply<unknown>>();
    const core = chainCore({ m: MINE, n: [{ model: "n" }, { model: "other" }] });
    const page = await mount({ ...core.answersFor("m"), "PUT /chains/m": () => delayed.promise });
    await openEditor(page);
    await saveEditor(page);
    expect(putsTo(page, "m")).toHaveLength(1);
    await press(byLabel(page.root, "button", "Edit the fallback for n"));
    const model = byLabel(page.root, "input", "Model, step 2");
    model.value = "new draft";
    await act(async () => {
      model.dispatchEvent(new Event("input"));
    });
    await press(button(page.root, "+ Add a step"));
    await saveEditor(page);
    expect(editors(page.root)[0]?.textContent).toContain("Each step needs a model.");
    if (status === 412) core.elsewhere({ m: THEIRS });
    delayed.resolve(
      status === 200
        ? ok({ name: "m", steps: MINE })
        : status === 409
          ? { status, error: { code: "conflict", message: "a config.yaml cannot hold fallback chains" } }
          : { ...hiccup, status },
    );
    await settle();
    expect(editors(page.root).length).toBe(1);
    expect(byLabel(page.root, "input", "Model, step 2").value).toBe("new draft");
    expect(editors(page.root)[0]?.textContent).toContain("Each step needs a model.");
    expect(page.text()).not.toContain("cannot hold fallbacks");
  });
}
