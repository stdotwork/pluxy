import { afterEach, beforeEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import type { CoreSettings } from "../kit/api/settings";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { AccessPage } from "../kit/pages/access";
import { ConfigPage, configAccount } from "../kit/pages/config";
import { LoggingPage } from "../kit/pages/logging";
import { NetworkPage } from "../kit/pages/network";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, openInfo, restoreDom, settle } from "./fakeDom";
import { SETTINGS_SCHEMA } from "./settingsSchema";

const unmounts: (() => Promise<void>)[] = [];
beforeEach(() => {
  Object.defineProperty(globalThis, "location", {
    configurable: true,
    writable: true,
    value: { hash: "#/settings/config-file", href: "http://panel/#/settings/config-file" },
  });
  Object.defineProperty(globalThis, "history", {
    configurable: true,
    writable: true,
    value: {
      replaceState: (_: unknown, __: string, url: string) => {
        location.hash = url;
      },
    },
  });
});
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
  Reflect.deleteProperty(globalThis, "history");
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
  proxy_url: "socks5://redacted@proxy.example:1080",
  trusted_proxies: [],
  cors: { allowed_origins: [] },
  tools: { env: {} },
  extensions: {},
  management_allow_remote: false,
  listen: "127.0.0.1:8317",
  tls: { enable: false, cert: "", key: "" },
  from_this_computer: true,
};
const FILE = '{\n  "management_key": "<hidden>",\n  "logs": {}\n}\n';
const DOC: Reply<unknown> = { status: 200, body: { format: "json", hash: "h1", content: FILE } };
const STATUS: Reply<unknown> = {
  status: 200,
  body: {
    safe_mode: false,
    desired: { revision: 3, at: "2026-11-27T00:00:00Z" },
    active: { revision: 3, at: "2026-11-27T00:00:00Z" },
    extensions: [],
    version: "dev",
    commit: "unknown",
    built: "unknown",
  },
};
const CLIENT_KEYS: Reply<unknown> = {
  status: 200,
  body: {
    keys: [
      { id: "k1", label: "Claude Code", preview: "sk-1", created_at: "2026-11-27T00:00:00Z" },
      { id: "k2", label: "Codex", preview: "sk-2", created_at: "2026-11-27T00:00:00Z" },
    ],
  },
};

interface Call {
  method: Method;
  path: string;
  body?: unknown;
  ifMatch?: string;
}

function world(
  answer: (call: Call) => Reply<unknown> | Promise<Reply<unknown>> | undefined = () => undefined,
  features: Feature[] = ["rotateManagementKey"],
  privacy = false,
  reach: { settings?: Partial<CoreSettings>; address?: string } = {},
) {
  const calls: Call[] = [];
  const themeRefreshes = { n: 0 };
  const current = () => structuredClone({ ...SETTINGS, ...reach.settings });
  const host = {
    address: reach.address,
    call: async (
      method: Method,
      path: string,
      body?: unknown,
      options?: { ifMatch?: string },
    ): Promise<Reply<unknown>> => {
      const call: Call = { method, path, body };
      if (options?.ifMatch) call.ifMatch = options.ifMatch;
      calls.push(call);
      const own = await answer(call);
      if (own) return own;
      if (method === "GET" && path === "/settings/schema") return { status: 200, body: SETTINGS_SCHEMA };
      if (method === "GET" && path === "/settings") return { status: 200, body: current() };
      if (method === "PATCH" && path === "/settings") return { status: 200, body: current() };
      if (method === "GET" && path === "/config") return DOC;
      if (method === "GET" && path === "/status") return STATUS;
      if (method === "GET" && path === "/client-keys") return CLIENT_KEYS;
      return { status: 404, error: { code: "not_found", message: "no such call" } };
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(features),
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: {
      resolved: { layout: { tabs: "top" } },
      subscribe: () => () => {},
      refresh: async () => {
        themeRefreshes.n++;
      },
    },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const mount = async (ui: ComponentChildren) => {
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={privacyMasks(privacy)}>{ui}</PrivacyContext.Provider>
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  return {
    calls,
    themeRefreshes,
    config: () => mount(<ConfigPage />),
    network: () => mount(<NetworkPage />),
    access: () => mount(<AccessPage />),
    logging: () => mount(<LoggingPage />),
  };
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const withPart = (root: FakeNode, part: string) =>
  descend(root).filter((n) => attribute(n, "data-part") === part);
const withClass = (root: FakeNode, name: string) =>
  descend(root).filter((n) => (attribute(n, "class") ?? "").split(" ").includes(name));
const rows = (root: FakeNode) => withPart(root, "setting-row");
const rowNames = (root: FakeNode) => rows(root).map((r) => withClass(r, "setting-name")[0]?.textContent);
const row = (root: FakeNode, name: string) => {
  const found = rows(root).find((r) => withClass(r, "setting-name")[0]?.textContent === name);
  if (!found) throw new Error(`no row ${name} in ${rowNames(root).join(", ")}`);
  return found;
};
const buttonIn = (root: FakeNode, label: string) => {
  const found = all(root, "button").find((b) => b.textContent === label);
  if (!found) throw new Error(`no button ${label} in ${root.textContent.slice(0, 300)}`);
  return found;
};
const hasButton = (root: FakeNode, label: string) => all(root, "button").some((b) => b.textContent === label);
const tabs = (root: FakeNode) =>
  all(root, "button")
    .filter((b) => attribute(b, "role") === "tab")
    .map((b) => b.textContent);
const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
const toggle = async (input: FakeNode, on: boolean) => {
  input.checked = on;
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
};
const type = async (input: FakeNode, value: string) => {
  input.value = value;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
};
const blur = async (input: FakeNode) => {
  await act(async () => {
    input.dispatchEvent(new Event("blur"));
  });
  await settle();
};
const enter = async (input: FakeNode) => {
  await act(async () => {
    input.dispatchEvent(Object.assign(new Event("keydown"), { key: "Enter" }));
  });
  await settle();
};
function held() {
  let answer: (r: Reply<unknown>) => void = () => {};
  const reply = new Promise<Reply<unknown>>((resolve) => {
    answer = resolve;
  });
  return { reply, answer };
}

const patchesIn = (calls: Call[]) => calls.filter((c) => c.method === "PATCH").map((c) => c.body);
const FROM_ELSEWHERE = { from_this_computer: false, management_allow_remote: true };
const dialog = (root: FakeNode) => withPart(root, "dialog")[0];
const remoteSwitch = (root: FakeNode) =>
  all(row(root, "Let other computers manage pluxy"), "input")[0] as FakeNode;
const openSwitch = (root: FakeNode) => all(row(root, "Open to other computers"), "input")[0] as FakeNode;
const listenField = (root: FakeNode) => all(row(root, "Address and port"), "input")[0] as FakeNode;

test("Config file has no tabs and opens the settings file editor directly", async () => {
  const { root } = await world().config();
  expect(tabs(root)).toEqual([]);
  expect(all(root, "textarea")).toHaveLength(1);
});

test("configAccount reads the account query parameter", () => {
  expect(configAccount("?account=alpha-1")).toBe("alpha-1");
  expect(configAccount("?account=a%20b%2Fc")).toBe("a b/c");
  expect(configAccount("?account=%E0%A4%A")).toBe("%E0%A4%A");
  expect(configAccount("?account=")).toBeUndefined();
  expect(configAccount("")).toBeUndefined();
});

test("each Settings page shows its own rows and each setting's place in the file", async () => {
  const net = await world().network();
  expect(withClass(net.root, "setting-key")).toHaveLength(0);
  await openInfo(net.root);
  expect(rowNames(net.root)).toEqual([
    "Open to other computers",
    "Address and port",
    "Use HTTPS",
    "Certificate file",
    "Key file",
    "Outbound proxy",
    "Trusted proxies",
    "Web pages that may call pluxy",
  ]);
  expect(withClass(row(net.root, "Web pages that may call pluxy"), "setting-key")[0]?.textContent).toBe(
    "cors.allowed_origins",
  );
  expect(withClass(row(net.root, "Address and port"), "setting-key")[0]?.textContent).toBe("listen");
  expect(withClass(row(net.root, "Outbound proxy"), "setting-key")[0]?.textContent).toBe("proxy_url");

  const acc = await world().access();
  await openInfo(acc.root);
  expect(rowNames(acc.root)).toEqual([
    "Keys for coding tools",
    "Let other computers manage pluxy",
    "Management key",
  ]);
  expect(withClass(row(acc.root, "Let other computers manage pluxy"), "setting-key")[0]?.textContent).toBe(
    "management_allow_remote",
  );
  expect(withClass(row(acc.root, "Management key"), "setting-key")[0]?.textContent).toBe("management_key");
  expect(row(acc.root, "Keys for coding tools").textContent).toContain(
    "2 keys. Each coding tool you connect gets its own key, made and removed in Tools.",
  );
  expect(all(acc.root, "a").map((a) => [a.textContent, attribute(a, "href")])).toContainEqual([
    "Open Tools",
    "#/tools",
  ]);

  const log = await world().logging();
  await openInfo(log.root);
  expect(rowNames(log.root)).toEqual([
    "Keep a record of requests",
    "Keep history for (days)",
    "Recent requests kept in memory",
    "Keep recent requests for (hours)",
    "Write pluxy's log to a file",
    "Largest log size (MB)",
    "Read the log",
    "Log every request",
    "Failed requests to keep",
  ]);
  expect(withClass(row(log.root, "Log every request"), "setting-key")[0]?.textContent).toBe(
    "logs.request_log",
  );
  expect(row(log.root, "Log every request").textContent).toContain(
    "the Failed requests tab under Log lists none",
  );
  expect(row(log.root, "Keep a record of requests").textContent).toContain(
    "Home, Usage and Requests are built from this record. Off: they stop counting new requests.",
  );
  expect(all(log.root, "a").map((a) => [a.textContent, attribute(a, "href")])).toContainEqual([
    "Open the log",
    "#/settings/logging/log",
  ]);
});

test("a device's Keys & access counts only its own keys and lists none of its home's", async () => {
  const acc = await world((c) =>
    c.path === "/client-keys"
      ? {
          status: 200,
          body: {
            keys: [
              { id: "k1", masked: "sk******11", label: "Claude" },
              { id: "h1", masked: "sk******99", label: "Home tools", source: "home" },
              { id: "h2", masked: "sk******88", source: "home" },
            ],
          },
        }
      : undefined,
  ).access();
  await openInfo(acc.root, "About Keys for coding tools");
  expect(rowNames(acc.root)).toEqual([
    "Keys for coding tools",
    "Let other computers manage pluxy",
    "Management key",
  ]);
  expect(row(acc.root, "Keys for coding tools").textContent).toContain("1 key.");
  for (const shown of ["Home tools", "sk******99", "sk******88", "sk******11"])
    expect(acc.root.textContent).not.toContain(shown);
});

test("Keys for coding tools uses singular for 1 key and falls back when keys cannot be read", async () => {
  const one = await world((c) =>
    c.path === "/client-keys"
      ? {
          status: 200,
          body: {
            keys: [{ id: "k1", label: "Claude", preview: "sk-1", created_at: "2026-11-27T00:00:00Z" }],
          },
        }
      : undefined,
  ).access();
  await openInfo(one.root, "About Keys for coding tools");
  expect(row(one.root, "Keys for coding tools").textContent).toContain(
    "1 key. Each coding tool you connect gets its own key, made and removed in Tools.",
  );

  const failed = await world((c) => (c.path === "/client-keys" ? { status: 500 } : undefined)).access();
  await openInfo(failed.root, "About Keys for coding tools");
  const desc = row(failed.root, "Keys for coding tools").textContent;
  expect(desc).toContain("Each coding tool you connect gets its own key, made and removed in Tools.");
  expect(desc).not.toContain("0 keys.");
});

test("a row change sends one PATCH with only that field, says Saving… and then shows what core holds", async () => {
  const patch = held();
  const w = world((c) => (c.method === "PATCH" ? patch.reply : undefined));
  const { root } = await w.logging();
  const before = w.calls.length;
  const input = all(row(root, "Log every request"), "input")[0] as FakeNode;
  await toggle(input, true);
  await settle();
  const patches = w.calls.slice(before).filter((c) => c.method === "PATCH");
  expect(patches).toEqual([{ method: "PATCH", path: "/settings", body: { logs: { request_log: true } } }]);
  expect(row(root, "Log every request").textContent).toContain("Saving…");
  const saved = structuredClone(SETTINGS);
  saved.logs.request_log = true;
  patch.answer({ status: 200, body: saved });
  await settle();
  expect(row(root, "Log every request").textContent).not.toContain("Saving…");
  expect(row(root, "Log every request").textContent).toContain("Saved");
  expect((all(row(root, "Log every request"), "input")[0] as FakeNode).checked).toBe(true);
  expect(w.calls.slice(before).filter((c) => c.path === "/config")).toHaveLength(1);
});

test("a refused PATCH puts the row back with core's reason", async () => {
  const w = world((c) =>
    c.method === "PATCH"
      ? { status: 400, error: { code: "invalid_request", message: "no such proxy" } }
      : undefined,
  );
  const { root } = await w.logging();
  const input = all(row(root, "Write pluxy's log to a file"), "input")[0] as FakeNode;
  await toggle(input, true);
  await settle();
  const r = row(root, "Write pluxy's log to a file");
  expect((all(r, "input")[0] as FakeNode).checked).toBe(false);
  expect(withPart(r, "setting-row")[0]?.textContent).toContain("no such proxy");
  expect(all(r, "p").some((p) => attribute(p, "data-tone") === "danger")).toBe(true);
});

test("a number the field refuses keeps the typed text without calling core", async () => {
  const w = world();
  const { root } = await w.logging();
  const before = w.calls.length;
  const input = all(row(root, "Failed requests to keep"), "input")[0] as FakeNode;
  await type(input, "2.5");
  await blur(input);
  expect(w.calls.slice(before).filter((c) => c.method === "PATCH")).toHaveLength(0);
  const r = row(root, "Failed requests to keep");
  expect((all(r, "input")[0] as FakeNode).value).toBe("2.5");
  expect(r.textContent).toContain("Enter a whole number.");
});

test("an untouched proxy address is never sent, and a new one is sent alone on Enter", async () => {
  const w = world();
  const { root } = await w.network();
  const before = w.calls.length;
  const input = all(row(root, "Outbound proxy"), "input")[0] as FakeNode;
  expect(input.value).toBe("socks5://proxy.example:1080");
  await blur(input);
  expect(w.calls.slice(before).filter((c) => c.method === "PATCH")).toHaveLength(0);
  await type(input, "");
  await enter(input);
  expect(w.calls.slice(before).filter((c) => c.method === "PATCH")).toEqual([
    { method: "PATCH", path: "/settings", body: { proxy_url: "" } },
  ]);
});

test("a saved proxy shows its address and a saved password apart; a new address without its own is not sent", async () => {
  const w = world();
  const { root } = await w.network();
  const input = all(row(root, "Outbound proxy"), "input")[0] as FakeNode;
  expect(input.value).toBe("socks5://proxy.example:1080");
  expect(row(root, "Outbound proxy").textContent).toContain("Saved with a password.");
  await type(input, "socks5://new.example:1080");
  await enter(input);
  expect(patchesIn(w.calls)).toEqual([]);
  expect(row(root, "Outbound proxy").textContent).toContain(
    "The saved password belongs to the old address. Type the new address with its user name and password",
  );
  expect(input.value).toBe("socks5://new.example:1080");
  await type(input, "socks5://redacted@new.example:1080");
  await enter(input);
  expect(patchesIn(w.calls)).toEqual([]);
  await type(input, "socks5://bob:pw@new.example:1080");
  await enter(input);
  expect(patchesIn(w.calls)).toEqual([{ proxy_url: "socks5://bob:pw@new.example:1080" }]);
});

test("a saved proxy turned off with empty, direct or none is sent, though it has no password of its own", async () => {
  for (const off of ["direct", "none", ""]) {
    const w = world();
    const { root } = await w.network();
    const input = all(row(root, "Outbound proxy"), "input")[0] as FakeNode;
    await type(input, off);
    await enter(input);
    expect(patchesIn(w.calls)).toEqual([{ proxy_url: off }]);
    expect(row(root, "Outbound proxy").textContent).not.toContain(
      "The saved password belongs to the old address.",
    );
    for (const unmount of unmounts.splice(0)) await unmount();
  }
});

test("text typed while a row's save is on its way stays when the reply comes", async () => {
  const patch = held();
  const w = world((c) => (c.method === "PATCH" ? patch.reply : undefined));
  const { root } = await w.network();
  const input = all(row(root, "Outbound proxy"), "input")[0] as FakeNode;
  await type(input, "http://a:1@first.example:8080");
  await enter(input);
  expect(patchesIn(w.calls)).toEqual([{ proxy_url: "http://a:1@first.example:8080" }]);
  await type(input, "http://b:2@second.example:8080");
  patch.answer({
    status: 200,
    body: { ...structuredClone(SETTINGS), proxy_url: "http://redacted@first.example:8080" },
  });
  await settle();
  expect(input.value).toBe("http://b:2@second.example:8080");
});

test("a row's save with no answer keeps the text and says it may or may not be saved", async () => {
  const w = world((c) => (c.method === "PATCH" ? { status: 0 } : undefined));
  const { root } = await w.network();
  const input = all(row(root, "Outbound proxy"), "input")[0] as FakeNode;
  await type(input, "socks5://carol:pw@other.example:1080");
  await enter(input);
  expect(input.value).toBe("socks5://carol:pw@other.example:1080");
  expect(row(root, "Outbound proxy").textContent).toContain(
    "pluxy did not answer, so this may or may not be saved.",
  );
  await enter(input);
  expect(patchesIn(w.calls)).toHaveLength(2);
});

test("replies from two rows that come back in reverse order leave both rows as saved", async () => {
  const first = held();
  const second = held();
  const logs = (c: Call) => (c.body as { logs?: Record<string, unknown> })?.logs;
  const w = world((c) =>
    c.method !== "PATCH" ? undefined : logs(c)?.request_log !== undefined ? first.reply : second.reply,
  );
  const { root } = await w.logging();
  await toggle(all(row(root, "Log every request"), "input")[0] as FakeNode, true);
  await settle();
  await toggle(all(row(root, "Write pluxy's log to a file"), "input")[0] as FakeNode, true);
  await settle();
  expect(patchesIn(w.calls)).toHaveLength(2);
  const both = structuredClone(SETTINGS);
  both.logs.request_log = true;
  both.logs.to_file = true;
  const older = structuredClone(SETTINGS);
  older.logs.request_log = true;
  second.answer({ status: 200, body: both });
  await settle();
  first.answer({ status: 200, body: older });
  await settle();
  expect((all(row(root, "Log every request"), "input")[0] as FakeNode).checked).toBe(true);
  expect((all(row(root, "Write pluxy's log to a file"), "input")[0] as FakeNode).checked).toBe(true);
});

test("a save refused with 422 after the page loaded reads the file again, and a file that no longer parses turns the settings off", async () => {
  let reads = 0;
  const w = world((c) => {
    if (c.method === "PATCH")
      return { status: 422, error: { code: "refused", message: "yaml: line 2: did not find expected key" } };
    if (c.method === "GET" && c.path === "/config" && ++reads > 1)
      return {
        status: 422,
        error: {
          code: "invalid_config",
          message:
            "the config file does not parse, so it cannot be shown with its secrets hidden: line 2: did not find expected key",
        },
      };
    return undefined;
  });
  const { root } = await w.logging();
  expect(root.textContent).not.toContain("pluxy's settings file has a mistake");
  await toggle(all(row(root, "Log every request"), "input")[0] as FakeNode, true);
  await settle();
  expect(w.calls.filter((c) => c.method === "GET" && c.path === "/config")).toHaveLength(2);
  expect(w.calls.filter((c) => c.path === "/status").length).toBeGreaterThan(1);
  expect(root.textContent).toContain(
    "pluxy's settings file has a mistake, so it cannot be shown or changed here: line 2: did not find expected key.",
  );
  expect((all(row(root, "Write pluxy's log to a file"), "fieldset")[0] as FakeNode).disabled).toBe(true);
  expect(row(root, "Write pluxy's log to a file").textContent).toContain("Fix the settings file first.");
});

test("a settings file that does not parse turns settings off on settings pages and hides the editor on Config file", async () => {
  const broken = (c: Call) =>
    c.path === "/config" && c.method === "GET"
      ? {
          status: 422,
          error: {
            code: "invalid_config",
            message:
              "the config file does not parse, so it cannot be shown with its secrets hidden: line 3: unexpected }",
          },
        }
      : undefined;
  const message =
    "pluxy's settings file has a mistake, so it cannot be shown or changed here: line 3: unexpected }. pluxy keeps working with the settings it read before.";

  const acc = await world(broken).access();
  expect(acc.root.textContent).toContain(message);
  const link = row(acc.root, "Keys for coding tools");
  expect((all(link, "fieldset")[0] as FakeNode).disabled).toBe(false);
  expect(link.textContent).not.toContain("Fix the settings file first.");
  for (const name of ["Let other computers manage pluxy", "Management key"]) {
    const r = row(acc.root, name);
    expect((all(r, "fieldset")[0] as FakeNode).disabled).toBe(true);
    expect(r.textContent).toContain("Fix the settings file first.");
  }

  const cfg = await world(broken).config();
  expect(cfg.root.textContent).toContain(message);
  expect(all(cfg.root, "textarea")).toHaveLength(0);
  expect(hasButton(cfg.root, "Try again")).toBe(true);
});

test("a newer settings file pluxy refused is said on the page", async () => {
  const w = world((c) =>
    c.path === "/status"
      ? {
          status: 200,
          body: {
            ...(STATUS.body as object),
            desired: { revision: 4, at: "x", error: "listen: port in use." },
            active: { revision: 3, at: "x" },
          },
        }
      : undefined,
  );
  const { root } = await w.network();
  expect(root.textContent).toContain(
    "pluxy is not using the latest version of its settings file: listen: port in use. It keeps working with the version before.",
  );
});

test("a check that finds a mistake with no words still says there is one", async () => {
  const w = world((c) =>
    c.path === "/config/validate" ? { status: 200, body: { valid: false, error: "" } } : undefined,
  );
  const { root } = await w.config();
  await press(buttonIn(root, "Check for mistakes"));
  expect(root.textContent).toContain("There is a mistake in the file.");
});

test("a check that finds a mistake says the line and the column core gave, without core's lead-in", async () => {
  const error =
    "invalid config document: not valid JSON at line 3, column 2: invalid character ',' looking for beginning of object key string";
  const w = world((c) =>
    c.path === "/config/validate" ? { status: 200, body: { valid: false, error } } : undefined,
  );
  const { root } = await w.config();
  await press(buttonIn(root, "Check for mistakes"));
  expect(root.textContent).toContain(
    "There is a mistake: not valid JSON at line 3, column 2: invalid character ',' looking for beginning of object key string",
  );
  expect(root.textContent).not.toContain("invalid config document");
});

test("the log size says that 0 means no limit", async () => {
  const { root } = await world().logging();
  expect(row(root, "Largest log size (MB)").textContent).not.toContain("0 means no limit");
  await openInfo(root, "About Largest log size (MB)");
  expect(row(root, "Largest log size (MB)").textContent).toContain("0 means no limit");
});

test("a save refused because the file changed keeps the edits in the editor", async () => {
  const w = world((c) =>
    c.method === "PUT"
      ? { status: 409, error: { code: "conflict", message: "the config file changed" } }
      : undefined,
  );
  const { root } = await w.config();
  expect(hasButton(root, "Review and save")).toBe(false);
  const editor = all(root, "textarea")[0] as FakeNode;
  await type(editor, `${FILE}// edited\n`);
  await press(buttonIn(root, "Review and save"));
  expect(root.textContent).toContain("Review changes");
  expect(root.textContent).toContain("Removed");
  expect(root.textContent).toContain("Added");
  await press(buttonIn(root, "Save"));
  expect(root.textContent).toContain(
    "The file changed while you were editing. Copy your edits, press Refresh, and make them again.",
  );
  expect((all(root, "textarea")[0] as FakeNode).value).toBe(`${FILE}// edited\n`);
});

test("a JSON file on one line is shown indented, is not an edit, and saves indented with nothing else changed", async () => {
  const oneLine =
    '{"listen":"127.0.0.1:8317","management_key":"pluxy-redacted-0123456789abcdef01234567","logs":{}}';
  const indented =
    '{\n  "listen": "127.0.0.1:8317",\n  "management_key": "pluxy-redacted-0123456789abcdef01234567",\n  "logs": {}\n}\n';
  const w = world((c) => {
    if (c.method === "GET" && c.path === "/config")
      return { status: 200, body: { format: "json", hash: "one", content: oneLine } };
    if (c.method === "PUT" && c.path === "/config")
      return {
        status: 200,
        body: { format: "json", hash: "two", content: (c.body as { content: string }).content },
      };
    return undefined;
  });
  const { root } = await w.config();
  const editor = all(root, "textarea")[0] as FakeNode;
  expect(editor.value).toBe(indented);
  expect(hasButton(root, "Review and save")).toBe(false);
  expect(withPart(root, "code-editor")[0]?.textContent).toContain("1\n2\n3\n4\n5");
  const secret = descend(root).filter((n) => attribute(n, "data-code") === "secret");
  expect(secret.map((n) => n.textContent)).toEqual(['"pluxy-redacted-0123456789abcdef01234567"']);

  const edited = indented.replace("8317", "8318");
  await type(editor, edited);
  await press(buttonIn(root, "Review and save"));
  expect(dialog(root)?.textContent).toContain(
    "The file on disk is all on one line. It is shown and saved indented, one setting per line; nothing else in it changes.",
  );
  await press(buttonIn(root, "Save"));
  const put = w.calls.filter((c) => c.method === "PUT");
  expect(put).toEqual([{ method: "PUT", path: "/config", body: { content: edited, base_hash: "one" } }]);
  expect(JSON.parse(edited)).toEqual({ ...JSON.parse(oneLine), listen: "127.0.0.1:8318" });
});

test("the review hides a newly typed key or password, also in privacy mode, and still shows the line changed", async () => {
  for (const privacy of [false, true]) {
    const w = world(undefined, ["rotateManagementKey"], privacy);
    const { root } = await w.config();
    const typed =
      '{\n  "management_key": "brand-new-key-0123456789",\n  "proxy_url": "http://bob:hunter2pass@proxy.example:3128",\n' +
      '  "client_keys": ["sk-client-abcdef123456"],\n  "logs": {}\n}\n';
    await type(all(root, "textarea")[0] as FakeNode, typed);
    await press(buttonIn(root, "Review and save"));
    const diff = withPart(root, "diff")[0] as FakeNode;
    for (const secret of ["brand-new-key-0123456789", "hunter2pass", "bob:", "sk-client-abcdef123456"])
      expect(diff.textContent).not.toContain(secret);
    const added = withPart(diff, "diff-line").filter((l) => attribute(l, "data-change") === "add");
    expect(added.map((l) => l.textContent)).toEqual([
      '+   "management_key": "••••••••",\n',
      '+   "proxy_url": "http://••••••••@proxy.example:3128",\n',
      '+   "client_keys": ["••••••••"],\n',
    ]);
    expect(diff.textContent).toContain('"management_key": "<hidden>"');
    for (const unmount of unmounts.splice(0)) await unmount();
  }
});

test("Replace key calls nothing until Yes, replace key, then shows the new key once", async () => {
  const w = world((c) =>
    c.path === "/management-key/rotate" ? { status: 200, body: { value: "new-key-123" } } : undefined,
  );
  const first = await w.access();
  await press(buttonIn(first.root, "Replace key"));
  expect(w.calls.filter((c) => c.path === "/management-key/rotate")).toHaveLength(0);
  expect(hasButton(first.root, "Cancel")).toBe(true);
  await press(buttonIn(first.root, "Cancel"));
  await press(buttonIn(first.root, "Replace key"));
  await press(buttonIn(first.root, "Yes, replace key"));
  expect(w.calls.filter((c) => c.path === "/management-key/rotate")).toHaveLength(1);
  const notice = withPart(first.root, "key-notice")[0] as FakeNode;
  expect(notice.textContent).toContain("New management key");
  expect(notice.textContent).toContain("This browser already uses it. Copy it now: it is not shown again.");
  expect(withPart(notice, "key-value")[0]?.textContent).toBe("new-key-123");
  unmounts.splice(unmounts.indexOf(first.unmount), 1);
  await first.unmount();
  const second = await w.access();
  expect(second.root.textContent).not.toContain("new-key-123");
});

test("in the app, Replace key asks nothing on the page, says the app showed the key in its own window, and never shows it", async () => {
  const w = world(
    (c) => (c.path === "/management-key/rotate" ? { status: 200, body: { kept: "device" } } : undefined),
    ["rotateManagementKey", "confirmsKeyReplacement"],
  );
  const { root } = await w.access();
  await press(buttonIn(root, "Replace key"));
  expect(hasButton(root, "Yes, replace key")).toBe(false);
  expect(w.calls.filter((c) => c.path === "/management-key/rotate")).toHaveLength(1);
  expect(root.textContent).toContain("Replaced. The app showed the new key once in its own window.");
  expect(withPart(root, "key-value")).toHaveLength(0);
});

test("no answer to Replace key says what to do, and the button stays off", async () => {
  const w = world((c) => (c.path === "/management-key/rotate" ? { status: 0 } : undefined));
  const { root } = await w.access();
  await press(buttonIn(root, "Replace key"));
  await press(buttonIn(root, "Yes, replace key"));
  expect(root.textContent).toContain(
    "pluxy did not answer, so the key may have been replaced. Sign in again with the old key. If it is refused, run pluxy key rotate-management --show-key on the computer pluxy runs on: it makes a new key and shows it once.",
  );
  expect((buttonIn(root, "Replace key") as FakeNode).disabled).toBe(true);
});

test("a Replace key reply that comes after leaving Keys & access is shown on coming back", async () => {
  const rotate = held();
  const w = world((c) => (c.path === "/management-key/rotate" ? rotate.reply : undefined));
  const first = await w.access();
  await press(buttonIn(first.root, "Replace key"));
  await press(buttonIn(first.root, "Yes, replace key"));
  unmounts.splice(unmounts.indexOf(first.unmount), 1);
  await first.unmount();
  rotate.answer({ status: 200, body: { value: "late-key-456" } });
  await settle();
  const again = await w.access();
  const notice = withPart(again.root, "key-notice")[0] as FakeNode;
  expect(withPart(notice, "key-value")[0]?.textContent).toBe("late-key-456");
  unmounts.splice(unmounts.indexOf(again.unmount), 1);
  await again.unmount();
  const third = await w.access();
  expect(third.root.textContent).not.toContain("late-key-456");
});

test("a refusal from the app before anything was replaced shows its reason and Replace key stays usable", async () => {
  const w = world(
    (c) =>
      c.path === "/management-key/rotate"
        ? { status: 409, error: { code: "refused", message: "finish native key entry first" } }
        : undefined,
    ["rotateManagementKey", "confirmsKeyReplacement"],
  );
  const { root } = await w.access();
  await press(buttonIn(root, "Replace key"));
  expect(row(root, "Management key").parentNode?.textContent).toContain("finish native key entry first");
  expect(root.textContent).not.toContain("pluxy did not answer");
  expect((buttonIn(root, "Replace key") as FakeNode).disabled).toBe(false);
});

test("a host that cannot replace the key says how to do it instead", async () => {
  const { root } = await world(undefined, []).access();
  const r = row(root, "Management key");
  expect((all(r, "fieldset")[0] as FakeNode).disabled).toBe(true);
  expect(r.textContent).toContain(
    "Replace it with pluxy key rotate-management --show-key on the computer pluxy runs on.",
  );
});

test("pluxy not answering puts a pane with Try again on a settings page", async () => {
  const w = world((c) => (c.path === "/settings" && c.method === "GET" ? { status: 0 } : undefined));
  const { root } = await w.network();
  expect(root.textContent).toContain("Could not read pluxy's settings");
  expect(hasButton(root, "Try again")).toBe(true);
});

test("remote management and listen rows say what they are in plain words, with their place in the file", async () => {
  const acc = await world().access();
  await openInfo(acc.root, "About Let other computers manage pluxy");
  const remote = row(acc.root, "Let other computers manage pluxy");
  expect(remote.textContent).toContain("from any computer that can reach it");
  expect(remote.textContent).toContain("only the computer pluxy runs on can");
  expect(remote.textContent).toContain("Takes effect at once");
  expect(withClass(remote, "setting-key")[0]?.textContent).toBe("management_allow_remote");

  const net = await world().network();
  await openInfo(net.root, "About Address and port");
  const listen = row(net.root, "Address and port");
  expect(listen.textContent).toContain("0.0.0.0:7589 lets any computer that can reach it connect");
  expect(withClass(listen, "setting-note")).toHaveLength(0);
  const who = all(net.root, "section").find((s) => attribute(s, "aria-label") === "Who can reach pluxy");
  expect(who?.textContent).toContain("Address and port");
  expect(withClass(listen, "setting-key")[0]?.textContent).toBe("listen");
  expect(listenField(net.root).value).toBe("127.0.0.1:8317");
});

test("restart rows show no waiting note when nothing waits, and show it when listen_after_restart is set", async () => {
  const calm = await world().network();
  for (const name of ["Address and port", "Use HTTPS", "Certificate file", "Key file"]) {
    expect(withClass(row(calm.root, name), "setting-note")).toHaveLength(0);
  }
  const https = all(calm.root, "section").find((s) => attribute(s, "aria-label") === "HTTPS");
  expect(https?.textContent).not.toContain("Changes here are used the next time pluxy starts.");
  await openInfo(calm.root, "HTTPS");
  expect(https?.textContent).toContain("Changes here are used the next time pluxy starts.");

  const waiting = await world(undefined, undefined, false, {
    settings: { listen: "127.0.0.1:8317", listen_after_restart: "0.0.0.0:9001" },
  }).network();
  const notes = withClass(row(waiting.root, "Address and port"), "setting-note");
  expect(notes).toHaveLength(1);
  expect(notes[0]?.textContent).toContain("Saved. Until pluxy restarts, it answers at 127.0.0.1:8317.");
});

test("Open to other computers reflects the saved address and toggles 0.0.0.0 / 127.0.0.1 keeping the port", async () => {
  const closed = world(undefined, undefined, false, { settings: { listen: "127.0.0.1:9123" } });
  const m1 = await closed.network();
  expect(openSwitch(m1.root).checked).toBe(false);
  await toggle(openSwitch(m1.root), true);
  await settle();
  expect(patchesIn(closed.calls)).toEqual([{ listen: "0.0.0.0:9123" }]);

  const emptyHost = world(undefined, undefined, false, { settings: { listen: ":8443" } });
  const m2 = await emptyHost.network();
  expect(openSwitch(m2.root).checked).toBe(true);
  await openInfo(m2.root, "About Open to other computers");
  expect(row(m2.root, "Open to other computers").textContent).toContain(
    "A firewall or your network settings may block the connection.",
  );
  await toggle(openSwitch(m2.root), false);
  await settle();
  expect(patchesIn(emptyHost.calls)).toEqual([{ listen: "127.0.0.1:8443" }]);

  const waiting = world(undefined, undefined, false, {
    settings: { listen: "127.0.0.1:8317", listen_after_restart: "0.0.0.0:9001" },
  });
  const m3 = await waiting.network();
  expect(openSwitch(m3.root).checked).toBe(true);
  await toggle(openSwitch(m3.root), false);
  await settle();
  expect(patchesIn(waiting.calls)).toEqual([{ listen: "127.0.0.1:9001" }]);
});

test("turning Open to other computers off from another computer asks first, and saves only on confirm", async () => {
  const w = world(() => undefined, undefined, false, {
    settings: { ...FROM_ELSEWHERE, listen: "0.0.0.0:8317" },
    address: "http://10.0.0.2:8317",
  });
  const { root } = await w.network();
  expect(openSwitch(root).checked).toBe(true);
  await toggle(openSwitch(root), false);
  await settle();
  expect(dialog(root)?.textContent).toContain("Change the address pluxy listens on?");
  expect(dialog(root)?.textContent).toContain("answer only on the computer it runs on");
  expect(patchesIn(w.calls)).toEqual([]);
  await press(buttonIn(dialog(root) as FakeNode, "Do not change it"));
  expect(dialog(root)).toBeUndefined();
  expect(patchesIn(w.calls)).toEqual([]);
  expect(openSwitch(root).checked).toBe(true);

  await toggle(openSwitch(root), false);
  await settle();
  await press(buttonIn(dialog(root) as FakeNode, "Save the address"));
  expect(patchesIn(w.calls)).toEqual([{ listen: "127.0.0.1:8317" }]);
});

test("turning remote management on from this computer saves at once, with no question", async () => {
  const w = world();
  const { root } = await w.access();
  await toggle(remoteSwitch(root), true);
  await settle();
  expect(dialog(root)).toBeUndefined();
  expect(patchesIn(w.calls)).toEqual([{ management_allow_remote: true }]);
});

test("turning remote management off while signed in from another computer asks first, and saves nothing until yes", async () => {
  const w = world(() => undefined, undefined, false, { settings: FROM_ELSEWHERE });
  const { root } = await w.access();
  await toggle(remoteSwitch(root), false);
  await settle();
  expect(dialog(root)?.textContent).toContain("Turn off remote management?");
  expect(dialog(root)?.textContent).toContain("You are using pluxy from another computer");
  expect(dialog(root)?.textContent).toContain("set management_allow_remote to true in its config.json there");
  expect(dialog(root)?.textContent).toContain("management.allow-remote in a CLIProxyAPI config.yaml");
  expect(patchesIn(w.calls)).toEqual([]);
  await press(buttonIn(dialog(root) as FakeNode, "Turn off"));
  expect(patchesIn(w.calls)).toEqual([{ management_allow_remote: false }]);
});

test("Keep it on sends nothing and the switch stays on", async () => {
  const w = world(() => undefined, undefined, false, { settings: FROM_ELSEWHERE });
  const { root } = await w.access();
  await toggle(remoteSwitch(root), false);
  await settle();
  await press(buttonIn(dialog(root) as FakeNode, "Keep it on"));
  expect(dialog(root)).toBeUndefined();
  expect(patchesIn(w.calls)).toEqual([]);
  expect(remoteSwitch(root).checked).toBe(true);
});

test("turning remote management off from the computer pluxy runs on asks nothing", async () => {
  const w = world(() => undefined, undefined, false, { settings: { management_allow_remote: true } });
  const { root } = await w.access();
  await toggle(remoteSwitch(root), false);
  await settle();
  expect(dialog(root)).toBeUndefined();
  expect(patchesIn(w.calls)).toEqual([{ management_allow_remote: false }]);
});

test("a listen address is sent alone on Enter, and a new one says it waits for a restart", async () => {
  const waiting = { ...SETTINGS, listen_after_restart: "0.0.0.0:8317" };
  const w = world((c) => (c.method === "PATCH" ? { status: 200, body: waiting } : undefined));
  const { root } = await w.network();
  await type(listenField(root), "0.0.0.0:8317");
  await enter(listenField(root));
  expect(patchesIn(w.calls)).toEqual([{ listen: "0.0.0.0:8317" }]);
  const r = row(root, "Address and port");
  expect(listenField(root).value).toBe("0.0.0.0:8317");
  expect(r.textContent).toContain("Saved. Until pluxy restarts, it answers at 127.0.0.1:8317.");
});

test("a listen address that applied at once names what else needs the new address", async () => {
  const applied = { ...SETTINGS, listen: "127.0.0.1:9001" };
  const w = world((c) => (c.method === "PATCH" ? { status: 200, body: applied } : undefined));
  const { root } = await w.network();
  expect(root.textContent).not.toContain("T3 Code");
  await type(listenField(root), "127.0.0.1:9001");
  await enter(listenField(root));
  expect(patchesIn(w.calls)).toEqual([{ listen: "127.0.0.1:9001" }]);
  expect(row(root, "Address and port").textContent).not.toContain("Until pluxy restarts");
  expect(root.textContent).toContain(
    "Programs pluxy cannot update itself, such as T3 Code on another computer, need the new address: 127.0.0.1:9001",
  );
});

const OUTSIDE =
  "Programs pluxy cannot update itself, such as T3 Code on another computer, need the new address";
const copies = (root: FakeNode) =>
  all(root, "button")
    .map((b) => attribute(b, "aria-label") ?? "")
    .filter((name) => name.startsWith("Copy "));
const heardAt = (listen: string, ...urls: string[]): Reply<unknown> => ({
  status: 200,
  body: {
    methods: [
      {
        id: "local",
        label: "Local network",
        state: urls.length ? "reachable" : "loopback",
        notes: [],
        addresses: urls.map((url) => ({ url, kind: "home" })),
        peers: [],
        detail: { listen, scheme: "http" },
      },
    ],
  },
});

for (const listen of ["0.0.0.0:9001", ":9001", "[::]:9001"]) {
  test(`listening on ${listen} names and copies the addresses pluxy reports, not that one`, async () => {
    let running = "127.0.0.1:8317";
    const w = world((c) => {
      if (c.method === "PATCH") {
        running = listen;
        return { status: 200, body: { ...SETTINGS, listen } };
      }
      if (c.path !== "/network") return undefined;
      return running === listen
        ? heardAt(listen, "http://100.101.1.2:9001", "http://192.168.1.20:9001")
        : heardAt(running);
    });
    const { root } = await w.network();
    await type(listenField(root), listen);
    await enter(listenField(root));
    await settle();
    expect(root.textContent).toContain(`${OUTSIDE}: http://100.101.1.2:9001`);
    expect(copies(root)).toEqual(["Copy http://100.101.1.2:9001", "Copy http://192.168.1.20:9001"]);
  });

  test(`${listen} waiting for a restart offers no address, as pluxy reports only the old one's`, async () => {
    const running = "192.168.1.20:8317";
    const w = world(
      (c) => {
        if (c.method === "PATCH")
          return { status: 200, body: { ...SETTINGS, listen: running, listen_after_restart: listen } };
        return c.path === "/network" ? heardAt(running, `http://${running}`) : undefined;
      },
      undefined,
      false,
      { settings: { listen: running } },
    );
    const { root } = await w.network();
    await type(listenField(root), listen);
    await enter(listenField(root));
    await settle();
    expect(root.textContent).toContain(`${OUTSIDE}.`);
    expect(copies(root)).toEqual([`Copy ${running}`]);
  });
}

test("addresses pluxy cannot report leave the notice without one", async () => {
  const listen = "0.0.0.0:9001";
  const w = world((c) => (c.method === "PATCH" ? { status: 200, body: { ...SETTINGS, listen } } : undefined));
  const { root } = await w.network();
  await type(listenField(root), listen);
  await enter(listenField(root));
  expect(root.textContent).toContain(`${OUTSIDE}.`);
  expect(copies(root)).toEqual([]);
});

test("a panel opened at 0.0.0.0 gives programs this computer's own address", async () => {
  const w = world(undefined, undefined, false, {
    settings: { listen: "0.0.0.0:8317" },
    address: "http://0.0.0.0:8317",
  });
  const { root } = await w.network();
  expect(copies(root)).toEqual([
    "Copy http://127.0.0.1:8317/v1",
    "Copy http://127.0.0.1:8317",
    "Copy http://127.0.0.1:8317",
    "Copy http://127.0.0.1:8317/v1",
    "Copy http://127.0.0.1:8317/backend-api/codex",
  ]);
});

test("text that is not an address and a port is not sent, and says what to type", async () => {
  const w = world();
  const { root } = await w.network();
  for (const bad of ["everywhere", "8317", "0.0.0.0:99999"]) {
    await type(listenField(root), bad);
    await enter(listenField(root));
    expect(patchesIn(w.calls)).toEqual([]);
    expect(row(root, "Address and port").textContent).toContain("That is not an address and a port");
  }
});

test("text typed just after a save's reply is kept: the reply does not put the field back to what pluxy holds", async () => {
  const refusal = held();
  const w = world((c) => (c.method === "PATCH" ? refusal.reply : undefined), undefined, false, {
    address: "http://127.0.0.1:8317",
  });
  const { root } = await w.network();
  await type(listenField(root), "192.0.2.77:8317");
  await enter(listenField(root));
  expect(patchesIn(w.calls)).toEqual([{ listen: "192.0.2.77:8317" }]);
  refusal.answer({ status: 400, error: { code: "invalid_request", message: "cannot serve on the address" } });
  for (let i = 0; i < 20; i++) await Promise.resolve();
  await type(listenField(root), "127.0.0.1:9000");
  await settle();
  expect(listenField(root).value).toBe("127.0.0.1:9000");
  await enter(listenField(root));
  expect(dialog(root)?.textContent).toContain("This page is open at 127.0.0.1:8317");
});

test("an address only this computer can use, saved from another computer, asks first", async () => {
  const w = world(() => undefined, undefined, false, {
    settings: { ...FROM_ELSEWHERE, listen: "0.0.0.0:8317" },
    address: "http://10.0.0.2:8317",
  });
  const { root } = await w.network();
  await type(listenField(root), "127.0.0.1:8317");
  await enter(listenField(root));
  expect(dialog(root)?.textContent).toContain("Change the address pluxy listens on?");
  expect(dialog(root)?.textContent).toContain("answer only on the computer it runs on");
  expect(patchesIn(w.calls)).toEqual([]);
  await press(buttonIn(dialog(root) as FakeNode, "Do not change it"));
  expect(patchesIn(w.calls)).toEqual([]);
  expect(listenField(root).value).toBe("0.0.0.0:8317");
  await type(listenField(root), "127.0.0.1:8317");
  await enter(listenField(root));
  await press(buttonIn(dialog(root) as FakeNode, "Save the address"));
  expect(patchesIn(w.calls)).toEqual([{ listen: "127.0.0.1:8317" }]);
});

test("an address that is not the one the page was reached at asks first; the page's own address and 0.0.0.0 do not", async () => {
  const w = world(() => undefined, undefined, false, {
    settings: { ...FROM_ELSEWHERE, listen: "10.0.0.2:8317" },
    address: "http://10.0.0.2:8317",
  });
  const { root } = await w.network();
  await type(listenField(root), "192.168.1.9:8317");
  await enter(listenField(root));
  expect(dialog(root)?.textContent).toContain("You reached pluxy at 10.0.0.2:8317");
  expect(dialog(root)?.textContent).toContain("only at 192.168.1.9");
  await press(buttonIn(dialog(root) as FakeNode, "Do not change it"));
  await type(listenField(root), "0.0.0.0:8317");
  await enter(listenField(root));
  expect(dialog(root)).toBeUndefined();
  expect(patchesIn(w.calls)).toEqual([{ listen: "0.0.0.0:8317" }]);
});

test("a new port asks first when the page is open at the old one", async () => {
  const w = world(() => undefined, undefined, false, { address: "http://127.0.0.1:8317" });
  const { root } = await w.network();
  await type(listenField(root), "127.0.0.1:9000");
  await enter(listenField(root));
  expect(dialog(root)?.textContent).toContain("This page is open at 127.0.0.1:8317");
  expect(dialog(root)?.textContent).toContain("answers at port 9000");
});

test("a new port saves without asking when the host follows the core's address for an IP or localhost, and warns otherwise", async () => {
  const w = world(() => undefined, ["rotateManagementKey", "followsCoreAddress"], false, {
    address: "http://127.0.0.1:8317",
  });
  const { root } = await w.network();
  await type(listenField(root), "127.0.0.1:9000");
  await enter(listenField(root));
  expect(dialog(root)).toBeUndefined();
  expect(patchesIn(w.calls)).toEqual([{ listen: "127.0.0.1:9000" }]);

  await type(listenField(root), "localhost:9001");
  await enter(listenField(root));
  expect(dialog(root)).toBeUndefined();
  expect(patchesIn(w.calls)).toEqual([{ listen: "127.0.0.1:9000" }, { listen: "localhost:9001" }]);

  await type(listenField(root), ":9000");
  await enter(listenField(root));
  expect(dialog(root)?.textContent).toContain(
    "pluxy, as this app runs it, needs an IP address or localhost here, such as 127.0.0.1:9000 or 0.0.0.0:9000. With :9000 it would not start again.",
  );
  expect(dialog(root)?.textContent).not.toContain("This page is open at");
  await press(buttonIn(dialog(root) as FakeNode, "Do not change it"));

  await type(listenField(root), "mybox:8317");
  await enter(listenField(root));
  expect(dialog(root)?.textContent).toContain(
    "pluxy, as this app runs it, needs an IP address or localhost here, such as 127.0.0.1:8317 or 0.0.0.0:8317. With mybox:8317 it would not start again.",
  );
  await press(buttonIn(dialog(root) as FakeNode, "Do not change it"));
  expect(patchesIn(w.calls)).toEqual([{ listen: "127.0.0.1:9000" }, { listen: "localhost:9001" }]);
});

test("a network listener warns about remote sign-in without promising access", async () => {
  const { root } = await world(() => undefined, undefined, false, {
    settings: { listen: "0.0.0.0:8317", management_allow_remote: false },
  }).network();
  expect(row(root, "Address and port").textContent).toContain(
    "Other computers cannot sign in until Let other computers manage pluxy is on.",
  );
  const on = await world(() => undefined, undefined, false, {
    settings: { listen: "0.0.0.0:8317", management_allow_remote: true },
  }).network();
  expect(row(on.root, "Address and port").textContent).not.toContain("cannot sign in");
});

test("a saved address that waits for a restart still says other computers cannot sign in while remote management is off", async () => {
  const { root } = await world(() => undefined, undefined, false, {
    settings: {
      listen: "127.0.0.1:8317",
      listen_after_restart: "0.0.0.0:8317",
      management_allow_remote: false,
    },
  }).network();
  const text = row(root, "Address and port").textContent;
  expect(text).toContain("Saved. Until pluxy restarts, it answers at 127.0.0.1:8317.");
  expect(text).toContain("Other computers cannot sign in until Let other computers manage pluxy is on.");
});

const historyTitle = (row: FakeNode) => withClass(row, "config-history-title")[0]?.textContent ?? "";
const revisionRow = (root: FakeNode, id: number) => {
  const all = withPart(root, "history-row");
  const found = all.find((r) => historyTitle(r).startsWith(`Revision ${id} `));
  if (!found) throw new Error(`no revision ${id} in ${all.map(historyTitle).join(", ")}`);
  return found;
};

const HISTORY = {
  status: 200,
  body: {
    entries: [
      {
        id: 3,
        at: "2026-12-13T10:20:00Z",
        by: "panel",
        why: "restored revision 1",
        hash: "h3",
        sections: ["routing"],
        current: true,
      },
      {
        id: 2,
        at: "2026-12-13T10:10:00Z",
        by: "cli",
        why: "changed routing.strategy, usage.keep_days",
        hash: "h2",
        sections: ["routing", "usage"],
        current: false,
      },
    ],
  },
};
const REVISION = {
  status: 200,
  body: {
    ...HISTORY.body.entries[1],
    format: "json",
    content: '{\n  "routing": {}\n}\n',
    now: '{\n  "routing": {"strategy": "x"}\n}\n',
    now_hash: "preview",
  },
};

test("the history lists who changed the file and puts an older version back after showing what changes", async () => {
  const w = world((c) => {
    if (c.method === "GET" && c.path === "/config/history") return HISTORY;
    if (c.method === "GET" && c.path === "/config/history/2") return REVISION;
    if (c.method === "POST" && c.path === "/config/history/2/restore") {
      return { status: 200, body: { restored: 2, changed: true } };
    }
    return undefined;
  });
  const { root } = await w.config();
  const second = revisionRow(root, 2);
  const third = revisionRow(root, 3);
  expect(withClass(second, "config-history-who")[0]?.textContent).toBe("pluxy command");
  expect(withClass(third, "config-history-who")[0]?.textContent).toBe("panel");
  expect(third.textContent).toContain("restored revision 1");
  expect(second.textContent).toContain("changed routing.strategy, usage.keep_days");
  expect(withClass(second, "config-history-sections")[0]?.textContent).toBe("Sections changed: routingusage");
  expect(withClass(second, "config-history-section").map((s) => s.textContent)).toEqual(["routing", "usage"]);
  expect(third.textContent).toContain("In use now");
  expect(second.textContent).not.toContain("In use now");
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([]);

  await press(buttonIn(root, "Review"));
  const shown = dialog(root);
  expect(shown?.textContent).toContain("Restore revision 2, from ");
  expect(withPart(shown as FakeNode, "diff-line").some((l) => attribute(l, "data-change") === "remove")).toBe(
    true,
  );
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([]);

  await press(buttonIn(shown as FakeNode, "Restore"));
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([
    { method: "POST", path: "/config/history/2/restore", ifMatch: "preview" },
  ]);
  expect(root.textContent).toContain("Restored.");
});

test("a config history preview without a current file version cannot be restored", async () => {
  const w = world((c) => {
    if (c.path === "/config/history") return HISTORY;
    if (c.path === "/config/history/2") {
      return { status: 200, body: { ...REVISION.body, now_hash: undefined } };
    }
    return undefined;
  });
  const { root } = await w.config();
  await press(buttonIn(root, "Review"));
  expect(hasButton(root, "Restore")).toBe(false);
  expect(root.textContent).toContain("Could not verify the current version of the file.");
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([]);
});

const KINDS = {
  status: 200,
  body: {
    entries: [
      {
        id: 7,
        kind: "appearance",
        at: "2026-12-13T11:10:00Z",
        by: "panel",
        why: "changed mode",
        hash: "a7",
        sections: ["mode"],
        current: true,
      },
      {
        id: 6,
        kind: "appearance",
        at: "2026-12-13T11:00:00Z",
        by: "core",
        why: "as it was before the next change",
        hash: "a6",
        current: false,
      },
      {
        id: 5,
        kind: "account",
        account: "work-max",
        at: "2026-12-13T10:50:00Z",
        by: "cli",
        why: "changed priority",
        hash: "w5",
        sections: ["priority"],
        current: true,
      },
      {
        id: 4,
        kind: "account",
        account: "work-max",
        at: "2026-12-13T10:40:00Z",
        by: "core",
        why: "as it was before the next change",
        hash: "w4",
        current: false,
      },
      {
        id: 3,
        kind: "account",
        account: "old-seat",
        at: "2026-12-13T10:30:00Z",
        by: "panel",
        why: "changed label",
        hash: "o3",
        current: false,
      },
      {
        id: 2,
        kind: "config",
        at: "2026-12-13T10:20:00Z",
        by: "start",
        why: "start",
        hash: "c2",
        current: true,
      },
    ],
  },
};

test("the history lists account and appearance changes beside the file's and puts them back with what it read", async () => {
  const w = world((c) => {
    if (c.method === "GET" && c.path === "/config/history") return KINDS;
    if (c.method === "GET" && c.path === "/config/history/4") {
      return {
        status: 200,
        body: {
          ...KINDS.body.entries[3],
          format: "json",
          content: '{\n  "priority": 10\n}\n',
          now: '{\n  "priority": 7\n}\n',
          now_hash: "w5",
        },
      };
    }
    if (c.method === "POST" && c.path === "/config/history/4/restore") {
      return {
        status: 200,
        body: {
          restored: 4,
          kind: "account",
          account: "work-max",
          changed: true,
          notes: ["header X-Key held a secret that is not there now, so it stays out"],
        },
      };
    }
    if (c.method === "GET" && c.path === "/config/history/6") {
      return {
        status: 200,
        body: {
          ...KINDS.body.entries[1],
          format: "json",
          content: "{}\n",
          now: '{\n  "mode": "dark"\n}\n',
          now_hash: "a7",
        },
      };
    }
    if (c.method === "POST" && c.path === "/config/history/6/restore") {
      return { status: 200, body: { restored: 6, kind: "appearance", changed: true } };
    }
    if (c.method === "GET" && c.path === "/config/history/3") {
      return {
        status: 200,
        body: { ...KINDS.body.entries[4], format: "json", content: "{}\n", now: "", gone: true },
      };
    }
    return undefined;
  });
  const { root } = await w.config();
  expect(revisionRow(root, 7).textContent).toContain("Appearance");
  expect(revisionRow(root, 5).textContent).toContain("Account work-max");
  expect(revisionRow(root, 5).textContent).not.toContain("changed priority · changed priority");
  expect(revisionRow(root, 2).textContent).toContain("Config file");
  expect(root.textContent).not.toContain("each signed-in account's settings and of the appearance");
  await openInfo(root, "History");
  expect(root.textContent).toContain("each signed-in account's settings and of the appearance");

  await press(buttonIn(revisionRow(root, 4), "Review"));
  let shown = dialog(root) as FakeNode;
  expect(shown.textContent).toContain("Its sign-in, keys and other secrets stay as they are now.");
  await press(buttonIn(shown, "Restore"));
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([
    { method: "POST", path: "/config/history/4/restore", ifMatch: "w5" },
  ]);
  expect(root.textContent).toContain(
    "Restored. header X-Key held a secret that is not there now, so it stays out",
  );
  expect(w.themeRefreshes.n).toBe(0);

  await press(buttonIn(revisionRow(root, 6), "Review"));
  shown = dialog(root) as FakeNode;
  expect(shown.textContent).toContain("The appearance goes back to this.");
  await press(buttonIn(shown, "Restore"));
  expect(w.calls.filter((c) => c.method === "POST").map((c) => [c.path, c.ifMatch])).toEqual([
    ["/config/history/4/restore", "w5"],
    ["/config/history/6/restore", "a7"],
  ]);
  expect(w.themeRefreshes.n).toBe(1);

  await press(buttonIn(revisionRow(root, 3), "Review"));
  shown = dialog(root) as FakeNode;
  expect(shown.textContent).toContain(
    "This account was removed after this version was kept, or is set in the config file now",
  );
  expect(buttonIn(shown, "Restore").disabled).toBe(true);
});
