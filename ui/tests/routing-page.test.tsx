import { afterEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { type Account, api, type RouteLeftOut, type RoutePlan, type RouteStep } from "../kit/api";
import type { CoreSettings } from "../kit/api/settings";
import { FrameContext, frameFreshness, useFrameSlot } from "../kit/appFrame";
import type { CallOptions, Host, Method, Reply } from "../kit/host";
import { RoutingPage } from "../kit/pages/routing";
import { RoutingRulesPage } from "../kit/pages/routingRulesPage";
import { forgetWindows } from "../kit/parts";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";
import { SETTINGS_SCHEMA } from "./settingsSchema";

afterEach(() => {
  restoreDom();
  forgetWindows();
});

function InFrame(props: { children: ComponentChildren }) {
  const framed = useFrameSlot();
  return (
    <FrameContext.Provider value={framed.slot}>
      <span data-part="freshness">{frameFreshness(framed.frame)}</span>
      {props.children}
    </FrameContext.Provider>
  );
}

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
type Answers = Record<string, Answer | ((call: Call) => Reply<unknown>)>;
const ok = (body: unknown): Reply<unknown> => ({ status: 200, body });
const hiccup: Reply<unknown> = { status: 502, error: { code: "bad_gateway", message: "core hiccup" } };

interface Call {
  method: Method;
  path: string;
  body?: unknown;
  ifMatch?: string;
}

async function mount(answers: Answers = {}, view: "order" | "rules" = "order") {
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
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      {view === "rules" ? <RoutingRulesPage /> : <RoutingPage />}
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
  expect(text(page.root, "h3")).toContain("Claude");
  expect(page.text()).not.toContain("No fallbacks yet");
});

test("with no accounts the order says to add one first, and links to the page that does", async () => {
  const page = await mount({ "GET /accounts": ok({ accounts: [] }) });
  expect(page.text()).toContain("No accounts yet.");
  expect(page.text()).toContain("Add an account first, then choose here which one pluxy uses first.");
  const add = all(page.root, "a").find((a) => a.textContent === "+ Add an account");
  expect(add && attr(add, "href")).toBe("#/add-account");
});

test("when every provider has one account there is nothing to order, and it says so", async () => {
  const page = await mount({
    "GET /accounts": ok({ accounts: [account("a"), account("g", { extension: "pluxy/gemini" })] }),
  });
  expect(page.text()).toContain("Every provider has one account, so there is nothing to order yet.");
  expect(page.text()).not.toContain("One account each");
});

test("providers with one account are named in one line under the order of the others", async () => {
  const page = await mount();
  expect(page.text()).toContain("One account each, so nothing to order: Gemini.");
  expect(text(page.root, "h4")).toEqual(["First"]);
  expect(page.text()).toContain("Priority 0");
});

test("Rules groups the rules in five sections, keeps More closed, and links Subscriptions and API keys to Order & fallbacks", async () => {
  const page = await mountRules();
  expect(text(page.root, "h2")).toEqual([
    "Choosing an account",
    "When an account fails",
    "When every account is out",
    "While an answer is on its way",
    "Replies",
  ]);
  const more = all(page.root, "details").find((d) => text(d, "summary")[0] === "More");
  expect(more).toBeDefined();
  expect(more && attr(more, "open")).toBeUndefined();
  for (const name of [
    "Accounts to try per round",
    "Rest after an AI service error (seconds)",
    "Pause an AI service after this many failures in a row",
    "Tries at one AI service per round",
    "Most tries per request",
  ])
    expect(more?.textContent).toContain(name);
  expect(page.text()).toContain("Read each account's limits again after (minutes)");
  expect(page.text()).toContain("Say in replies how pluxy routed them");
  expect(more?.textContent).not.toContain("Prefixed accounts answer only prefixed names");
  expect(page.text()).toContain("How a group shares requests");
  expect(page.text()).toContain("Keep a conversation on one account");
  expect(page.text()).toContain("Subscriptions and API keys");
  const openOrder = all(page.root, "a").find((a) => a.textContent === "Open Order & fallbacks");
  expect(openOrder && attr(openOrder, "href")).toBe("#/settings/routing");
});

test("Rules rows show JSON or YAML config keys matching the file format", async () => {
  const json = await mountRules();
  expect(json.text()).toContain("routing.strategy");
  expect(json.text()).toContain("routing.session_affinity.enabled");
  expect(json.text()).toContain("routing.disable_cooling");
  expect(json.text()).toContain("routing.request_retry");
  expect(json.text()).toContain("routing.max_wait_ms");
  expect(json.text()).toContain("routing.max_accounts");
  expect(json.text()).toContain("routing.transient_error_cooldown_ms");
  expect(json.text()).toContain("routing.quota_response_mode");

  const yaml = await mountRules({ "GET /config": ok({ format: "yaml", hash: "x", content: "" }) });
  expect(yaml.text()).toContain("routing.session-affinity");
  expect(yaml.text()).toContain("routing.cooldown.disable-cooling");
  expect(yaml.text()).toContain("routing.retry.request-retry");
});

test("the provider pause, tries per AI service and waiting-answer rules show core's values and send theirs", async () => {
  const page = await mountRules();
  const pause = byLabel(page.root, "input", "Pause an AI service after this many failures in a row");
  const tries = byLabel(page.root, "input", "Tries at one AI service per round");
  const keepalive = byLabel(page.root, "input", "Keep a waiting answer open (seconds)");
  expect([pause.value, tries.value, keepalive.value]).toEqual(["5", "3", "15"]);
  for (const key of [
    "routing.pause_provider_after",
    "routing.max_provider_attempts",
    "routing.nonstream_keepalive_ms",
  ])
    expect(page.text()).toContain(key);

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
  const strategyRow = all(page.root, "div").find(
    (d) => attr(d, "data-part") === "setting-row" && d.textContent.includes("How a group shares requests"),
  );
  expect(strategyRow && attr(strategyRow, "data-disabled")).toBeUndefined();
});

test("upstream time limits show defaults when absent and saved values when set", async () => {
  const defaults = await mountRules();
  const header = byLabel(defaults.root, "input", "Wait for an AI service to start answering (seconds)");
  const idle = byLabel(defaults.root, "input", "Longest pause while an answer is coming in (seconds)");
  const total = byLabel(defaults.root, "input", "Longest total time for an answer (seconds)");
  expect([header.value, idle.value, total.value]).toEqual(["60", "300", "600"]);
  for (const key of ["routing.timeouts.header_ms", "routing.timeouts.idle_ms", "routing.timeouts.total_ms"])
    expect(defaults.text()).toContain(key);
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

test("a core on Soonest reset first shows that choice and its sentence", async () => {
  const page = await mountRules({ "GET /settings": ok(settings({ strategy: "soonest-reset" })) });
  expect(page.text()).toContain("Soonest reset first");
  expect(page.text()).toContain("Spends the limit that resets soonest first, so less of it goes unused.");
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
  const box = toggle(page.root, "Keep a conversation on one account");
  await flip(box);
  expect(page.text()).toContain("no such strategy");
  expect(box.checked).toBe(false);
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
    "pluxy could not save this fallback: step 2, other: no account serves it. Pick a model your accounts serve (Settings › Models lists them), or add an account that serves it first.",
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

test("account rows use the shared AccountRow with live limits, plan pill and at most one filled fix", async () => {
  const page = await mount({
    "GET /accounts": ok({
      accounts: [
        account("need-1", { priority: 20, state: "reauth_required" }),
        account("need-2", { priority: 10, state: "reauth_required" }),
        account("paused-1", { priority: 5, disabled: true }),
        account("live-1", {
          priority: 0,
          quota: {
            fetched_at: new Date().toISOString(),
            quota: {
              plan: "Ultra",
              limits: [{ id: "5h", window_seconds: 5 * 3600, used_percent: 42 }],
            },
          },
        }),
      ],
    }),
  });
  const rows = all(page.root, "div").filter((n) => attr(n, "data-part") === "account-row");
  expect(rows).toHaveLength(4);
  expect(page.text()).toContain("Ultra");
  expect(page.text()).toContain("58% left");
  const fixes = all(page.root, "a").filter((n) => n.textContent === "Sign in again");
  expect(fixes.map((n) => attr(n, "data-variant"))).toEqual(["primary", "quiet"]);
  await act(async () => {
    button(page.root, "+ Add a fallback").dispatchEvent(new Event("click"));
  });
  const fixesWithEditor = all(page.root, "a").filter((n) => n.textContent === "Sign in again");
  expect(fixesWithEditor.map((n) => attr(n, "data-variant"))).toEqual(["quiet", "quiet"]);
  await act(async () => {
    button(page.root, "Cancel").dispatchEvent(new Event("click"));
  });
  await act(async () => {
    button(page.root, "Turn on").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(page.changes()).toContainEqual({
    method: "PATCH",
    path: "/accounts/paused-1",
    body: { disabled: false },
  });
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

test("a failed refresh over loaded data keeps the page under the stale notice", async () => {
  let failAccounts = false;
  const page = await mount();
  expect(page.text()).toContain("Claude");
  const callsBefore = page.calls.length;
  restoreDom();
  forgetWindows();
  const base: Record<string, Answer> = {
    "GET /accounts": ok({ accounts: [account("a1"), account("a2")] }),
    "GET /settings": ok(settings()),
    "GET /chains": ok({ chains: [] }),
    "GET /models": ok({ models: [] }),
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
      <RoutingPage />
    </KitContext.Provider>,
  );
  expect(callsBefore).toBeGreaterThan(0);
  expect(live.text()).toContain("a1");
  failAccounts = true;
  await act(async () => {
    button(live.root, "Refresh").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(live.text().match(/Could not refresh\./g)).toHaveLength(1);
  expect(live.text()).toContain("a1");
});

test("a failed refresh keeps the previous freshness stamp in the header instead of saying Updated just now", async () => {
  const realNow = Date.now;
  let clock = Date.UTC(2026, 10, 27, 22, 27, 0);
  Date.now = () => clock;
  try {
    let failAccounts = false;
    let failAll = false;
    const base: Record<string, Answer> = {
      "GET /accounts": ok({ accounts: [account("a1"), account("a2")] }),
      "GET /settings": ok(settings()),
      "GET /chains": ok({ chains: [] }),
      "GET /models": ok({ models: [] }),
      "GET /config": ok({ format: "json", hash: "x", content: "{}" }),
      "GET /status": ok({ extensions: [{ id: "pluxy/claude" }] }),
    };
    const host = {
      call: async (method: Method, path: string): Promise<Reply<unknown>> => {
        if (method === "GET" && failAll) return hiccup;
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
        <InFrame>
          <RoutingPage />
        </InFrame>
      </KitContext.Provider>,
    );
    const fresh = () =>
      all(live.root, "span").find((n) => attr(n, "data-part") === "freshness")?.childNodes[0] as
        | FakeNode
        | undefined;
    expect(fresh()?.textContent).toBe("Updated just now");
    const initialTitle = fresh() ? attr(fresh() as FakeNode, "title") : undefined;

    clock += 5 * 60_000;
    failAccounts = true;
    await act(async () => {
      button(live.root, "Refresh").dispatchEvent(new Event("click"));
    });
    await settle();
    expect(fresh()?.textContent).not.toBe("Updated just now");
    expect(fresh()?.textContent).toBe("Updated 5m ago");
    expect(fresh() && attr(fresh() as FakeNode, "title")).toBe(initialTitle);

    clock += 2 * 60_000;
    failAll = true;
    await act(async () => {
      button(live.root, "Refresh").dispatchEvent(new Event("click"));
    });
    await settle();
    expect(fresh()?.textContent).toBe("Updated 7m ago");
    expect(fresh() && attr(fresh() as FakeNode, "title")).toBe(initialTitle);

    failAccounts = false;
    failAll = false;
    await act(async () => {
      button(live.root, "Refresh").dispatchEvent(new Event("click"));
    });
    await settle();
    expect(fresh()?.textContent).toBe("Updated just now");
  } finally {
    Date.now = realNow;
  }
});

test("one failed refresh across every read shows one stale notice, keeps an empty fallback list, and Try again reloads everything including limits", async () => {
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
    "GET /models": ok({ models: [] }),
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
      <RoutingPage />
    </KitContext.Provider>,
  );
  expect(live.text()).toContain("a1");
  expect(live.text()).toContain("claude-opus-4-7");

  failRefresh = true;
  await act(async () => {
    button(live.root, "Refresh").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(live.text().match(/Could not refresh\./g)).toHaveLength(1);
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
  expect(live.text()).not.toContain("Could not refresh.");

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
  expect(live.text().match(/Could not refresh\./g)).toHaveLength(1);
  expect(live.text()).toContain("No fallbacks yet.");
  expect(live.text()).not.toContain("Could not read the fallbacks.");
});

test("unchecked accounts are not counted as serving in the provider header when status failed", async () => {
  const page = await mount({
    "GET /accounts": ok({ accounts: [account("a1"), account("a2")] }),
    "GET /status": hiccup,
  });
  expect(page.text()).toContain("2 accounts · 0 serving");
  expect(page.text()).not.toContain("2 serving");
  expect(page.text()).toContain("Not checked");
});

test("settings-file note collapses to one header link when every account in a provider is from config, and stays per-row on mixed providers", async () => {
  const page = await mount({
    "GET /accounts": ok({
      accounts: [
        account("c1", { extension: "pluxy/claude", source: "config", priority: 10 }),
        account("c2", { extension: "pluxy/claude", source: "config", priority: 0 }),
        account("g1", { extension: "pluxy/gemini", source: "config", priority: 10 }),
        account("g2", { extension: "pluxy/gemini", source: "login", priority: 0 }),
      ],
    }),
  });
  const claude = all(page.root, "section").find((n) => attr(n, "data-extension") === "pluxy/claude");
  const gemini = all(page.root, "section").find((n) => attr(n, "data-extension") === "pluxy/gemini");
  if (!claude || !gemini) throw new Error("missing provider sections");

  const claudeLinks = all(claude, "a").filter((a) => a.textContent === "In the settings file");
  expect(claudeLinks).toHaveLength(1);
  expect(attr(claudeLinks[0] as FakeNode, "href")).toBe("#/settings/config-file");

  const geminiLinks = all(gemini, "a").filter((a) => a.textContent === "In the settings file");
  expect(geminiLinks).toHaveLength(1);
  expect(attr(geminiLinks[0] as FakeNode, "href")).toBe("#/settings/config-file?account=g1");
});

test("saving a rule shows a Saved tick beside it", async () => {
  const page = await mountRules();
  const box = toggle(page.root, "Keep a conversation on one account");
  await flip(box);
  expect(page.text()).toContain("Saved");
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

const preview = (root: FakeNode) => {
  const found = all(root, "div").find((n) => attr(n, "data-part") === "route-preview");
  if (!found) throw new Error("no preview");
  return found;
};
const answer = (root: FakeNode) =>
  all(preview(root), "p").find((n) => attr(n, "class") === "route-answer")?.textContent;
const stepNames = (root: FakeNode) =>
  all(preview(root), "li")
    .filter((n) => attr(n, "data-part") === "route-step")
    .map((n) => attr(n, "data-account"));

async function ask(page: { root: FakeNode }, model: string, event: "input" | "change" = "change") {
  const input = all(preview(page.root), "input")[0];
  if (!input) throw new Error("no model field");
  input.value = model;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
    if (event === "change") input.dispatchEvent(new Event("change"));
  });
  await settle();
}

async function pickAccount(page: { root: FakeNode }, name: string) {
  await choose(page.root, "Account", name);
  await settle();
}

const routeCalls = (calls: Call[]) => calls.filter((c) => c.path.startsWith("/route")).map((c) => c.path);

test("the preview asks core nothing until a model is chosen, and a typed part of a name is not asked", async () => {
  const page = await mount({
    "GET /models": ok({
      models: [{ id: "claude-x", upstream: "claude-x", extension: "pluxy/claude", accounts: [] }],
    }),
  });
  expect(preview(page.root).textContent).toContain("Model");
  expect(routeCalls(page.calls)).toEqual([]);
  await ask(page, "clau", "input");
  expect(routeCalls(page.calls)).toEqual([]);
  await ask(page, "claude-x", "input");
  expect(routeCalls(page.calls)).toEqual(["/route?model=claude-x"]);
});

test("the answer names the first account and how many follow, then the order with why each is there", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        order: [
          step("a1", { pick: "round-robin", priority: 10 }),
          step("a2", { pick: "round-robin", priority: 10 }),
          step("g1", {
            pick: "backup",
            provider: "pluxy/gemini",
            model: "gemini-x",
            via: { alias: "claude-x" },
          }),
        ],
      }),
    ),
  });
  await ask(page, "claude-x");
  expect(answer(page.root)).toBe("A request for claude-x goes to a1 first, then 2 more accounts.");
  expect(stepNames(page.root)).toEqual(["a1", "a2", "g1"]);
  const text = preview(page.root).textContent;
  expect(text.match(/Takes turns with 1 other/g)).toHaveLength(2);
  expect(text).toContain("Backup, group 2: used when every account above is out");
  expect(text).toContain("sent as gemini-x, an alias");
  const link = all(preview(page.root), "a").find((a) => a.textContent === "a1");
  expect(link && attr(link, "href")).toBe("#/accounts/a1");
});

test("the last free one of a group reads as its group's turn, and each backup group has its number", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        strategy: "round-robin",
        order: [
          step("a1", { pick: "round-robin", priority: 10 }),
          step("a2", { pick: "only-free", priority: 10 }),
          step("b1", { pick: "backup", priority: 5 }),
          step("c1", { pick: "backup", priority: 0 }),
        ],
      }),
    ),
  });
  await ask(page, "claude-x");
  const text = preview(page.root).textContent;
  expect(text.match(/Takes turns with 1 other/g)).toHaveLength(2);
  expect(text).not.toContain("Last free one");
  expect(text).toContain("Backup, group 2: used when");
  expect(text).toContain("Backup, group 3: used when");
});

test("a pinned request leaves out the note on conversations under way", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(plan({ affinity: true, order: [step("a1", { pick: "pinned" })] })),
    "GET /route?model=claude-x&account=a1": ok(
      plan({ affinity: true, account: "a1", order: [step("a1", { pick: "pinned" })] }),
    ),
  });
  await ask(page, "claude-x");
  expect(preview(page.root).textContent).toContain("A conversation already under way");
  await pickAccount(page, "a1");
  expect(routeCalls(page.calls)).toContain("/route?model=claude-x&account=a1");
  expect(preview(page.root).textContent).not.toContain("A conversation already under way");
});

test("each pick has its own words", async () => {
  const words: [string, string][] = [
    ["first", "First choice"],
    ["only", "The only account for this model"],
    ["only-free", "Last free one in its group"],
    ["pinned", "Named by the request"],
    ["fill-first", "Shares its group with 0 others: each is used until it runs out"],
    ["soonest-reset", "Shares its group with 0 others: the soonest reset goes first"],
    ["acme-pick", "Shares its group with 0 others"],
  ];
  for (const [pick, said] of words) {
    const page = await mount({ "GET /route?model=claude-x": ok(plan({ order: [step("a1", { pick })] })) });
    await ask(page, "claude-x");
    expect(preview(page.root).textContent).toContain(said);
    await page.unmount();
  }
});

test("left-out accounts are grouped by reason under plain headings, with each one's detail and when it comes back", async () => {
  const soon = new Date(Date.now() + 100 * 60_000).toISOString();
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        order: [step("a1")],
        left_out: [
          left("n1", "not_offered", { provider: "pluxy/gemini" }),
          left("a2", "cooling", { until: soon, why: "rate limited on claude-x" }),
          left("x1", "excluded", { rule: "claude-*" }),
          left("x2", "alias", { rule: "claude-big" }),
          left("x3", "prefix", { rule: "team" }),
          left("x4", "other_pool", {
            rule: "pluxy/claude oauth",
            why: "this model goes to pluxy/claude subscription accounts",
          }),
          left("x5", "exhausted", { until: soon }),
          left("x6", "disabled"),
          left("h1", "waiting_for_home"),
          left("n2", "not_offered", { provider: "pluxy/codex" }),
        ],
      }),
    ),
  });
  await ask(page, "claude-x");
  const groups = all(preview(page.root), "details").map((d) => attr(d, "data-reason"));
  expect(groups).toEqual([
    "cooling",
    "exhausted",
    "waiting_for_home",
    "disabled",
    "excluded",
    "alias",
    "prefix",
    "other_pool",
    "not_offered",
  ]);
  const text = preview(page.root).textContent;
  for (const said of [
    "Cooling down",
    "rate limited on claude-x",
    "back in 1h 40m",
    "Limit used up",
    "Waiting for home",
    "Turned off",
    "Left out by a model filter",
    "its excluded models match claude-*",
    "Renamed by an alias",
    "it serves this model as claude-big",
    "Only with a prefix",
    "ask for team/claude-x to reach it",
    "A different kind of account",
    "Claude subscriptions serve this model",
    "pluxy never mixes subscriptions and API keys",
    "2 accounts don't offer this model",
  ])
    expect(text).toContain(said);
});

test("accounts that don't offer the model fold into one closed line, and short groups start open", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        order: [step("a1")],
        left_out: [
          left("n1", "not_offered"),
          left("c1", "cooling"),
          ...["b1", "b2", "b3", "b4"].map((id) => left(id, "needs_login")),
        ],
      }),
    ),
  });
  await ask(page, "claude-x");
  const open = (reason: string) =>
    attr(
      all(preview(page.root), "details").find((d) => attr(d, "data-reason") === reason) as FakeNode,
      "open",
    );
  expect(open("not_offered")).toBeUndefined();
  expect(open("cooling")).toBeDefined();
  expect(open("needs_login")).toBeUndefined();
});

test("a fallback chain groups the order by step and counts the steps in the answer", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        chain: [{ model: "claude-x" }, { model: "gpt-x", provider: "pluxy/codex" }],
        order: [
          step("a1", { step: 1, pick: "only" }),
          step("c1", { step: 2, pick: "only", provider: "pluxy/codex", model: "gpt-x" }),
        ],
      }),
    ),
  });
  await ask(page, "claude-x");
  expect(answer(page.root)).toBe(
    "A request for claude-x goes to a1 first, then 1 more account, across 2 fallback steps.",
  );
  expect(text(preview(page.root), "h4").slice(0, 2)).toEqual([
    "Step 1: claude-x",
    "Step 2: gpt-x on ChatGPT (Codex)",
  ]);
  expect(preview(page.root).textContent).toContain("The only account for this step");
});

test("a step that names a kind says so in its heading, and an account it leaves out says why", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        chain: [
          { model: "claude-x", kind: "oauth" },
          { model: "claude-x", provider: "pluxy/claude", kind: "api_key" },
          { model: "gemini-x", provider: "pluxy/gemini", kind: "service_account" },
        ],
        order: [
          step("a1", { step: 1, pick: "only" }),
          step("k1", { step: 2, pick: "only" }),
          step("g1", { step: 3, pick: "only", provider: "pluxy/gemini", model: "gemini-x" }),
        ],
        left_out: [left("k2", "not_in_step", { step: 1, rule: "1" })],
      }),
    ),
  });
  await ask(page, "claude-x");
  expect(text(preview(page.root), "h4").slice(0, 3)).toEqual([
    "Step 1: claude-x (subscriptions)",
    "Step 2: claude-x on Claude (API keys)",
    "Step 3: gemini-x on Gemini (service_account)",
  ]);
  expect(preview(page.root).textContent).toContain(
    "this step names other accounts, another provider, or another kind of access",
  );
});

test("a cut on tries marks where a request stops, and the answer counts only the tries", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        tries_at_most: 2,
        order: [step("a1"), step("a2", { pick: "backup" }), step("a3", { pick: "backup" })],
      }),
    ),
  });
  await ask(page, "claude-x");
  expect(answer(page.root)).toBe("A request for claude-x goes to a1 first, then 1 more account.");
  const rows = all(preview(page.root), "li").filter((n) =>
    ["route-step", "route-stop"].includes(attr(n, "data-part") ?? ""),
  );
  expect(rows.map((n) => attr(n, "data-account") ?? "stop")).toEqual(["a1", "a2", "stop", "a3"]);
  expect(preview(page.root).textContent).toContain("A request stops here: it tries at most 2 accounts.");

  const one = await mount({
    "GET /route?model=claude-x": ok(plan({ tries_at_most: 1, order: [step("a1"), step("a2")] })),
  });
  await ask(one, "claude-x");
  expect(answer(one.root)).toBe("A request for claude-x goes only to a1: it tries at most 1 account.");
});

test("choosing one account asks core with the pin, and an account the pin leaves out says so", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(plan({ order: [step("a1"), step("a2", { pick: "backup" })] })),
    "GET /route?model=claude-x&account=a2": ok(
      plan({
        account: "a2",
        left_out: [left("a2", "cooling"), left("a1", "not_pinned", { rule: "a2" })],
      }),
    ),
  });
  await ask(page, "claude-x");
  await pickAccount(page, "a2");
  expect(routeCalls(page.calls)).toContain("/route?model=claude-x&account=a2");
  expect(answer(page.root)).toBe("a2 can't take a request for claude-x right now. Why is below.");
  expect(preview(page.root).textContent).toContain("Not the account you picked");
});

test("when every account is out the answer says when the first comes back", async () => {
  const soon = new Date(Date.now() + 30 * 60_000).toISOString();
  const later = new Date(Date.now() + 90 * 60_000).toISOString();
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({ left_out: [left("a1", "exhausted", { until: later }), left("a2", "cooling", { until: soon })] }),
    ),
  });
  await ask(page, "claude-x");
  expect(answer(page.root)).toBe(
    "Every account for claude-x is out right now. The first back is a2, in 30m.",
  );
});

test("when no account offers the model the answer says so and points at the models list", async () => {
  const page = await mount({
    "GET /route?model=claude-y": ok(
      plan({
        model: "claude-y",
        left_out: [left("a1", "not_offered"), left("a2", "excluded", { rule: "claude-*" })],
      }),
    ),
  });
  await ask(page, "claude-y");
  expect(answer(page.root)).toBe("No account offers claude-y. 1 account could, but a setting leaves it out.");
  const models = all(preview(page.root), "a").find((a) => a.textContent === "Models");
  expect(models && attr(models, "href")).toBe("#/settings/models");
});

test("an account on trial or behind a crashed provider program carries a warning", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        order: [
          step("a1", { check: true }),
          step("a2", { pick: "backup", extension: { state: "crashed", why: "exit 2" } }),
        ],
      }),
    ),
  });
  await ask(page, "claude-x");
  const text = preview(page.root).textContent;
  expect(text).toContain("On trial");
  expect(text).toContain("the next request tries it once");
  expect(text).toContain("Claude: Crashed");
  expect(text).toContain("A request here fails at once and moves on.");
});

test("a package strategy, session affinity and providers that are off each get one quiet line", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        decided_by: "acme/pacer",
        affinity: true,
        order: [step("a1")],
        providers_off: [
          { provider: "pluxy/codex", state: "turned_off", accounts: ["c1", "c2"] },
          { provider: "acme/kimi", state: "not_installed", accounts: ["k1"] },
        ],
      }),
    ),
  });
  await ask(page, "claude-x");
  const text = preview(page.root).textContent;
  expect(text).toContain("acme/pacer picks among the first group when a request arrives.");
  expect(text).toContain("A conversation already under way stays on its account");
  expect(text).toContain("ChatGPT (Codex) is turned off, so its 2 accounts aren't counted.");
  expect(text).toContain("Kimi Code isn't installed, so its account isn't counted.");
  const open = all(preview(page.root), "a").find((a) => a.textContent === "Open ChatGPT (Codex)");
  expect(open && attr(open, "href")).toBe("#/extensions/pluxy/codex");
});

test("a virtual model says its router picks per request, with no order", async () => {
  const page = await mount({
    "GET /route?model=acme%2Fauto": ok(plan({ model: "acme/auto", virtual: "acme/router" })),
  });
  await ask(page, "acme/auto");
  expect(answer(page.root)).toBe(
    "acme/auto is a virtual model: acme/router picks the real model for each request, so there is no fixed order.",
  );
  expect(stepNames(page.root)).toEqual([]);
});

test("a route core cannot work out says so with its message and Try again", async () => {
  const page = await mount({ "GET /route?model=claude-x": hiccup });
  await ask(page, "claude-x");
  expect(preview(page.root).textContent).toContain("Could not work out the route.");
  expect(preview(page.root).textContent).toContain("core hiccup");
});

test("the page's Refresh reads the route again, even within the same millisecond", async () => {
  const realNow = Date.now;
  const clock = Date.UTC(2026, 11, 17, 0, 0, 0);
  Date.now = () => clock;
  try {
    const page = await mount({ "GET /route?model=claude-x": ok(plan({ order: [step("a1")] })) });
    await ask(page, "claude-x");
    const before = routeCalls(page.calls).length;
    await act(async () => {
      button(page.root, "Refresh").dispatchEvent(new Event("click"));
    });
    await settle();
    expect(routeCalls(page.calls).length).toBeGreaterThan(before);
  } finally {
    Date.now = realNow;
  }
});

async function askSession(page: { root: FakeNode }, session: string) {
  const input = all(preview(page.root), "input")[1];
  if (!input) throw new Error("no conversation field");
  input.value = session;
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
  await settle();
}

test("a conversation's account is named and put first, and one with no account says it follows the order", async () => {
  const expires = new Date(Date.now() + 45 * 60_000).toISOString();
  const page = await mount({
    "GET /route?model=claude-x": ok(plan({ affinity: true, order: [step("a2"), step("a1")] })),
    "GET /route?model=claude-x&session=conv-1": ok(
      plan({
        affinity: true,
        session: "conv-1",
        bound: { id: "a1", account: "acc_a1", model: "claude-x-0", expires },
        order: [step("a1", { pick: "session" }), step("a2")],
      }),
    ),
    "GET /route?model=claude-x&session=conv-2": ok(
      plan({ affinity: true, session: "conv-2", order: [step("a2"), step("a1")] }),
    ),
  });
  await ask(page, "claude-x");
  await askSession(page, "conv-1");
  expect(routeCalls(page.calls)).toContain("/route?model=claude-x&session=conv-1");
  expect(stepNames(page.root)).toEqual(["a1", "a2"]);
  const text = preview(page.root).textContent;
  expect(text).toContain(
    "Conversation conv-1 is on a1 (claude-x-0) until in 45m, so its next request tries that account first.",
  );
  expect(text).toContain("This conversation's account");
  expect(text).not.toContain("A conversation already under way");
  await askSession(page, "conv-2");
  expect(preview(page.root).textContent).toContain(
    "Conversation conv-2 has no account of its own for claude-x. Only its own is looked up here",
  );
});

test("an order a package strategy gave when asked names it on each row it placed", async () => {
  const page = await mount({
    "GET /route?model=claude-x": ok(
      plan({
        decided_by: "acme/pace/weekly",
        order: [step("a2", { pick: "acme/pace/weekly" }), step("a1", { pick: "only-free" })],
      }),
    ),
  });
  await ask(page, "claude-x");
  const text = preview(page.root).textContent;
  expect(text).toContain("acme/pace/weekly put the first group in this order when asked just now.");
  expect(text).not.toContain("This is the order it falls back to.");
  expect(text).toContain("Ordered by acme/pace/weekly");
  expect(stepNames(page.root)).toEqual(["a2", "a1"]);
});

test("a virtual model that answered shows the models it would try as steps, and its fallback when it gave none", async () => {
  const chained = plan({
    model: "auto",
    virtual: "acme/auto/auto",
    chain: [{ model: "fast-m" }, { model: "strong-m" }],
    order: [
      step("f1", { step: 1, pick: "only", model: "fast-m" }),
      step("s1", { step: 2, pick: "only", model: "strong-m" }),
    ],
  });
  const page = await mount({ "GET /route?model=auto": ok(chained) });
  await ask(page, "auto");
  expect(answer(page.root)).toBe(
    "A request for auto goes to f1 first, then 1 more account, across 2 fallback steps.",
  );
  expect(preview(page.root).textContent).toContain(
    "auto is a virtual model: asked just now, acme/auto/auto would try these models in turn.",
  );
  expect(text(preview(page.root), "h4").slice(0, 2)).toEqual(["Step 1: fast-m", "Step 2: strong-m"]);
  await page.unmount();

  const fell = await mount({
    "GET /route?model=auto": ok({
      ...chained,
      fallback: true,
      chain: [{ model: "fast-m" }],
      order: [step("f1", { step: 1, pick: "only", model: "fast-m" })],
    }),
  });
  await ask(fell, "auto");
  expect(preview(fell.root).textContent).toContain(
    "auto is a virtual model: acme/auto/auto gave no model an account serves, or could not be asked just now, so a request goes to its fallback model.",
  );
});

test("a virtual model core could not ask still names the conversation's account, with session affinity on", async () => {
  const expires = new Date(Date.now() + 45 * 60_000).toISOString();
  const page = await mount({
    "GET /route?model=auto": ok(plan({ model: "auto", virtual: "acme/auto/auto", affinity: true })),
    "GET /route?model=auto&session=conv-3": ok(
      plan({
        model: "auto",
        virtual: "acme/auto/auto",
        affinity: true,
        session: "conv-3",
        bound: { id: "s1", account: "acc_s1", model: "strong-m", expires },
      }),
    ),
  });
  await ask(page, "auto");
  await askSession(page, "conv-3");
  const text = preview(page.root).textContent;
  expect(answer(page.root)).toBe(
    "auto is a virtual model: acme/auto/auto picks the real model for each request, so there is no fixed order.",
  );
  expect(text).toContain("Conversation conv-3 is on s1 (strong-m) until in 45m.");
  expect(text).not.toContain("is off");
  expect(text).not.toContain("can't take a request");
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

test("on a device its home manages, every rule is shown turned off, naming the home", async () => {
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
  for (const name of [
    "How a group shares requests",
    "Keep a conversation on one account",
    "Most tries per request",
  ])
    expect(rows.some((r) => r.textContent.includes(name))).toBe(true);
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
