import { expect, test } from "bun:test";
import { h } from "preact";
import { renderToString } from "preact-render-to-string";
import type { Account } from "../kit/api";
import { AccountSettings } from "../kit/pages/accountSettings";
import {
  accountChange,
  codexWebSocketsOn,
  draftOf,
  reviewDraft,
  servedNames,
} from "../kit/pages/accountSettings.helpers";
import { PrivacyContext, privacyMasks } from "../kit/privacy";

const account = (settingsJSON: string, inexact?: boolean): Account => ({
  id: "a",
  source: "login",
  state: "active",
  refreshable: false,
  settings: JSON.parse(settingsJSON),
  ...(inexact ? { settings_inexact: true } : {}),
});

test("editing another field preserves imported integers the browser cannot represent", () => {
  const large = Number("9223372036854775807");
  const a = {
    ...account("{}"),
    priority: -large,
    weight: large,
    request_retry: large,
    max_concurrency: large,
  };
  const draft = draftOf(a);
  expect(accountChange(a, { ...draft, prefix: "work" })).toEqual({ change: { prefix: "work" } });
  expect(draft.priority).toStartWith("≈");
  expect(renderToString(h(AccountSettings, { account: a }))).toContain(draft.priority);
  for (const field of ["priority", "weight", "retryCount", "maxConcurrency"] as const) {
    expect(accountChange(a, { ...draft, [field]: String(large) })).toEqual({ invalid: field });
  }
  expect(accountChange(a, { ...draft, priority: "7" })).toEqual({ change: { priority: 7 } });
  expect(accountChange(a, { ...draft, priority: "" })).toEqual({ change: { priority: null } });
});

test("a number the browser cannot keep exactly is refused, not changed", () => {
  const a = account(`{"base_url":"https://one.example"}`);
  for (const n of ["9007199254740993", "1e-400", "1e400", "0.10000000000000001"]) {
    const d = { ...draftOf(a), settings: `{"base_url":"https://one.example","n":${n}}` };
    expect(accountChange(a, d)).toEqual({ invalid: "settingsNumber" });
  }
  for (const [n, kept] of [
    ["1.0", 1],
    ["0.1", 0.1],
    ["-0", -0],
    ["2e3", 2000],
    ["9007199254740991", 9007199254740991],
  ] as const) {
    const d = { ...draftOf(a), settings: `{"base_url":"https://one.example","n":${n}}` };
    expect(accountChange(a, d)).toEqual({
      change: { settings: { base_url: "https://one.example", n: kept } },
    });
  }
  const d = { ...draftOf(a), settings: `{"base_url":"https://one.example","s":"9007199254740993"}` };
  expect(accountChange(a, d)).toEqual({
    change: { settings: { base_url: "https://one.example", s: "9007199254740993" } },
  });
});

test("settings holding a number the browser did not keep cannot be edited here", () => {
  for (const stored of [
    `{"big":9007199254740993}`,
    `{"huge":1e400}`,
    `{"n":0.10000000000000001}`,
    `{"tiny":1e-400}`,
  ]) {
    const a = account(stored, true);
    expect(accountChange(a, { ...draftOf(a), priority: "5" })).toEqual({ change: { priority: 5 } });
    const edited = { ...draftOf(a), settings: draftOf(a).settings.replace("{", `{"websockets": true,`) };
    expect(accountChange(a, edited)).toEqual({ invalid: "settingsNumber" });
  }
  const a = account(`{"big":9007199254740994}`);
  const edited = { ...draftOf(a), settings: draftOf(a).settings.replace("{", `{"websockets": true,`) };
  expect(accountChange(a, edited)).toEqual({
    change: { settings: { websockets: true, big: 9007199254740994 } },
  });
});

test("an account set in the settings file sends its edited settings", () => {
  const a: Account = { ...account(`{"base_url":"https://one.example"}`), source: "config" };
  expect(accountChange(a, draftOf(a))).toEqual({ change: {} });
  const d = { ...draftOf(a), settings: `{"base_url":"https://two.example"}` };
  expect(accountChange(a, d)).toEqual({ change: { settings: { base_url: "https://two.example" } } });
});

const proxied = (proxy?: string): Account => ({
  id: "a",
  source: "login",
  state: "active",
  refreshable: false,
  ...(proxy === undefined ? {} : { proxy_url: proxy }),
});

test("the proxy URL as core shows it is not sent back, so the stored password stays", () => {
  const a = proxied("socks5://redacted@proxy.example:1080");
  expect(draftOf(a).proxyUrl).toBe("socks5://redacted@proxy.example:1080");
  expect(accountChange(a, draftOf(a))).toEqual({ change: {} });
  expect(accountChange(a, { ...draftOf(a), priority: "5" })).toEqual({ change: { priority: 5 } });
  expect(accountChange(a, { ...draftOf(a), proxyUrl: "  socks5://redacted@proxy.example:1080 " })).toEqual({
    change: {},
  });
});

test("a typed proxy URL is sent trimmed, and clearing the field sets the default", () => {
  const none = proxied();
  expect(draftOf(none).proxyUrl).toBe("");
  expect(accountChange(none, { ...draftOf(none), proxyUrl: " http://u:p@proxy.example:3128 " })).toEqual({
    change: { proxy_url: "http://u:p@proxy.example:3128" },
  });
  expect(accountChange(none, { ...draftOf(none), proxyUrl: "direct" })).toEqual({
    change: { proxy_url: "direct" },
  });
  const set = proxied("http://redacted@proxy.example:3128");
  expect(accountChange(set, { ...draftOf(set), proxyUrl: "" })).toEqual({ change: { proxy_url: null } });
  expect(accountChange(set, { ...draftOf(set), proxyUrl: "   " })).toEqual({ change: { proxy_url: null } });
  expect(accountChange(none, { ...draftOf(none), proxyUrl: "  " })).toEqual({ change: {} });
});

const placeholder = "pluxy-redacted-0123456789abcdef01234567";
const headed = (headers?: Record<string, string>): Account => ({
  id: "a",
  source: "login",
  state: "active",
  refreshable: false,
  ...(headers === undefined ? {} : { headers }),
});
const shown = { Authorization: placeholder, "X-Title": "pluxy" };

test("headers as core shows them are not sent back, so the stored secret stays", () => {
  const a = headed(shown);
  expect(JSON.parse(draftOf(a).headers)).toEqual(shown);
  expect(draftOf(a).headers).toContain(placeholder);
  expect(accountChange(a, draftOf(a))).toEqual({ change: {} });
  expect(accountChange(a, { ...draftOf(a), priority: "5" })).toEqual({ change: { priority: 5 } });
  expect(
    accountChange(a, { ...draftOf(a), headers: `{"X-Title":"pluxy",\n "Authorization": "${placeholder}"}` }),
  ).toEqual({ change: {} });
});

test("edited headers go whole, an untouched secret as its placeholder", () => {
  const a = headed(shown);
  const edited = `{"Authorization": "${placeholder}", "X-Title": "other", "X-New": "1"}`;
  expect(accountChange(a, { ...draftOf(a), headers: edited })).toEqual({
    change: { headers: { Authorization: placeholder, "X-Title": "other", "X-New": "1" } },
  });
  expect(accountChange(a, { ...draftOf(a), headers: `{"Authorization": "sk-new-value"}` })).toEqual({
    change: { headers: { Authorization: "sk-new-value" } },
  });
  const none = headed();
  expect(draftOf(none).headers).toBe("");
  expect(accountChange(none, { ...draftOf(none), headers: `{"X-Title": "pluxy"}` })).toEqual({
    change: { headers: { "X-Title": "pluxy" } },
  });
});

test("removing all headers sends null, and an empty field on an account without headers is no change", () => {
  const a = headed(shown);
  for (const text of ["", "  ", "{}", " {\n} "]) {
    expect(accountChange(a, { ...draftOf(a), headers: text })).toEqual({ change: { headers: null } });
  }
  const none = headed();
  for (const text of ["  ", "{}"]) {
    expect(accountChange(none, { ...draftOf(none), headers: text })).toEqual({ change: {} });
  }
});

test("headers that are not a JSON object of text values are refused", () => {
  const a = headed(shown);
  const bad = (text: string) => accountChange(a, { ...draftOf(a), headers: text });
  expect(bad("{")).toEqual({ invalid: "headersJson" });
  expect(bad(`["X-Title"]`)).toEqual({ invalid: "headersObject" });
  expect(bad("null")).toEqual({ invalid: "headersObject" });
  expect(bad(`"X-Title: pluxy"`)).toEqual({ invalid: "headersObject" });
  expect(bad(`{"X-Title": 1}`)).toEqual({ invalid: "headersValue" });
  expect(bad(`{"X-Title": null}`)).toEqual({ invalid: "headersValue" });
});

test("Proxy URL and Custom headers show as core sends them, and an untouched form sends them back unchanged", () => {
  const a: Account = {
    id: "a",
    source: "login",
    state: "active",
    refreshable: false,
    proxy_url: "socks5://redacted@proxy.example:1080",
    headers: { Authorization: "pluxy-redacted-0123456789abcdef01234567", "X-Title": "pluxy" },
  };
  const html = renderToString(h(AccountSettings, { account: a }));
  expect(html).toContain("Proxy URL (proxy_url)");
  expect(html).toContain("socks5://redacted@proxy.example:1080");
  expect(html).toContain("Custom headers (headers)");
  expect(html).toContain("Authorization: pluxy-redacted-0123456789abcdef01234567");
  expect(html).toContain("X-Title: pluxy");
  expect(accountChange(a, { ...draftOf(a), priority: "4" })).toEqual({ change: { priority: 4 } });
  const d = { ...draftOf(a), headers: JSON.stringify({ ...a.headers, "X-Title": "two" }) };
  expect(accountChange(a, d)).toEqual({
    change: { headers: { Authorization: "pluxy-redacted-0123456789abcdef01234567", "X-Title": "two" } },
  });
});

test("privacy mode masks a user name in Proxy URL, an address in Custom headers and the owner in the model rows", () => {
  const a: Account = {
    id: "a",
    label: "alice.smith@example.com",
    source: "login",
    state: "active",
    refreshable: false,
    proxy_url: "socks5://alice.smith:redacted@proxy.example:1080",
    headers: { "X-User": "alice.smith@example.com", "X-Title": "pluxy" },
    models: [{ name: "ft:alice.smith@example.com:custom", alias: "mine" }],
    excluded_models: ["alice.smith@example.com-*"],
  };
  const shown = (on: boolean) =>
    renderToString(
      h(PrivacyContext.Provider, { value: privacyMasks(on) }, h(AccountSettings, { account: a })),
    );
  expect(shown(false)).toContain("socks5://alice.smith:redacted@proxy.example:1080");
  expect(shown(false)).toContain("X-User: alice.smith@example.com");
  const on = shown(true);
  expect(on).not.toContain("alice.smith");
  expect(on).toContain("socks5://***@proxy.example:1080");
  expect(on).toContain("X-User: al***@e***.com");
  expect(on).toContain("X-Title: pluxy");
});

const plain: Account = { id: "a", source: "login", state: "active", refreshable: false };
const row = (name: string, alias = "", more: { display_name?: string; force_mapping?: boolean } = {}) => ({
  name,
  alias,
  display_name: more.display_name ?? "",
  force_mapping: more.force_mapping ?? false,
});

test("two models under one alias are a pool: both entries are sent, and the summary shows one name with its members", () => {
  const d = { ...draftOf(plain), models: [row("glm-5", "fast"), row(" kimi-k2.5 ", "fast"), row("opus")] };
  expect(accountChange(plain, d)).toEqual({
    change: {
      models: [{ name: "glm-5", alias: "fast" }, { name: "kimi-k2.5", alias: "fast" }, { name: "opus" }],
    },
  });
  expect(servedNames(d.models)).toEqual([
    { name: "fast", members: ["glm-5", "kimi-k2.5"], inReplies: false, displayNames: [] },
    { name: "opus", members: ["opus"], inReplies: false, displayNames: [] },
  ]);
  const pooled: Account = {
    ...plain,
    models: [
      { name: "glm-5", alias: "fast" },
      { name: "kimi-k2.5", alias: "fast", force_mapping: true },
    ],
  };
  expect(renderToString(h(AccountSettings, { account: pooled }))).toContain(
    "glm-5 + kimi-k2.5 → fast (pool, shown in replies)",
  );
});

test("the summary gives each model's display name", () => {
  const named: Account = {
    ...plain,
    models: [
      { name: "alpha-model", alias: "shown", display_name: "Shown Model" },
      { name: "alpha-model", alias: "plain" },
      { name: "glm-5", alias: "fast", display_name: "Fast" },
      { name: "kimi-k2.5", alias: "fast", force_mapping: true },
    ],
    model_alias: [{ name: "opus", alias: "big", display_name: "Big One" }],
  };
  const html = renderToString(h(AccountSettings, { account: named }));
  expect(html).toContain("alpha-model → shown (display name “Shown Model”)");
  expect(html).toContain("alpha-model → plain,");
  expect(html).toContain("glm-5 + kimi-k2.5 → fast (pool, display name “Fast”, shown in replies)");
  expect(html).toContain("opus → big (display name “Big One”)");
});

test("a model listed twice under one name and a model with no name are refused; a model under its own name and an alias of it is a pool", () => {
  const twice = { ...draftOf(plain), models: [row("glm-5", "fast"), row("glm-5 ", " fast")] };
  expect(accountChange(plain, twice)).toEqual({
    invalid: "modelsRepeated",
    about: { model: "glm-5", name: "fast" },
  });
  const bare = { ...draftOf(plain), models: [row("glm-5"), row("glm-5")] };
  expect(accountChange(plain, bare)).toEqual({
    invalid: "modelsRepeated",
    about: { model: "glm-5", name: "glm-5" },
  });
  expect(accountChange(plain, { ...draftOf(plain), models: [row("", "fast")] })).toEqual({
    invalid: "models",
  });
  expect(
    accountChange(plain, { ...draftOf(plain), models: [row("", "", { display_name: "Fast" })] }),
  ).toEqual({
    invalid: "models",
  });
  const sameNameTwoWays = { ...draftOf(plain), models: [row("glm-5"), row("kimi-k2.5", "glm-5")] };
  expect(accountChange(plain, sameNameTwoWays)).toEqual({
    change: { models: [{ name: "glm-5" }, { name: "kimi-k2.5", alias: "glm-5" }] },
  });
  expect(accountChange(plain, { ...draftOf(plain), models: [row(""), row(" ")] })).toEqual({ change: {} });
});

test("Show this name in replies and the display name go on models and alias entries, and a saved entry opens as saved", () => {
  const d = {
    ...draftOf(plain),
    models: [
      row("glm-5", "fast", { force_mapping: true, display_name: " Fast " }),
      row("opus", "", { force_mapping: true }),
    ],
    aliases: [{ name: "opus", alias: "big", display_name: "", fork: true, force_mapping: true }],
  };
  expect(accountChange(plain, d)).toEqual({
    change: {
      models: [
        { name: "glm-5", alias: "fast", force_mapping: true, display_name: "Fast" },
        { name: "opus", force_mapping: true },
      ],
      model_alias: [{ name: "opus", alias: "big", fork: true, force_mapping: true }],
    },
  });
  const saved: Account = {
    ...plain,
    models: [
      { name: "glm-5", alias: "fast", force_mapping: true, display_name: "Fast" },
      { name: "opus", force_mapping: true },
    ],
    model_alias: [{ name: "opus", alias: "big", fork: true, force_mapping: true }],
  };
  expect(accountChange(saved, draftOf(saved))).toEqual({ change: {} });
  expect(draftOf(saved).models[0]).toEqual(
    row("glm-5", "fast", { force_mapping: true, display_name: "Fast" }),
  );
  expect(draftOf(saved).aliases[0]?.force_mapping).toBe(true);
});

test("hidden patterns are sent trimmed without empty rows, none is null, and * shows as every model", () => {
  const a: Account = { ...plain, excluded_models: ["x-*"] };
  expect(accountChange(a, { ...draftOf(a), excluded: [" x-* ", "", "*"] })).toEqual({
    change: { excluded_models: ["x-*", "*"] },
  });
  expect(accountChange(a, { ...draftOf(a), excluded: [""] })).toEqual({ change: { excluded_models: null } });
  const all: Account = { ...plain, excluded_models: ["*"] };
  expect(renderToString(h(AccountSettings, { account: all }))).toContain("* (every model)");
});

test("the Codex WebSocket switch reads on for OpenAI's own hosts unless turned off", () => {
  for (const [settings, on] of [
    [null, true],
    [{}, true],
    [{ base_url: "https://chatgpt.com/backend-api/codex" }, true],
    [{ base_url: "https://API.openai.com/v1" }, true],
    [{ base_url: "https://relay.example.com/v1" }, false],
    [{ base_url: "not a url" }, false],
    [{ websockets: false }, false],
    [{ base_url: "https://relay.example.com/v1", websockets: true }, true],
  ] as const) {
    expect(codexWebSocketsOn(settings)).toBe(on);
  }
});

test("paid usage starts off on supported sign-ins and is absent on unrelated accounts", () => {
  const summary = (more: Partial<Account>) =>
    renderToString(h(AccountSettings, { account: { ...plain, ...more } }));
  for (const extension of ["pluxy/claude", "pluxy/codex", "pluxy/xai"]) {
    expect(summary({ kind: "oauth", extension })).toMatch(/spend_paid_usage.*>Off</);
    expect(summary({ kind: "api_key", extension })).not.toContain("spend_paid_usage");
  }
  expect(summary({ kind: "oauth", extension: "pluxy/gemini" })).not.toContain("spend_paid_usage");
  expect(summary({ spend_paid_usage: true })).toMatch(/spend_paid_usage.*>On</);
});

test("spend_paid_usage is a switch that is written only when it changes", () => {
  const a = account(`{}`);
  expect(draftOf(a).spendPaidUsage).toBe(false);
  expect(accountChange(a, { ...draftOf(a), spendPaidUsage: true })).toEqual({
    change: { spend_paid_usage: true },
  });
  const on = { ...a, spend_paid_usage: true };
  expect(draftOf(on).spendPaidUsage).toBe(true);
  expect(accountChange(on, draftOf(on))).toEqual({ change: {} });
  expect(accountChange(on, { ...draftOf(on), spendPaidUsage: false })).toEqual({
    change: { spend_paid_usage: false },
  });
});

test("request_retry is Inherit or a whole number, and is written only when it changes", () => {
  const a = account(`{}`);
  expect(draftOf(a)).toMatchObject({ retry: "inherit", retryCount: "" });
  expect(accountChange(a, draftOf(a))).toEqual({ change: {} });
  expect(accountChange(a, { ...draftOf(a), retry: "custom", retryCount: "0" })).toEqual({
    change: { request_retry: 0 },
  });
  expect(accountChange(a, { ...draftOf(a), retry: "custom", retryCount: " 3 " })).toEqual({
    change: { request_retry: 3 },
  });
  for (const bad of ["", "-1", "1.5", "two"]) {
    expect(accountChange(a, { ...draftOf(a), retry: "custom", retryCount: bad })).toEqual({
      invalid: "retryCount",
    });
  }
  const set = { ...a, request_retry: 2 };
  expect(draftOf(set)).toMatchObject({ retry: "custom", retryCount: "2" });
  expect(accountChange(set, draftOf(set))).toEqual({ change: {} });
  expect(accountChange(set, { ...draftOf(set), retry: "inherit" })).toEqual({
    change: { request_retry: null },
  });
});

test("an account's summary names request_retry in plain words, as Routing does", () => {
  const shown = renderToString(h(AccountSettings, { account: { ...plain, request_retry: 2 } }));
  expect(shown).toContain("Extra rounds when every account fails");
  expect(shown).not.toContain("Credential request retries");
});

test("a change of address asks for the key again, and sends it with the change", () => {
  const a: Account = { ...account(`{"base_url":"https://one.example/v1"}`), kind: "api_key" };
  const moved = { ...draftOf(a), settings: `{"base_url":"https://two.example/v1"}` };
  expect(accountChange(a, moved)).toEqual({ invalid: "apiKey" });
  expect(accountChange(a, { ...moved, apiKey: "  sk-new  " })).toEqual({
    change: { settings: { base_url: "https://two.example/v1" }, api_key: "sk-new" },
  });
  const latest = { ...a, proxy_url: "http://proxy.example:3128" };
  expect(accountChange(a, { ...moved, apiKey: crypto.randomUUID() }, latest)).toEqual({
    invalid: "conflict",
  });
  expect(accountChange(a, { ...draftOf(a), proxyUrl: "http://proxy.example:3128" })).toEqual({
    invalid: "apiKey",
  });
});

test("clearing the same fields in two drafts leaves no conflicting choices", () => {
  const opened = { ...account("{}"), prefix: "work", priority: 9, weight: 3 };
  const current = account("{}");
  const draft = draftOf(current);
  const edit = accountChange(opened, draft);
  if (edit.invalid) throw new Error(edit.invalid);
  const review = reviewDraft(opened, current, draft, edit.change, {});
  expect(review.both).toEqual([]);
  expect(accountChange(current, review.next)).toEqual({ change: {} });
});

test("reviewing an address change clears the key and keeps a custom retry count together", () => {
  const a = { ...account("{}"), kind: "api_key", settings_revision: "first" };
  const draft = {
    ...draftOf(a),
    apiKey: crypto.randomUUID(),
    proxyUrl: "https://proxy.example",
    retry: "custom" as const,
    retryCount: "3",
  };
  const edit = accountChange(a, draft);
  if (edit.invalid) throw new Error(edit.invalid);
  const current = { ...a, settings_revision: "second", request_retry: 1 };
  const { next } = reviewDraft(a, current, draft, edit.change, { retry: "mine" });
  expect(accountChange(current, next)).toEqual({ invalid: "apiKey" });
  const apiKey = crypto.randomUUID();
  expect(accountChange(current, { ...next, apiKey })).toEqual({
    change: {
      settings_revision: "second",
      api_key: apiKey,
      proxy_url: "https://proxy.example",
      request_retry: 3,
    },
  });
});

test("a change that keeps the address does not ask for the key", () => {
  const a: Account = { ...account(`{"base_url":"https://one.example/v1"}`), kind: "api_key" };
  const same = { ...draftOf(a), settings: `{"base_url":"https://ONE.example:443/v2"}`, apiKey: "ignored" };
  expect(accountChange(a, same)).toEqual({
    change: { settings: { base_url: "https://ONE.example:443/v2" } },
  });
});

test("an account that does not keep an API key does not ask for one", () => {
  const moved = { settings: `{"base_url":"https://two.example/v1"}` };
  const oauth: Account = { ...account(`{"base_url":"https://one.example/v1"}`), kind: "oauth" };
  expect(accountChange(oauth, { ...draftOf(oauth), ...moved })).toEqual({
    change: { settings: { base_url: "https://two.example/v1" } },
  });
  const config: Account = {
    ...account(`{"base_url":"https://one.example/v1"}`),
    kind: "api_key",
    source: "config",
  };
  expect(accountChange(config, { ...draftOf(config), ...moved })).toEqual({
    change: { settings: { base_url: "https://two.example/v1" } },
  });
});

test("an address with no host is compared as it was written", () => {
  const a: Account = {
    ...account(`{"base_url":"https://one.example/v1"}`),
    kind: "api_key",
    proxy_url: "unix:/run/a.sock",
  };
  expect(accountChange(a, { ...draftOf(a), proxyUrl: "unix:/run/b.sock" })).toEqual({ invalid: "apiKey" });
  expect(accountChange(a, { ...draftOf(a), proxyUrl: "unix:/run/a.sock", priority: "2" })).toEqual({
    change: { priority: 2 },
  });
});
