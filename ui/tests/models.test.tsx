import { afterEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import { api, type ServedModel } from "../kit/api";
import type { ConfigDocument } from "../kit/api/config";
import type { CoreSettings } from "../kit/api/settings";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { ModelsPage } from "../kit/pages/models";
import {
  buildModelNamesPatch,
  buildPayloadRule,
  channelOf,
  extraConditionCount,
  flattenPayloadRules,
  formatPayloadValue,
  matchesPattern,
  modelNamesSummary,
  parsePayloadValue,
  payloadRuleSummary,
  removePayloadRule,
  savePayloadRule,
} from "../kit/pages/models.helpers";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";
import { RefreshFrame } from "./refreshFrame";
import { SETTINGS_SCHEMA } from "./settingsSchema";

const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
  jest.useRealTimers();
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

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(
  opts: {
    settings?: Partial<CoreSettings>;
    models?: ServedModel[];
    packages?: { id: string; kinds?: string[] }[];
    format?: ConfigDocument["format"];
    hash?: boolean;
    privacy?: boolean;
    answer?: (call: Call) => Reply<unknown> | Promise<Reply<unknown> | undefined> | undefined;
  } = {},
) {
  const calls: Call[] = [];
  const withHash = opts.hash ?? true;
  let revision = 1;
  const hashOf = (n: number) => `sha256:${n}`;
  let current: CoreSettings = structuredClone({
    ...SETTINGS,
    ...opts.settings,
    ...(withHash ? { hash: hashOf(revision) } : {}),
  });
  const format = opts.format ?? "json";
  const served = opts.models ?? [];
  const host = {
    address: "http://127.0.0.1:8317",
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      const call = { method, path, body };
      calls.push(call);
      const own = await opts.answer?.(call);
      if (own) return own;
      if (method === "GET" && path === "/settings") return { status: 200, body: structuredClone(current) };
      if (method === "PATCH" && path === "/settings") {
        const patch = body as Partial<CoreSettings> & { base_hash?: string };
        if (patch.base_hash !== undefined && patch.base_hash !== current.hash) {
          return {
            status: 409,
            error: { code: "conflict", message: "settings changed since you read them" },
          };
        }
        if (patch.extensions) {
          current = { ...current, extensions: { ...current.extensions, ...patch.extensions } };
        }
        if ("payload" in patch) {
          current = { ...current, payload: patch.payload };
        }
        if (patch.token_count_estimate !== undefined) {
          current = { ...current, token_count_estimate: patch.token_count_estimate };
        }
        if (withHash) {
          revision++;
          current = { ...current, hash: hashOf(revision) };
        }
        return { status: 200, body: structuredClone(current) };
      }
      if (method === "GET" && path === "/config")
        return { status: 200, body: { format, hash: "h1", content: "{}\n" } };
      if (method === "GET" && path === "/status")
        return {
          status: 200,
          body: {
            safe_mode: false,
            desired: { revision: 1, at: "2026-12-01T00:00:00Z" },
            active: { revision: 1, at: "2026-12-01T00:00:00Z" },
            extensions: [],
            version: "dev",
            commit: "unknown",
            built: "unknown",
          },
        };
      if (method === "GET" && path === "/models") return { status: 200, body: { models: served } };
      if (method === "GET" && path === "/packages")
        return { status: 200, body: { packages: opts.packages ?? [] } };
      if (method === "GET" && path === "/accounts") return { status: 200, body: { accounts: [] } };
      return { status: 404, error: { code: "not_found", message: "no such call" } };
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set<Feature>(),
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const mount = async () => {
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={privacyMasks(opts.privacy ?? false)}>
          <RefreshFrame>
            <ModelsPage />
          </RefreshFrame>
        </PrivacyContext.Provider>
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  return {
    calls,
    patches: () => calls.filter((c) => c.method === "PATCH" && c.path === "/settings").map((c) => c.body),
    settings: () => structuredClone(current),
    setSettings: (next: Partial<CoreSettings>) => {
      if (withHash) revision++;
      current = structuredClone({
        ...current,
        ...next,
        ...(withHash ? { hash: hashOf(revision) } : {}),
      });
    },
    mount,
  };
}

const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;
const must = <T,>(value: T | undefined, what = "item"): T => {
  if (value === undefined) throw new Error(`missing ${what}`);
  return value;
};
const descend = (n: FakeNode): FakeNode[] => [n, ...n.childNodes.flatMap(descend)];
const rowByName = (root: FakeNode, name: string) => {
  const found = descend(root).find(
    (n) =>
      attr(n, "data-part") === "setting-row" &&
      descend(n).some((c) => attr(c, "class") === "setting-name" && c.textContent === name),
  );
  if (!found) throw new Error(`no row ${name}`);
  return found;
};
const buttonByText = (root: FakeNode, text: string) => {
  const found = all(root, "button").find((b) => b.textContent === text);
  if (!found) throw new Error(`no button ${text}`);
  return found;
};
const buttonByLabel = (root: FakeNode, label: string) => {
  const found = all(root, "button").find((b) => attr(b, "aria-label") === label);
  if (!found) throw new Error(`no button with aria-label ${label}`);
  return found;
};
const inputByLabel = (root: FakeNode, label: string) => {
  const found = all(root, "input").find((i) => attr(i, "aria-label") === label);
  if (!found) throw new Error(`no input ${label}`);
  return found;
};
const comboByLabel = (root: FakeNode, label: string) => {
  const found = all(root, "button").find(
    (b) => attr(b, "role") === "combobox" && attr(b, "aria-label") === label,
  );
  if (!found) throw new Error(`no combobox ${label}`);
  return found;
};
const badgeTexts = (row: FakeNode) =>
  descend(row)
    .filter((n) => attr(n, "class") === "models-badge")
    .map((n) => n.textContent);
const accountChips = (group: FakeNode) =>
  descend(group)
    .filter((n) => attr(n, "data-part") === "model-accounts")
    .flatMap((list) => all(list, "li"))
    .map((li) => ({ text: li.textContent, title: attr(li, "title") }));
const checkboxesLabelled = (root: FakeNode, text: string) =>
  all(root, "label")
    .filter((l) => l.textContent === text)
    .flatMap((l) => all(l, "input").filter((i) => attr(i, "type") === "checkbox"));
const isDisabled = (n: FakeNode) => Boolean((n as unknown as { disabled?: boolean }).disabled);

const press = async (btn: FakeNode) => {
  await act(async () => {
    btn.dispatchEvent(new Event("click", { bubbles: true }));
  });
  await settle();
};
const typeIn = async (input: FakeNode, value: string) => {
  await act(async () => {
    input.value = value;
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const flip = async (input: FakeNode, checked: boolean) => {
  await act(async () => {
    input.checked = checked;
    input.dispatchEvent(new Event("change", { bubbles: true }));
  });
};

test("helpers: channelOf mirrors host Channel", () => {
  expect(channelOf("pluxy/claude")).toBe("claude");
  expect(channelOf("pluxy/openai-compatible")).toBe("openai");
  expect(channelOf("acme/my-provider")).toBe("my-provider");
  expect(channelOf("gemini")).toBe("gemini");
});

test("helpers: summaries for model names and payload rules", () => {
  const labels = {
    renamed: (n: number) => `${n} renamed`,
    inReplies: (n: number) => `${n} renamed in replies`,
    hidden: (n: number) => `${n} hidden`,
    hiddenAll: "Every model hidden",
    none: "Nothing changed",
  };
  expect(modelNamesSummary(undefined, labels)).toBe("Nothing changed");
  expect(modelNamesSummary({ model_alias: [], excluded_models: [] }, labels)).toBe("Nothing changed");
  expect(
    modelNamesSummary(
      {
        model_alias: [
          { name: "a", alias: "b" },
          { name: "c", alias: "d" },
        ],
        excluded_models: ["*-preview"],
      },
      labels,
    ),
  ).toBe("2 renamed · 1 hidden");

  const flat = flattenPayloadRules({
    default: [
      {
        models: [{ name: "claude-*", protocol: "claude" }, { name: "gemini-2.5-pro" }],
        params: { "thinking.budget_tokens": 8192, temperature: 0.5 },
      },
    ],
    filter: [{ models: [{ name: "gpt-*" }], params: ["metadata"] }],
  });
  expect(flat).toHaveLength(2);
  expect(payloadRuleSummary(must(flat[0]), (ch) => (ch === "claude" ? "Claude" : ch))).toBe(
    "for claude-* on Claude, gemini-2.5-pro · thinking.budget_tokens = 8192, temperature = 0.5",
  );
  expect(payloadRuleSummary(must(flat[1]), (ch) => ch)).toBe("for gpt-* · metadata");
  const longVal = "a".repeat(45);
  const longFlat = flattenPayloadRules({
    override: [{ models: [{ name: "gpt-*" }], params: { prompt: longVal } }],
  });
  expect(payloadRuleSummary(must(longFlat[0]), (ch) => ch)).toBe(`for gpt-* · prompt = ${"a".repeat(40)}…`);
});

test("helpers: JSON-or-text value parsing and formatting", () => {
  expect(parsePayloadValue("8192", false)).toBe(8192);
  expect(parsePayloadValue("true", false)).toBe(true);
  expect(parsePayloadValue("false", false)).toBe(false);
  expect(parsePayloadValue("null", false)).toBeNull();
  expect(parsePayloadValue('"hello"', false)).toBe("hello");
  expect(parsePayloadValue('{"type":"enabled"}', false)).toEqual({ type: "enabled" });
  expect(parsePayloadValue("[1,2]", false)).toEqual([1, 2]);
  expect(parsePayloadValue("high", false)).toBe("high");
  expect(parsePayloadValue('{"a": 1}', true)).toBe('{"a": 1}');

  expect(formatPayloadValue(8192, false)).toBe("8192");
  expect(formatPayloadValue("high", false)).toBe("high");
  expect(formatPayloadValue("8192", false)).toBe('"8192"');
  expect(formatPayloadValue('{"a": 1}', true)).toBe('{"a": 1}');
});

test("helpers: building PATCH bodies for model names and payload", () => {
  expect(
    buildModelNamesPatch(
      "pluxy/claude",
      [{ name: " claude-sonnet ", alias: " fast ", fork: true, display_name: "Fast", force_mapping: true }],
      [" *-preview ", ""],
    ),
  ).toEqual({
    "pluxy/claude": {
      model_alias: [
        { name: "claude-sonnet", alias: "fast", fork: true, display_name: "Fast", force_mapping: true },
      ],
      excluded_models: ["*-preview"],
    },
  });

  const extra = extraConditionCount({
    name: "claude-*",
    headers: { "X-Env": "dev" },
    "from-protocol": "openai",
    exist: ["thinking"],
  });
  expect(extra).toBe(3);

  const rule = buildPayloadRule(
    "override",
    [{ name: "claude-*", protocol: "claude", extra: {} }],
    [{ path: "temperature", value: "0.2" }],
  );
  const added = savePayloadRule(undefined, undefined, rule);
  expect(added).toEqual({
    override: [{ models: [{ name: "claude-*", protocol: "claude" }], params: { temperature: 0.2 } }],
  });
  expect(removePayloadRule(added, "override", 0)).toEqual({});
});

test("Model names: open editor, add rename keeping display_name, save PATCH body", async () => {
  const w = world({
    models: [
      { id: "claude-sonnet-4-5", upstream: "claude-sonnet-4-5", extension: "pluxy/claude", accounts: ["a1"] },
    ],
    settings: {
      extensions: {
        "pluxy/claude": {
          model_alias: [{ name: "claude-opus-4", alias: "opus", display_name: "Opus" }],
        },
      },
    },
  });
  const { root } = await w.mount();
  const claudeRow = rowByName(root, "Claude");
  expect(badgeTexts(claudeRow)).toEqual(["1 renamed"]);

  await press(buttonByText(claudeRow, "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  expect(dialog.textContent).toContain("Model names for Claude");
  expect(dialog.textContent).toContain("ModelNew name");
  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(true);

  await press(buttonByText(dialog, "Add a rename"));
  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(true);

  const modelInputs = all(dialog, "input").filter((i) => attr(i, "aria-label") === "Model");
  const newNameInputs = all(dialog, "input").filter((i) => attr(i, "aria-label") === "New name");
  const keepOld = checkboxesLabelled(dialog, "Keep the old name too");

  await typeIn(must(modelInputs[1]), "claude-sonnet-4-5");
  await typeIn(must(newNameInputs[1]), "sonnet");
  await flip(must(keepOld[1]), true);
  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(false);

  await press(buttonByText(dialog, "Save"));
  expect(w.patches()).toEqual([
    {
      extensions: {
        "pluxy/claude": {
          model_alias: [
            { name: "claude-opus-4", alias: "opus", display_name: "Opus" },
            { name: "claude-sonnet-4-5", alias: "sonnet", fork: true },
          ],
          excluded_models: [],
        },
      },
      base_hash: "sha256:1",
    },
  ]);
  expect(all(root, "dialog")).toHaveLength(0);
});

test("Model names: hidden patterns add and save", async () => {
  const w = world({
    models: [
      { id: "gemini-2.5-pro", upstream: "gemini-2.5-pro", extension: "pluxy/gemini", accounts: ["g1"] },
    ],
  });
  const { root } = await w.mount();
  const geminiRow = rowByName(root, "Gemini");
  expect(geminiRow.textContent).toBe("GeminiEdit");

  await press(buttonByText(geminiRow, "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  expect(dialog.textContent).toContain("* matches any text.");

  await press(buttonByText(dialog, "Add a model to hide"));
  expect(dialog.textContent).toContain("Pattern");
  const patternInput = inputByLabel(dialog, "Hidden model pattern");
  await typeIn(patternInput, "gemini-*-preview");
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toEqual([
    {
      extensions: {
        "pluxy/gemini": {
          model_alias: [],
          excluded_models: ["gemini-*-preview"],
        },
      },
      base_hash: "sha256:1",
    },
  ]);
});

test("Changes to requests: add a new payload rule with service channel and JSON-or-text values", async () => {
  const w = world({
    models: [
      { id: "claude-sonnet-4-5", upstream: "claude-sonnet-4-5", extension: "pluxy/claude", accounts: ["a1"] },
      { id: "gpt-4o", upstream: "gpt-4o", extension: "pluxy/openai-compatible", accounts: ["a2"] },
    ],
  });
  const { root } = await w.mount();
  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  expect(dialog.textContent).toContain("Change requests");
  expect(dialog.textContent).toContain("NameAI service");
  expect(dialog.textContent).toContain("FieldValue");
  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(true);

  await typeIn(inputByLabel(dialog, "Model pattern"), "claude-*");
  await press(comboByLabel(dialog, "AI service"));
  await press(
    must(all(dialog, "div").find((d) => attr(d, "role") === "option" && d.textContent === "Claude")),
  );
  expect(comboByLabel(dialog, "AI service").textContent).toBe("Claude");
  await typeIn(inputByLabel(dialog, "Field path"), "thinking.budget_tokens");
  await typeIn(inputByLabel(dialog, "Value"), "8192");
  await press(buttonByText(dialog, "Add a field"));

  const paths = all(dialog, "input").filter((i) => attr(i, "aria-label") === "Field path");
  const values = all(dialog, "input").filter((i) => attr(i, "aria-label") === "Value");
  await typeIn(must(paths[1]), "reasoning.effort");
  await typeIn(must(values[1]), "high");

  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(false);
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toEqual([
    {
      payload: {
        default: [
          {
            models: [{ name: "claude-*", protocol: "claude" }],
            params: { "thinking.budget_tokens": 8192, "reasoning.effort": "high" },
          },
        ],
      },
      base_hash: "sha256:1",
    },
  ]);
});

test("Changes to requests: remove rule with confirm (Keep cancels, Remove saves)", async () => {
  const w = world({
    settings: {
      payload: {
        override: [{ models: [{ name: "claude-*" }], params: { temperature: 0.3 } }],
      },
    },
  });
  const { root } = await w.mount();
  const ruleRow = rowByName(root, "Always set");
  expect(ruleRow.textContent).toContain("for claude-* · temperature = 0.3");

  await press(buttonByLabel(ruleRow, "Remove this rule"));
  expect(ruleRow.textContent).toContain("Remove this rule?");
  await press(buttonByText(ruleRow, "Keep"));
  expect(w.patches()).toHaveLength(0);

  await press(buttonByLabel(ruleRow, "Remove this rule"));
  await press(buttonByText(ruleRow, "Remove"));
  expect(w.patches()).toEqual([{ payload: {}, base_hash: "sha256:1" }]);
});

test("Changes to requests: raw rule sends raw text while unchanged and moves to the plain kind when its choice changes", async () => {
  const w = world({
    settings: {
      payload: {
        "default-raw": [{ models: [{ name: "claude-*" }], params: { thinking: '{"type":"enabled"}' } }],
      },
    },
  });
  const { root } = await w.mount();
  const rawRow = rowByName(root, "Fill in when missing (raw JSON)");
  await press(buttonByText(rawRow, "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  expect(dialog.textContent).toContain("Edit rule");
  expect(dialog.textContent).toContain("Values are raw JSON text.");

  await typeIn(inputByLabel(dialog, "Value"), '{"type":"enabled","budget_tokens":4096}');
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toEqual([
    {
      payload: {
        "default-raw": [
          {
            models: [{ name: "claude-*" }],
            params: { thinking: '{"type":"enabled","budget_tokens":4096}' },
          },
        ],
      },
      base_hash: "sha256:1",
    },
  ]);

  const rawRowAgain = rowByName(root, "Fill in when missing (raw JSON)");
  await press(buttonByText(rawRowAgain, "Edit"));
  const dialog2 = must(all(root, "dialog")[0], "dialog");
  const overrideRadio = must(
    all(dialog2, "input").find((i) => attr(i, "type") === "radio" && i.value === "override"),
    "override radio",
  );
  await flip(overrideRadio, true);
  expect(dialog2.textContent).not.toContain("Values are raw JSON text.");
  await typeIn(inputByLabel(dialog2, "Value"), "0.7");
  await press(buttonByText(dialog2, "Save"));

  expect(w.patches()[1]).toEqual({
    payload: {
      override: [
        {
          models: [{ name: "claude-*" }],
          params: { thinking: 0.7 },
        },
      ],
    },
    base_hash: "sha256:2",
  });
});

test("Changes to requests: model entry extra conditions are kept unchanged", async () => {
  const w = world({
    settings: {
      payload: {
        default: [
          {
            models: [
              {
                name: "claude-*",
                protocol: "claude",
                headers: { "X-Team": "core" },
                "from-protocol": "openai",
              },
            ],
            params: { temperature: 0.2 },
          },
        ],
      },
    },
  });
  const { root } = await w.mount();
  const ruleRow = rowByName(root, "Fill in when missing");
  await press(buttonByText(ruleRow, "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  expect(dialog.textContent).toContain("Also: 2 more conditions, set in Config file.");

  await typeIn(inputByLabel(dialog, "Value"), "0.5");
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toEqual([
    {
      payload: {
        default: [
          {
            models: [
              {
                name: "claude-*",
                protocol: "claude",
                headers: { "X-Team": "core" },
                "from-protocol": "openai",
              },
            ],
            params: { temperature: 0.5 },
          },
        ],
      },
      base_hash: "sha256:1",
    },
  ]);
});

test("Refusal from core is shown inside the dialog and keeps it open", async () => {
  const w = world({
    models: [
      { id: "claude-sonnet-4-5", upstream: "claude-sonnet-4-5", extension: "pluxy/claude", accounts: ["a1"] },
    ],
    answer: (c) =>
      c.method === "PATCH"
        ? { status: 400, error: { code: "invalid_request", message: "bad rule path" } }
        : undefined,
  });
  const { root } = await w.mount();

  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "claude-*");
  await typeIn(inputByLabel(dialog, "Field path"), "bad..path");
  await typeIn(inputByLabel(dialog, "Value"), "1");
  await press(buttonByText(dialog, "Save"));

  expect(all(root, "dialog")).toHaveLength(1);
  expect(dialog.textContent).toContain("bad rule path");
});

test("YAML config disables Model names with Config file link, but leaves Changes to requests enabled", async () => {
  const w = world({
    format: "yaml",
    models: [
      { id: "claude-sonnet-4-5", upstream: "claude-sonnet-4-5", extension: "pluxy/claude", accounts: ["a1"] },
    ],
    settings: {
      payload: {
        default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.4 } }],
      },
    },
  });
  const { root } = await w.mount();

  const claudeRow = rowByName(root, "Claude");
  expect(isDisabled(must(all(claudeRow, "fieldset")[0]))).toBe(true);
  expect(claudeRow.textContent).toContain(
    "Your settings file is a CLIProxyAPI config.yaml, which keeps these under its own names. Change them in Config file.",
  );
  const link = must(
    all(claudeRow, "a").find((a) => a.textContent === "Config file"),
    "Config file link",
  );
  expect(attr(link, "href")).toBe("#/settings/config-file");

  const ruleRow = rowByName(root, "Fill in when missing");
  expect(isDisabled(must(all(ruleRow, "fieldset")[0]))).toBe(false);
  expect(isDisabled(buttonByText(root, "Add a rule"))).toBe(false);
});

test("the models your tools can ask for name each account by its name, not its ID", async () => {
  const w = world({
    models: [
      {
        id: "fake-model",
        upstream: "fake-model",
        extension: "pluxy/openai-compatible",
        accounts: ["acc_fa49bf33", "acc_unnamed"],
      },
    ],
    answer: (c) =>
      c.method === "GET" && c.path === "/accounts"
        ? {
            status: 200,
            body: {
              accounts: [
                {
                  id: "acc_fa49bf33",
                  name: "API key …984d",
                  label: "Work OpenRouter",
                  extension: "pluxy/openai-compatible",
                },
                { id: "acc_unnamed", extension: "pluxy/openai-compatible" },
              ],
            },
          }
        : undefined,
  });
  const { root } = await w.mount();
  const group = descend(root).find((n) => attr(n, "data-part") === "model-group");
  expect(accountChips(must(group, "group"))).toEqual([
    { text: "Work OpenRouter", title: "Work OpenRouter" },
    { text: "acc_unnamed", title: "acc_unnamed" },
  ]);
  expect(group?.textContent).not.toContain("acc_fa49bf33");
});

test("in privacy mode the models your tools can ask for mask each account's name, however short", async () => {
  const w = world({
    privacy: true,
    models: [
      {
        id: "fake-model",
        upstream: "fake-model",
        extension: "pluxy/openai-compatible",
        accounts: ["acc_short", "acc_mail"],
      },
    ],
    answer: (c) =>
      c.method === "GET" && c.path === "/accounts"
        ? {
            status: 200,
            body: {
              accounts: [
                { id: "acc_short", label: "@x", extension: "pluxy/openai-compatible" },
                { id: "acc_mail", label: "bob.jones@example.com", extension: "pluxy/openai-compatible" },
              ],
            },
          }
        : undefined,
  });
  const { root } = await w.mount();
  const group = descend(root).find((n) => attr(n, "data-part") === "model-group");
  expect(accountChips(must(group, "group"))).toEqual([
    { text: "***", title: "***" },
    { text: "bo***@e***.com", title: "bo***@e***.com" },
  ]);
  expect(group?.textContent).not.toContain("@x");
  expect(group?.textContent).not.toContain("bob.jones");
});

test("a model served by more than two accounts shows two and lists every one, masked, behind a more button", async () => {
  const w = world({
    privacy: true,
    models: [
      {
        id: "fake-model",
        upstream: "fake-model",
        extension: "pluxy/openai-compatible",
        accounts: ["acc_a", "acc_b", "acc_c", "acc_d"],
      },
    ],
    answer: (c) =>
      c.method === "GET" && c.path === "/accounts"
        ? {
            status: 200,
            body: {
              accounts: [
                { id: "acc_a", label: "alice@example.com", extension: "pluxy/openai-compatible" },
                { id: "acc_b", label: "bobby@example.com", extension: "pluxy/openai-compatible" },
                { id: "acc_c", label: "carol@example.com", extension: "pluxy/openai-compatible" },
                { id: "acc_d", label: "david@example.com", extension: "pluxy/openai-compatible" },
              ],
            },
          }
        : undefined,
  });
  const { root } = await w.mount();
  const group = must(
    descend(root).find((n) => attr(n, "data-part") === "model-group"),
    "group",
  );
  expect(accountChips(group).map((c) => c.text)).toEqual(["al***@e***.com", "bo***@e***.com"]);
  const more = buttonByLabel(group, "Show 2 more accounts");
  expect(more.textContent).toBe("+2");
  expect(attr(more, "aria-expanded")).toBe("false");

  await press(more);
  expect(attr(more, "aria-expanded")).toBe("true");
  const pop = must(
    descend(root).find((n) => attr(n, "aria-label") === "Accounts that serve fake-model"),
    "accounts popover",
  );
  expect(pop.textContent).toContain("4 accounts");
  expect(accountChips(pop).map((c) => c.text)).toEqual([
    "al***@e***.com",
    "bo***@e***.com",
    "ca***@e***.com",
    "da***@e***.com",
  ]);
  for (const raw of ["alice", "bobby", "carol", "david", "acc_"]) expect(root.textContent).not.toContain(raw);
});

test("the filter narrows the models by name, alias target, AI service or account, and says when none match", async () => {
  const w = world({
    models: [
      { id: "claude-opus-4", upstream: "claude-opus-4", extension: "pluxy/claude", accounts: ["a1"] },
      { id: "claude-sonnet-4-5", upstream: "claude-sonnet-4-5", extension: "pluxy/claude", accounts: ["a1"] },
      { id: "fast", upstream: "gpt-4o-mini", extension: "pluxy/openai-compatible", accounts: ["a2"] },
      { id: "gpt-4o", upstream: "gpt-4o", extension: "pluxy/openai-compatible", accounts: ["a2"] },
      { id: "gemini-2.5-pro", upstream: "gemini-2.5-pro", extension: "pluxy/gemini", accounts: ["a3"] },
      { id: "gemini-2.5-flash", upstream: "gemini-2.5-flash", extension: "pluxy/gemini", accounts: ["a3"] },
    ],
    answer: (c) =>
      c.method === "GET" && c.path === "/accounts"
        ? {
            status: 200,
            body: {
              accounts: [
                { id: "a1", label: "Team Claude", extension: "pluxy/claude" },
                { id: "a2", label: "Work OpenRouter", extension: "pluxy/openai-compatible" },
                { id: "a3", label: "Home Gemini", extension: "pluxy/gemini" },
              ],
            },
          }
        : undefined,
  });
  const { root } = await w.mount();
  const shownIds = () =>
    descend(root)
      .filter((n) => attr(n, "data-part") === "model-row")
      .map((row) => must(descend(row).find((n) => attr(n, "class") === "models-id mono")).textContent);
  const status = () => must(all(root, "p").find((p) => attr(p, "class") === "models-no-match")).textContent;
  const filter = inputByLabel(root, "Filter models");
  expect(shownIds()).toHaveLength(6);

  await typeIn(filter, "SONNET");
  await settle();
  expect(shownIds()).toEqual(["claude-sonnet-4-5"]);

  await typeIn(filter, "gpt-4o-mini");
  await settle();
  expect(shownIds()).toEqual(["fast"]);

  await typeIn(filter, "Gemini");
  await settle();
  expect(shownIds()).toEqual(["gemini-2.5-pro", "gemini-2.5-flash"]);

  await typeIn(filter, "team claude");
  await settle();
  expect(shownIds()).toEqual(["claude-opus-4", "claude-sonnet-4-5"]);
  expect(status()).toBe("");

  await typeIn(filter, "llama");
  await settle();
  expect(shownIds()).toEqual([]);
  expect(status()).toBe("No model matches llama.");
});

test("Model names lists every installed AI service, also one that serves no model yet", async () => {
  const w = world({
    packages: [
      { id: "pluxy/claude", kinds: ["provider"] },
      { id: "acme/theme", kinds: ["theme"] },
    ],
  });
  const { root } = await w.mount();
  const claudeRow = rowByName(root, "Claude");
  expect(claudeRow.textContent).toBe("ClaudeEdit");
  expect(root.textContent).not.toContain("No AI services installed yet.");
  expect(root.textContent).not.toContain("acme/theme");
});

test("Changes to requests: while one rule's removal is saving, no other rule can be removed, edited or added, so the first can never come back", async () => {
  let release: (() => void) | undefined;
  const w = world({
    settings: {
      payload: {
        override: [
          { models: [{ name: "a-*" }], params: { temperature: 0.1 } },
          { models: [{ name: "b-*" }], params: { temperature: 0.2 } },
        ],
      },
    },
    answer: (c) => {
      if (c.method !== "PATCH" || release) return undefined;
      return new Promise<undefined>((resolve) => {
        release = () => resolve(undefined);
      });
    },
  });
  const { root } = await w.mount();
  const rules = () =>
    descend(root).filter(
      (n) =>
        attr(n, "data-part") === "setting-row" &&
        descend(n).some((c) => attr(c, "class") === "setting-name" && c.textContent === "Always set"),
    );

  await press(buttonByLabel(must(rules()[0]), "Remove this rule"));
  await press(buttonByText(must(rules()[0]), "Remove"));
  expect(release).toBeDefined();
  const second = must(rules()[1]);
  expect(isDisabled(buttonByLabel(second, "Remove this rule"))).toBe(true);
  expect(isDisabled(buttonByText(second, "Edit"))).toBe(true);
  expect(isDisabled(buttonByText(root, "Add a rule"))).toBe(true);

  await act(async () => {
    release?.();
  });
  await settle();
  expect(w.patches()).toEqual([
    {
      payload: { override: [{ models: [{ name: "b-*" }], params: { temperature: 0.2 } }] },
      base_hash: "sha256:1",
    },
  ]);
  expect(rules()).toHaveLength(1);
  expect(isDisabled(buttonByLabel(must(rules()[0]), "Remove this rule"))).toBe(false);

  await press(buttonByLabel(must(rules()[0]), "Remove this rule"));
  await press(buttonByText(must(rules()[0]), "Remove"));
  expect(w.patches()[1]).toEqual({ payload: {}, base_hash: "sha256:2" });
  expect(rules()).toHaveLength(0);
});

test("Changes to requests: edit and remove refuse without PATCH when the rule changed elsewhere, and refresh the list", async () => {
  const w = world({
    settings: {
      payload: {
        default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.2 } }],
      },
    },
  });
  const { root } = await w.mount();
  const ruleRow = rowByName(root, "Fill in when missing");
  await press(buttonByText(ruleRow, "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");

  w.setSettings({
    payload: {
      default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.9 } }],
    },
  });

  await typeIn(inputByLabel(dialog, "Value"), "0.5");
  await press(buttonByText(dialog, "Save"));
  expect(w.patches()).toHaveLength(0);
  expect(all(root, "dialog")).toHaveLength(1);
  expect(dialog.textContent).toContain(
    "This rule was changed elsewhere since you opened it. Close this and open it again to see it as it is now.",
  );
  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(true);
  await press(buttonByText(dialog, "Cancel"));
  expect(rowByName(root, "Fill in when missing").textContent).toContain("temperature = 0.9");

  w.setSettings({
    payload: {
      default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.4 } }],
    },
  });
  const refreshedRow = rowByName(root, "Fill in when missing");
  await press(buttonByLabel(refreshedRow, "Remove this rule"));
  await press(buttonByText(refreshedRow, "Remove"));
  expect(w.patches()).toHaveLength(0);
  const afterRemove = rowByName(root, "Fill in when missing");
  expect(afterRemove.textContent).toContain("temperature = 0.4");
  expect(afterRemove.textContent).not.toContain("changed elsewhere");
  expect(root.textContent).toContain(
    "This rule was changed elsewhere since you opened it. The list now shows it as it is.",
  );
});

test("Model names: save refuses without PATCH when the service changed elsewhere and applies PATCH reply without a reload", async () => {
  let settingsGets = 0;
  const w = world({
    models: [
      { id: "claude-sonnet-4-5", upstream: "claude-sonnet-4-5", extension: "pluxy/claude", accounts: ["a1"] },
    ],
    settings: {
      extensions: {
        "pluxy/claude": { model_alias: [{ name: "claude-opus-4", alias: "opus" }] },
      },
    },
    answer: (c) => {
      if (c.method === "GET" && c.path === "/settings") settingsGets++;
      return undefined;
    },
  });
  const { root } = await w.mount();
  expect(settingsGets).toBe(1);

  await press(buttonByText(rowByName(root, "Claude"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");

  w.setSettings({
    extensions: {
      "pluxy/claude": { model_alias: [{ name: "claude-opus-4", alias: "big" }] },
    },
  });

  await press(buttonByText(dialog, "Add a model to hide"));
  await typeIn(inputByLabel(dialog, "Hidden model pattern"), "*-preview");
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toHaveLength(0);
  expect(all(root, "dialog")).toHaveLength(1);
  expect(dialog.textContent).toContain(
    "The model names for Claude were changed elsewhere since you opened this. Close it and open it again to see them.",
  );
  await press(buttonByText(dialog, "Cancel"));

  await press(buttonByText(rowByName(root, "Claude"), "Edit"));
  const dialog2 = must(all(root, "dialog")[0], "dialog");
  await press(buttonByText(dialog2, "Add a model to hide"));
  await typeIn(inputByLabel(dialog2, "Hidden model pattern"), "*-preview");
  const getsBeforeSave = settingsGets;
  await press(buttonByText(dialog2, "Save"));

  expect(w.patches()).toHaveLength(1);
  expect(settingsGets).toBe(getsBeforeSave + 1);
  expect(badgeTexts(rowByName(root, "Claude"))).toEqual(["1 renamed", "1 hidden"]);
});

test("Changes to requests: empty-name model entries with other conditions are kept, while completely empty entries are dropped", async () => {
  const built = buildPayloadRule(
    "override",
    [
      { name: "", protocol: "", extra: { headers: { "X-Team": "core" } } },
      { name: "", protocol: "claude", extra: {} },
      { name: "   ", protocol: "", extra: {} },
    ],
    [{ path: "temperature", value: "0.4" }],
  );
  expect(built).toEqual({
    kind: "override",
    rule: {
      models: [{ headers: { "X-Team": "core" } }, { protocol: "claude" }],
      params: { temperature: 0.4 },
    },
  });

  const w = world({
    settings: {
      payload: {
        default: [
          {
            models: [{ headers: { "X-Team": "core" } }],
            params: { temperature: 0.2 },
          },
        ],
      },
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(rowByName(root, "Fill in when missing"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(false);
  await typeIn(inputByLabel(dialog, "Value"), "0.6");
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toEqual([
    {
      payload: {
        default: [
          {
            models: [{ headers: { "X-Team": "core" } }],
            params: { temperature: 0.6 },
          },
        ],
      },
      base_hash: "sha256:1",
    },
  ]);
});

test("Model names shows loading while packages load and no service is known", async () => {
  let resolvePackages!: (reply: Reply<unknown>) => void;
  const pending = new Promise<Reply<unknown>>((resolve) => {
    resolvePackages = resolve;
  });
  const w = world({
    answer: (c) => (c.method === "GET" && c.path === "/packages" ? pending : undefined),
  });
  const { root } = await w.mount();
  const group = must(
    all(root, "section").find((s) => attr(s, "aria-label") === "Model names"),
    "Model names section",
  );
  expect(group.textContent).toContain("Loading AI services…");
  expect(group.textContent).not.toContain("No AI services installed yet.");
  await act(async () => {
    resolvePackages({ status: 200, body: { packages: [] } });
    await settle();
  });
  expect(group.textContent).toContain("No AI services installed yet.");
  expect(group.textContent).not.toContain("Loading AI services…");
});

test("Model names shows an error and Try again when packages fail and no service is known", async () => {
  let fail = true;
  const w = world({
    answer: (c) => {
      if (c.method !== "GET" || c.path !== "/packages") return undefined;
      if (fail) return { status: 500, error: { code: "internal", message: "extensions unavailable" } };
      return { status: 200, body: { packages: [{ id: "pluxy/claude", kinds: ["provider"] }] } };
    },
  });
  const { root } = await w.mount();
  const group = must(
    all(root, "section").find((s) => attr(s, "aria-label") === "Model names"),
    "Model names section",
  );
  expect(group.textContent).toContain("Could not read the installed AI services: extensions unavailable");
  expect(group.textContent).not.toContain("No AI services installed yet.");
  fail = false;
  await press(buttonByText(group, "Try again"));
  expect(group.textContent).toContain("Claude");
  expect(group.textContent).not.toContain("Could not read the installed AI services");
});

test("Changes to requests: a rule saved and then cancelled still finishes before a removal reads the rules, so the removal keeps the new rule", async () => {
  let release: (() => void) | undefined;
  const w = world({
    settings: {
      payload: { override: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }] },
    },
    answer: (c) => {
      if (c.method !== "PATCH" || release) return undefined;
      return new Promise<undefined>((resolve) => {
        release = () => resolve(undefined);
      });
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "b-*");
  await typeIn(inputByLabel(dialog, "Field path"), "temperature");
  await typeIn(inputByLabel(dialog, "Value"), "0.3");
  await press(buttonByText(dialog, "Save"));
  expect(release).toBeDefined();
  await press(buttonByText(dialog, "Cancel"));
  expect(all(root, "dialog")).toHaveLength(0);

  const reads = () => w.calls.filter((c) => c.method === "GET" && c.path === "/settings").length;
  const readsBefore = reads();
  const row = rowByName(root, "Always set");
  await press(buttonByLabel(row, "Remove this rule"));
  await press(buttonByText(row, "Remove"));
  expect(reads()).toBe(readsBefore);

  await act(async () => {
    release?.();
  });
  await settle();
  expect(w.patches()).toEqual([
    {
      payload: {
        default: [{ models: [{ name: "b-*" }], params: { temperature: 0.3 } }],
        override: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }],
      },
      base_hash: "sha256:1",
    },
    {
      payload: { default: [{ models: [{ name: "b-*" }], params: { temperature: 0.3 } }] },
      base_hash: "sha256:2",
    },
  ]);
});

test("a rule save answered with no body closes the dialog and reads the settings again", async () => {
  const w = world({
    answer: (c) => (c.method === "PATCH" ? { status: 200 } : undefined),
  });
  const { root } = await w.mount();
  const reads = () => w.calls.filter((c) => c.method === "GET" && c.path === "/settings").length;
  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "b-*");
  await typeIn(inputByLabel(dialog, "Field path"), "temperature");
  await typeIn(inputByLabel(dialog, "Value"), "0.3");
  const before = reads();
  await press(buttonByText(dialog, "Save"));
  expect(all(root, "dialog")).toHaveLength(0);
  expect(reads()).toBeGreaterThan(before + 1);
});

test("a rule save that finishes after its dialog closed changes only the rules, not a switch saved meanwhile", async () => {
  let release: (() => void) | undefined;
  const w = world({
    answer: (c) => {
      if (c.method !== "PATCH" || release) return undefined;
      const patch = c.body as Partial<CoreSettings>;
      w.setSettings({ payload: patch.payload });
      const before = structuredClone({ ...SETTINGS, payload: patch.payload, token_count_estimate: true });
      return new Promise<Reply<unknown>>((resolve) => {
        release = () => resolve({ status: 200, body: before });
      });
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "b-*");
  await typeIn(inputByLabel(dialog, "Field path"), "temperature");
  await typeIn(inputByLabel(dialog, "Value"), "0.3");
  await press(buttonByText(dialog, "Save"));
  await press(buttonByText(dialog, "Cancel"));

  await flip(must(all(rowByName(root, "Estimate token counts"), "input")[0]), false);
  await settle();
  expect(must(all(rowByName(root, "Estimate token counts"), "input")[0]).checked).toBe(false);

  await act(async () => {
    release?.();
  });
  await settle();
  expect(must(all(rowByName(root, "Estimate token counts"), "input")[0]).checked).toBe(false);
  expect(rowByName(root, "Fill in when missing").textContent).toContain("b-*");
});

test("Models opened again while a removal is still saving reads the settings only after it lands, then shows the rules as saved", async () => {
  let release: (() => void) | undefined;
  const w = world({
    settings: {
      payload: { override: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }] },
    },
    answer: (c) => {
      if (c.method !== "PATCH" || release) return undefined;
      return new Promise<undefined>((resolve) => {
        release = () => resolve(undefined);
      });
    },
  });
  const reads = () => w.calls.filter((c) => c.method === "GET" && c.path === "/settings").length;
  const first = await w.mount();
  const row = rowByName(first.root, "Always set");
  await press(buttonByLabel(row, "Remove this rule"));
  await press(buttonByText(row, "Remove"));
  expect(release).toBeDefined();
  first.unmount();

  const readsBefore = reads();
  const second = await w.mount();
  expect(reads()).toBe(readsBefore);
  expect(second.root.textContent).not.toContain("a-*");
  await act(async () => {
    release?.();
  });
  await settle();
  expect(reads()).toBe(readsBefore + 1);
  expect(second.root.textContent).not.toContain("a-*");
  expect(isDisabled(buttonByText(second.root, "Add a rule"))).toBe(false);
});

test("a rule edit refused because the rule changed shows everything pluxy holds now, switches included", async () => {
  const w = world({
    settings: {
      payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.2 } }] },
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(rowByName(root, "Fill in when missing"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  w.setSettings({
    payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.9 } }] },
    token_count_estimate: false,
  });
  await typeIn(inputByLabel(dialog, "Value"), "0.5");
  await press(buttonByText(dialog, "Save"));
  await press(buttonByText(dialog, "Cancel"));
  expect(rowByName(root, "Fill in when missing").textContent).toContain("temperature = 0.9");
  expect(must(all(rowByName(root, "Estimate token counts"), "input")[0]).checked).toBe(false);
});

test("a switch saved while a settings read is out keeps its new value, and the read again waits for that save to land", async () => {
  let releaseRead: (() => void) | undefined;
  let releasePatch: (() => void) | undefined;
  let gets = 0;
  const w = world({
    answer: (c) => {
      if (c.method === "PATCH" && !releasePatch) {
        return new Promise<undefined>((resolve) => {
          releasePatch = () => resolve(undefined);
        });
      }
      if (c.method === "GET" && c.path === "/settings") {
        gets++;
        if (gets === 2) {
          const snapshot = structuredClone(SETTINGS);
          return new Promise<Reply<unknown>>((resolve) => {
            releaseRead = () => resolve({ status: 200, body: snapshot });
          });
        }
      }
      return undefined;
    },
  });
  const { root } = await w.mount();
  const tokens = () => must(all(rowByName(root, "Estimate token counts"), "input")[0]);
  await press(buttonByText(root, "Refresh"));
  expect(releaseRead).toBeDefined();
  await flip(tokens(), false);
  expect(releasePatch).toBeDefined();
  await act(async () => {
    releaseRead?.();
  });
  await settle();
  expect(gets).toBe(2);
  await act(async () => {
    releasePatch?.();
  });
  await settle();
  expect(gets).toBe(3);
  expect(tokens().checked).toBe(false);
});

test("two quick clicks on Save add the rule once", async () => {
  const w = world();
  const { root } = await w.mount();
  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "b-*");
  await typeIn(inputByLabel(dialog, "Field path"), "temperature");
  await typeIn(inputByLabel(dialog, "Value"), "0.3");
  const save = buttonByText(dialog, "Save");
  await act(async () => {
    save.dispatchEvent(new Event("click", { bubbles: true }));
    save.dispatchEvent(new Event("click", { bubbles: true }));
  });
  await settle();
  expect(w.patches()).toHaveLength(1);
});

const ruleRow = (root: FakeNode, text: string) =>
  must(
    descend(root).find((n) => attr(n, "data-part") === "setting-row" && (n.textContent ?? "").includes(text)),
    text,
  );

test("an open Remove question closes when the rules change, so it never lands on a matching rule", async () => {
  const same = { models: [{ name: "a-*" }], params: { temperature: 0.1 } };
  const w = world({ settings: { payload: { override: [same, structuredClone(same)] } } });
  const { root } = await w.mount();
  const keeps = () => all(root, "button").filter((b) => b.textContent === "Keep");
  const firstRow = () => ruleRow(root, "a-*");
  await press(buttonByLabel(firstRow(), "Remove this rule"));
  expect(keeps()).toHaveLength(1);
  await press(buttonByText(firstRow(), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  const fillRadio = must(
    all(dialog, "input").find((i) => attr(i, "type") === "radio" && i.value === "default"),
    "default radio",
  );
  await flip(fillRadio, true);
  await press(buttonByText(dialog, "Save"));
  expect(all(root, "dialog")).toHaveLength(0);
  expect(keeps()).toHaveLength(0);
});

test("a Remove question closed by a refresh gives focus back to its Remove button", async () => {
  const w = world({
    settings: { payload: { override: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }] } },
  });
  const { root } = await w.mount();
  const row = () => ruleRow(root, "a-*");
  await press(buttonByLabel(row(), "Remove this rule"));
  const keep = buttonByText(row(), "Keep");
  expect(keep.ownerDocument.activeElement).toBe(keep);
  w.setSettings({
    payload: {
      override: [
        { models: [{ name: "a-*" }], params: { temperature: 0.1 } },
        { models: [{ name: "b-*" }], params: { temperature: 0.2 } },
      ],
    },
  });
  await press(buttonByText(root, "Refresh"));
  const remove = buttonByLabel(row(), "Remove this rule");
  expect(all(row(), "button").some((b) => b.textContent === "Keep")).toBe(false);
  expect(remove.ownerDocument.activeElement).toBe(remove);
});

test("editing a rule in place keeps its row, so its Edit button is still there to take focus back", async () => {
  const w = world({
    settings: { payload: { default: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }] } },
  });
  const { root } = await w.mount();
  const row = () => ruleRow(root, "a-*");
  const edit = buttonByText(row(), "Edit");
  await press(edit);
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Value"), "0.8");
  await press(buttonByText(dialog, "Save"));
  expect(all(root, "dialog")).toHaveLength(0);
  expect(row().textContent).toContain("0.8");
  expect(descend(root)).toContain(edit);
});

test("CAS: each of the three whole-value writes sends base_hash equal to the read before it", async () => {
  const w = world({
    models: [
      { id: "claude-sonnet-4-5", upstream: "claude-sonnet-4-5", extension: "pluxy/claude", accounts: ["a1"] },
    ],
    settings: {
      payload: { default: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }] },
    },
  });
  const { root } = await w.mount();

  await press(buttonByText(rowByName(root, "Claude"), "Edit"));
  const namesDialog = must(all(root, "dialog")[0], "dialog");
  await press(buttonByText(namesDialog, "Add a model to hide"));
  await typeIn(inputByLabel(namesDialog, "Hidden model pattern"), "*-preview");
  await press(buttonByText(namesDialog, "Save"));

  await press(buttonByText(rowByName(root, "Fill in when missing"), "Edit"));
  const ruleDialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(ruleDialog, "Value"), "0.4");
  await press(buttonByText(ruleDialog, "Save"));

  const row = rowByName(root, "Fill in when missing");
  await press(buttonByLabel(row, "Remove this rule"));
  await press(buttonByText(row, "Remove"));

  expect(w.patches().map((p) => (p as { base_hash?: string }).base_hash)).toEqual([
    "sha256:1",
    "sha256:2",
    "sha256:3",
  ]);
});

test("CAS: another client changes the same rule between read and PATCH, so nothing is overwritten and the page shows the newer value", async () => {
  let raced = false;
  const w = world({
    settings: {
      payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.2 } }] },
    },
    answer: (c) => {
      if (c.method === "PATCH" && !raced) {
        raced = true;
        w.setSettings({
          payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.9 } }] },
        });
      }
      return undefined;
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(rowByName(root, "Fill in when missing"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Value"), "0.5");
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toHaveLength(1);
  expect(w.settings().payload).toEqual({
    default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.9 } }],
  });
  expect(all(root, "dialog")).toHaveLength(1);
  expect(dialog.textContent).toContain(
    "This rule was changed elsewhere since you opened it. Close this and open it again to see it as it is now.",
  );
  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(true);
  await press(buttonByText(dialog, "Cancel"));
  expect(rowByName(root, "Fill in when missing").textContent).toContain("temperature = 0.9");
});

test("CAS: another client changes the same service's model names between read and PATCH, so nothing is overwritten and the page shows the newer value", async () => {
  let raced = false;
  const w = world({
    models: [
      { id: "claude-sonnet-4-5", upstream: "claude-sonnet-4-5", extension: "pluxy/claude", accounts: ["a1"] },
    ],
    settings: {
      extensions: {
        "pluxy/claude": { model_alias: [{ name: "claude-opus-4", alias: "opus" }] },
      },
    },
    answer: (c) => {
      if (c.method === "PATCH" && !raced) {
        raced = true;
        w.setSettings({
          extensions: {
            "pluxy/claude": {
              model_alias: [
                { name: "claude-opus-4", alias: "big" },
                { name: "claude-sonnet-4-5", alias: "fast" },
              ],
            },
          },
        });
      }
      return undefined;
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(rowByName(root, "Claude"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await press(buttonByText(dialog, "Add a model to hide"));
  await typeIn(inputByLabel(dialog, "Hidden model pattern"), "*-preview");
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toHaveLength(1);
  expect(w.settings().extensions["pluxy/claude"]).toEqual({
    model_alias: [
      { name: "claude-opus-4", alias: "big" },
      { name: "claude-sonnet-4-5", alias: "fast" },
    ],
  });
  expect(all(root, "dialog")).toHaveLength(1);
  expect(dialog.textContent).toContain(
    "The model names for Claude were changed elsewhere since you opened this. Close it and open it again to see them.",
  );
  expect(isDisabled(buttonByText(dialog, "Save"))).toBe(true);
  await press(buttonByText(dialog, "Cancel"));
  expect(badgeTexts(rowByName(root, "Claude"))).toEqual(["2 renamed"]);
});

test("CAS: another client changes the same rule between removal read and PATCH, so nothing is overwritten and the list shows the newer value", async () => {
  let raced = false;
  const w = world({
    settings: {
      payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.2 } }] },
    },
    answer: (c) => {
      if (c.method === "PATCH" && !raced) {
        raced = true;
        w.setSettings({
          payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.8 } }] },
        });
      }
      return undefined;
    },
  });
  const { root } = await w.mount();
  const row = rowByName(root, "Fill in when missing");
  await press(buttonByLabel(row, "Remove this rule"));
  await press(buttonByText(row, "Remove"));

  expect(w.patches()).toHaveLength(1);
  expect(w.settings().payload).toEqual({
    default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.8 } }],
  });
  expect(rowByName(root, "Fill in when missing").textContent).toContain("temperature = 0.8");
  expect(root.textContent).toContain(
    "This rule was changed elsewhere since you opened it. The list now shows it as it is.",
  );
});

test("CAS: another client changes something else between read and PATCH, so the save retries and keeps both changes", async () => {
  let raced = false;
  const w = world({
    settings: {
      payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.2 } }] },
      token_count_estimate: true,
    },
    answer: (c) => {
      if (c.method === "PATCH" && !raced) {
        raced = true;
        w.setSettings({ token_count_estimate: false });
      }
      return undefined;
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(rowByName(root, "Fill in when missing"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Value"), "0.5");
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toHaveLength(2);
  expect(w.patches().map((p) => (p as { base_hash?: string }).base_hash)).toEqual(["sha256:1", "sha256:2"]);
  expect(all(root, "dialog")).toHaveLength(0);
  expect(w.settings().payload).toEqual({
    default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.5 } }],
  });
  expect(w.settings().token_count_estimate).toBe(false);
  expect(rowByName(root, "Fill in when missing").textContent).toContain("temperature = 0.5");
});

test("CAS: a 409 whose re-read has the same hash shows core's message and is sent once", async () => {
  const w = world({
    settings: {
      payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.2 } }] },
    },
    answer: (c) =>
      c.method === "PATCH"
        ? { status: 409, error: { code: "conflict", message: "config.yaml cannot store this value" } }
        : undefined,
  });
  const { root } = await w.mount();
  const reads = () => w.calls.filter((c) => c.method === "GET" && c.path === "/settings").length;
  await press(buttonByText(rowByName(root, "Fill in when missing"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Value"), "0.5");
  const readsBefore = reads();
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toHaveLength(1);
  expect(reads()).toBe(readsBefore + 2);
  expect(all(root, "dialog")).toHaveLength(1);
  expect(dialog.textContent).toContain("config.yaml cannot store this value");
});

test("CAS: a 409 that is not a newer file reads the file and pluxy's status again, so the page can say why", async () => {
  const w = world({
    settings: {
      payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.2 } }] },
    },
    answer: (c) =>
      c.method === "PATCH"
        ? {
            status: 409,
            error: { code: "conflict", message: "the config file has a change pluxy could not load" },
          }
        : undefined,
  });
  const { root } = await w.mount();
  const reads = (path: string) => w.calls.filter((c) => c.method === "GET" && c.path === path).length;
  await press(buttonByText(rowByName(root, "Fill in when missing"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Value"), "0.5");
  const statusBefore = reads("/status");
  const fileBefore = reads("/config");
  await press(buttonByText(dialog, "Save"));
  expect(reads("/status")).toBe(statusBefore + 1);
  expect(reads("/config")).toBe(fileBefore + 1);
  expect(dialog.textContent).toContain("a change pluxy could not load");
});

test("CAS: a save cancelled while its PATCH is out and then refused reads everything again, so the page shows why", async () => {
  let release: (() => void) | undefined;
  const w = world({
    settings: {
      payload: { override: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }] },
    },
    answer: (c) => {
      if (c.method !== "PATCH") return undefined;
      return new Promise((resolve) => {
        release = () =>
          resolve({
            status: 409,
            error: { code: "conflict", message: "the config file has a change pluxy could not load" },
          });
      });
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "b-*");
  await typeIn(inputByLabel(dialog, "Field path"), "temperature");
  await typeIn(inputByLabel(dialog, "Value"), "0.3");
  await press(buttonByText(dialog, "Save"));
  await press(buttonByText(dialog, "Cancel"));
  const reads = (path: string) => w.calls.filter((c) => c.method === "GET" && c.path === path).length;
  const statusBefore = reads("/status");
  const fileBefore = reads("/config");
  await act(async () => {
    release?.();
  });
  await settle();
  expect(w.patches()).toHaveLength(1);
  expect(reads("/status")).toBe(statusBefore + 1);
  expect(reads("/config")).toBe(fileBefore + 1);
});

test("CAS: a save cancelled while its PATCH is out still lands when an unrelated change refuses it once", async () => {
  let release: (() => void) | undefined;
  const w = world({
    settings: {
      payload: { override: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }] },
    },
    answer: (c) => {
      if (c.method !== "PATCH" || release) return undefined;
      return new Promise<undefined>((resolve) => {
        release = () => resolve(undefined);
      });
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "b-*");
  await typeIn(inputByLabel(dialog, "Field path"), "temperature");
  await typeIn(inputByLabel(dialog, "Value"), "0.3");
  await press(buttonByText(dialog, "Save"));
  await press(buttonByText(dialog, "Cancel"));
  expect(all(root, "dialog")).toHaveLength(0);
  w.setSettings({ token_count_estimate: false });
  await act(async () => {
    release?.();
  });
  await settle();
  expect(w.patches()).toHaveLength(2);
  expect(w.patches()[1]).toEqual({
    payload: {
      default: [{ models: [{ name: "b-*" }], params: { temperature: 0.3 } }],
      override: [{ models: [{ name: "a-*" }], params: { temperature: 0.1 } }],
    },
    base_hash: "sha256:2",
  });
  expect(rowByName(root, "Fill in when missing").textContent).toContain("b-*");
});

test("CAS: a save that keeps losing stops after 3 sends and shows core's message", async () => {
  let toggle = false;
  const w = world({
    settings: {
      payload: { default: [{ models: [{ name: "claude-*" }], params: { temperature: 0.2 } }] },
    },
    answer: (c) => {
      if (c.method === "PATCH") {
        toggle = !toggle;
        w.setSettings({ token_count_estimate: toggle });
      }
      return undefined;
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(rowByName(root, "Fill in when missing"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Value"), "0.5");
  await press(buttonByText(dialog, "Save"));

  expect(w.patches()).toHaveLength(3);
  expect(w.patches().map((p) => (p as { base_hash?: string }).base_hash)).toEqual([
    "sha256:1",
    "sha256:2",
    "sha256:3",
  ]);
  expect(all(root, "dialog")).toHaveLength(1);
  expect(dialog.textContent).toContain("settings changed since you read them");
});

test("CAS: a read with no hash sends no base_hash, while a read with a hash sends it", async () => {
  const noHash = world({ hash: false });
  const m1 = await noHash.mount();
  await press(buttonByText(m1.root, "Add a rule"));
  const d1 = must(all(m1.root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(d1, "Model pattern"), "a-*");
  await typeIn(inputByLabel(d1, "Field path"), "temperature");
  await typeIn(inputByLabel(d1, "Value"), "0.2");
  await press(buttonByText(d1, "Save"));
  expect(noHash.patches()).toHaveLength(1);
  expect("base_hash" in (noHash.patches()[0] as Record<string, unknown>)).toBe(false);
  await m1.unmount();

  const withHash = world();
  const m2 = await withHash.mount();
  await press(buttonByText(m2.root, "Add a rule"));
  const d2 = must(all(m2.root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(d2, "Model pattern"), "b-*");
  await typeIn(inputByLabel(d2, "Field path"), "temperature");
  await typeIn(inputByLabel(d2, "Value"), "0.3");
  await press(buttonByText(d2, "Save"));
  expect(withHash.patches()).toEqual([
    {
      payload: { default: [{ models: [{ name: "b-*" }], params: { temperature: 0.3 } }] },
      base_hash: "sha256:1",
    },
  ]);
});

test("helpers: a hidden pattern matches as core matches it", () => {
  expect(matchesPattern("gpt-4o", "GPT-4o")).toBe(true);
  expect(matchesPattern(" gpt-4o ", "gpt-4o")).toBe(true);
  expect(matchesPattern("gpt-4o", "gpt-4o-mini")).toBe(false);
  expect(matchesPattern("gpt-*", "gpt-4o-mini")).toBe(true);
  expect(matchesPattern("*-preview", "gemini-2.5-pro-preview")).toBe(true);
  expect(matchesPattern("gemini-*-preview", "gemini-2.5-pro-preview")).toBe(true);
  expect(matchesPattern("gemini-*-preview", "gemini-2.5-pro")).toBe(false);
  expect(matchesPattern("a*b*c", "aXbYc")).toBe(true);
  expect(matchesPattern("a*b*c", "aXcYb")).toBe(false);
  expect(matchesPattern("a*b*c", "aXYc")).toBe(false);
  expect(matchesPattern("ab*ba", "aba")).toBe(false);
  expect(matchesPattern("*", "anything")).toBe(true);
  expect(matchesPattern("", "anything")).toBe(false);
  expect(matchesPattern("  ", "anything")).toBe(false);
});

test("helpers: the summary counts names shown in replies and says when every model is hidden", () => {
  const labels = {
    renamed: (n: number) => `${n} renamed`,
    inReplies: (n: number) => `${n} renamed in replies`,
    hidden: (n: number) => `${n} hidden`,
    hiddenAll: "Every model hidden",
    none: "Nothing changed",
  };
  expect(
    modelNamesSummary(
      {
        model_alias: [
          { name: "a", alias: "b", force_mapping: true },
          { name: "c", alias: "d" },
        ],
        excluded_models: ["x-*", " * "],
      },
      labels,
    ),
  ).toBe("2 renamed · 1 renamed in replies · Every model hidden");
  expect(modelNamesSummary({ excluded_models: ["x-*"] }, labels)).toBe("1 hidden");
});

test("Model names: a rename's display name and Show the new name in replies are edited and saved", async () => {
  const w = world({
    models: [{ id: "opus", upstream: "claude-opus-4", extension: "pluxy/claude", accounts: ["a1"] }],
    settings: {
      extensions: { "pluxy/claude": { model_alias: [{ name: "claude-opus-4", alias: "opus" }] } },
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(rowByName(root, "Claude"), "Edit"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  expect(dialog.textContent).toContain("Show the new name in replies");
  expect(dialog.textContent).not.toContain("CLIProxyAPI");
  await typeIn(inputByLabel(dialog, "Display name"), " Opus ");
  await flip(must(checkboxesLabelled(dialog, "Show the new name in replies")[0]), true);
  await press(buttonByText(dialog, "Save"));
  expect(w.patches()).toEqual([
    {
      extensions: {
        "pluxy/claude": {
          model_alias: [{ name: "claude-opus-4", alias: "opus", display_name: "Opus", force_mapping: true }],
          excluded_models: [],
        },
      },
      base_hash: "sha256:1",
    },
  ]);
  expect(badgeTexts(rowByName(root, "Claude"))).toEqual(["1 renamed", "1 renamed in replies"]);
});

test("Model names: hidden patterns say what they match among every model the service's accounts know", async () => {
  const w = world({
    models: [
      { id: "gemini-2.5-pro", upstream: "gemini-2.5-pro", extension: "pluxy/gemini", accounts: ["g1"] },
      { id: "pro", upstream: "gemini-2.5-pro", extension: "pluxy/gemini", accounts: ["g1"] },
      { id: "gpt-4o", upstream: "gpt-4o", extension: "pluxy/openai-compatible", accounts: ["o1"] },
    ],
    settings: { extensions: { "pluxy/gemini": { excluded_models: ["*-preview"] } } },
    answer: (call) => {
      if (call.method === "GET" && call.path === "/accounts")
        return {
          status: 200,
          body: {
            accounts: [
              { id: "g1", extension: "pluxy/gemini", source: "login", state: "active", refreshable: false },
              {
                id: "o1",
                extension: "pluxy/openai-compatible",
                source: "login",
                state: "active",
                refreshable: false,
              },
            ],
          },
        };
      if (call.method === "GET" && call.path === "/accounts/g1/models")
        return {
          status: 200,
          body: {
            models: [
              { id: "gemini-2.5-pro", names: ["gemini-2.5-pro", "pro"] },
              { id: "gemini-2.5-flash-preview", names: [], excluded: true },
              { id: "gemini-3-pro-preview", names: [], excluded: true },
            ],
          },
        };
      return undefined;
    },
  });
  const { root } = await w.mount();
  await press(buttonByText(rowByName(root, "Gemini"), "Edit"));
  await settle();
  const dialog = must(all(root, "dialog")[0], "dialog");
  expect(w.calls.some((c) => c.path === "/accounts/o1/models")).toBe(false);
  expect(dialog.textContent).toContain("matches 2 models");
  expect(dialog.textContent).toContain("Hides 2 of 3 models.");
  expect(dialog.textContent).toContain("Choose from the 3 models pluxy knows");
  const ticks = all(dialog, "li")
    .filter((li) => all(li, "label").length === 1)
    .map((li) => ({ text: li.textContent, box: must(all(li, "input")[0]) }));
  const preview = must(ticks.find((x) => x.text.startsWith("gemini-3-pro-preview")));
  expect(preview.text).toContain("hidden by *-preview");
  expect(isDisabled(preview.box)).toBe(true);
  const pro = must(ticks.find((x) => x.text === "gemini-2.5-pro"));
  await flip(pro.box, true);
  expect(
    all(dialog, "input")
      .filter((i) => attr(i, "aria-label") === "Hidden model pattern")
      .map((i) => i.value),
  ).toEqual(["*-preview", "gemini-2.5-pro"]);
  await press(buttonByText(dialog, "Hide all"));
  expect(dialog.textContent).toContain("Every model is hidden.");
  await press(buttonByText(dialog, "Clear"));
  expect(all(dialog, "input").filter((i) => attr(i, "aria-label") === "Hidden model pattern")).toHaveLength(
    0,
  );
  await press(buttonByText(dialog, "Hide all"));
  await press(buttonByText(dialog, "Save"));
  expect(w.patches()).toEqual([
    { extensions: { "pluxy/gemini": { model_alias: [], excluded_models: ["*"] } }, base_hash: "sha256:1" },
  ]);
  expect(badgeTexts(rowByName(root, "Gemini"))).toEqual(["Every model hidden"]);
});

test("a settings write pluxy never answers gives up after 30 seconds, says so, and lets the next save through", async () => {
  jest.useFakeTimers();
  let hang = true;
  const w = world({
    answer: (c) => (c.method === "PATCH" && hang ? new Promise<undefined>(() => {}) : undefined),
  });
  const { root } = await w.mount();

  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "claude-*");
  await typeIn(inputByLabel(dialog, "Field path"), "max_tokens");
  await typeIn(inputByLabel(dialog, "Value"), "1");
  await press(buttonByText(dialog, "Save"));
  expect(w.patches()).toHaveLength(1);

  await act(async () => {
    jest.advanceTimersByTime(29_000);
  });
  await settle();
  expect(dialog.textContent).not.toContain("did not answer");

  await act(async () => {
    jest.advanceTimersByTime(1_000);
  });
  await settle();
  expect(all(root, "dialog")).toHaveLength(1);
  expect(dialog.textContent).toContain(
    "pluxy did not answer within 30 seconds, so the change may or may not have been saved",
  );

  hang = false;
  await press(buttonByText(dialog, "Save"));
  expect(w.patches()).toHaveLength(2);
  expect(all(root, "dialog")).toHaveLength(0);
  expect(w.settings().payload).toBeDefined();
});

test("a rule saved again after a save that timed out but landed late is listed once", async () => {
  const rule = { models: [{ name: "claude-*" }], params: { max_tokens: 1 } };
  const w = world({ settings: { payload: { default: [rule] } } });
  const { root } = await w.mount();

  await press(buttonByText(root, "Add a rule"));
  const dialog = must(all(root, "dialog")[0], "dialog");
  await typeIn(inputByLabel(dialog, "Model pattern"), "claude-*");
  await typeIn(inputByLabel(dialog, "Field path"), "max_tokens");
  await typeIn(inputByLabel(dialog, "Value"), "1");
  await press(buttonByText(dialog, "Save"));

  expect(all(root, "dialog")).toHaveLength(0);
  expect(w.settings().payload).toEqual({ default: [rule] });
});

test("Refuse a request pluxy cannot pass on whole reads and sends drop_policy", async () => {
  const w = world({ settings: { drop_policy: "reject" } });
  const { root } = await w.mount();
  const box = () => must(all(rowByName(root, "Refuse a request pluxy cannot pass on whole"), "input")[0]);
  expect(box().checked).toBe(true);
  await flip(box(), false);
  await settle();
  expect(w.patches()).toContainEqual(expect.objectContaining({ drop_policy: "report" }));
});

test("on a device its home manages, Model names are shown turned off, naming the home, and Changes to requests stay open", async () => {
  const schema = {
    ...SETTINGS_SCHEMA,
    settings: SETTINGS_SCHEMA.settings.map((s) =>
      s.name.startsWith("extensions.<id>.") || s.name.startsWith("routing.") ? { ...s, home: "studio" } : s,
    ),
  };
  const w = world({
    packages: [{ id: "pluxy/claude", kinds: ["provider"] }],
    answer: (c) =>
      c.method === "GET" && c.path === "/settings/schema" ? { status: 200, body: schema } : undefined,
  });
  const { root } = await w.mount();
  const claudeRow = rowByName(root, "Claude");
  expect(isDisabled(must(all(claudeRow, "fieldset")[0]))).toBe(true);
  expect(claudeRow.textContent).toContain("Managed on your home studio. Change it there.");
  const prefixRow = rowByName(root, "Prefixed accounts answer only prefixed names");
  expect(isDisabled(must(all(prefixRow, "fieldset")[0]))).toBe(true);
  expect(prefixRow.textContent).toContain("Managed on your home studio. Change it there.");
  expect(isDisabled(buttonByText(root, "Add a rule"))).toBe(false);
});
