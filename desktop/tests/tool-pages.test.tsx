import { afterEach, describe, expect, mock, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { VNode } from "preact";
import { act } from "preact/test-utils";
import { systemApi } from "../../ui/kit/api";
import { KitContext, useKit } from "../../ui/kit/ui";
import { ClaudeCodePage } from "../src/claudeCode";
import { ClaudeDesktopPage } from "../src/claudeDesktop";
import { MISSING_LIBRARY } from "../src/claudeDesktopForm";
import { readExtraTools } from "../src/clientPage";
import { CodexPage } from "../src/codex";
import { GrokPage } from "../src/grok";
import { HermesPage } from "../src/hermes";
import { appHost } from "../src/host";
import { OmpPage } from "../src/omp";
import { OpenCodePage } from "../src/opencode";
import { PiPage } from "../src/pi";
import {
  ADDONS,
  all,
  type ChannelOptions,
  CORE,
  catalogOf,
  channel,
  installWindow,
  later,
  type Mounted,
  mount,
  SERVED,
  settle,
} from "./pageHarness";

const SETTINGS = "/home/me/.claude/settings.json";
const pin = (target: string) => [{ selected: target, target, link: null }];

const claudeCode = (state: string, more: Record<string, unknown> = {}, applied = false) => ({
  targets: pin(SETTINGS),
  applied,
  settings: {
    state,
    startup_model: null,
    opus: "claude-opus-5-5",
    sonnet: "claude-sonnet-5-5",
    haiku: "claude-haiku-5-5",
    ...more,
  },
});

const codexModel = (slug: string) => ({
  slug,
  display_name: slug,
  description: "",
  context_window: null,
  max_context_window: null,
  effective_context_window_percent: null,
  auto_compact_token_limit: null,
  reasoning: [],
  default_reasoning: "",
  input_modalities: ["text"],
  visible: true,
  tool_search: false,
});
const codex = (state: string, applied = false) => ({
  targets: [
    ...pin("/home/me/.codex/config.toml"),
    ...pin("/home/me/.codex/pluxy-model-catalog.json"),
    ...pin("/home/me/.codex/auth.json"),
  ],
  applied,
  settings: {
    state,
    key_set: false,
    provider: null,
    model: "gpt-6.1-sol",
    profile: null,
    agents: { enabled: true, max_threads: null, model: "", effort: "", interrupt: true },
    models: [codexModel("gpt-6.1-sol")],
    approval_model: "",
  },
});
const desktop = (state: string, applied = false) => ({
  targets: [
    "claude_desktop_config.json",
    "configLibrary/00000000-0000-4000-8000-000000831700.json",
    "configLibrary/_meta.json",
  ].flatMap((f) => pin(`/home/me/.config/Claude-3p/${f}`)),
  applied,
  settings: {
    state,
    key_set: state === "configured",
    models: [{ model: "claude-opus-5-5", alias: "", one_m: false }],
  },
});

const opencode = (state: string, applied = false) => ({
  targets: pin("/home/me/.config/opencode/opencode.jsonc"),
  applied,
  config: {
    state,
    key_set: state === "configured",
    model: "gpt-6.1-sol",
    models: [{ id: "gpt-6.1-sol", name: "", attachment: false }],
  },
});
const omp = (state: string, applied = false) => ({
  targets: [...pin("/home/me/.omp/agent/models.yml"), ...pin("/home/me/.omp/agent/config.yml")],
  applied,
  config: { state, key_set: state === "configured", model: "gpt-6.1-sol" },
});
const grok = (state: string, applied = false) => ({
  targets: pin("/home/me/.grok/config.toml"),
  applied,
  settings: {
    state,
    key_set: state === "configured",
    model: "gpt-6.1-sol",
    models: [{ model: "gpt-6.1-sol", name: null, context_window: null }],
  },
});
const hermes = (state: string, applied = false) => ({
  targets: pin("/home/me/.hermes/config.yaml"),
  applied,
  config: { state, key_set: state === "configured", model: "gpt-6.1-sol" },
});
const pluginPin = (agent = "/home/me/.pi/agent") => ({
  selected: agent,
  path: "pluxy-provider/.pluxy-adapter.json",
  root: agent,
  link: null,
  target: `${agent}/pluxy-provider/.pluxy-adapter.json`,
  identity: { link: null, root: "2049:11", parent: "2049:12", file: "2049:13" },
  sha256: "5".repeat(64),
});
const plugin = (installed = true) => ({
  installed,
  version: installed ? "1.0.0" : null,
  bundled: "1.0.0",
  update: false,
  foreign: false,
  pin: installed ? pluginPin() : null,
});
const pi = (state: string, applied = false, adapter = plugin(), agent = "/home/me/.pi/agent") => ({
  targets: ["pluxy.json", "settings.json", "pluxy-models.json"].flatMap((f) => pin(`${agent}/${f}`)),
  applied,
  pi: { state, key_set: state === "configured", model: "gpt-6.1-sol", adapter },
});

interface Tool {
  name: string;
  pkg: string;
  page: () => VNode;
  read: (state: string, applied?: boolean) => unknown;
  field: "settings" | "config" | "pi";
}

const TOOLS: Tool[] = [
  {
    name: "Claude Code",
    pkg: "pluxy/claude-code",
    page: () => <ClaudeCodePage />,
    read: (s, a) => claudeCode(s, {}, a),
    field: "settings",
  },
  { name: "Codex", pkg: "pluxy/codex-setup", page: () => <CodexPage />, read: codex, field: "settings" },
  {
    name: "Claude Desktop",
    pkg: "pluxy/claude-desktop",
    page: () => <ClaudeDesktopPage />,
    read: desktop,
    field: "settings",
  },
  { name: "OpenCode", pkg: "pluxy/opencode", page: () => <OpenCodePage />, read: opencode, field: "config" },
  { name: "Oh My Pi", pkg: "pluxy/omp-setup", page: () => <OmpPage />, read: omp, field: "config" },
  { name: "Grok Build", pkg: "pluxy/grok-setup", page: () => <GrokPage />, read: grok, field: "settings" },
  {
    name: "Hermes Agent",
    pkg: "pluxy/hermes-setup",
    page: () => <HermesPage />,
    read: hermes,
    field: "config",
  },
  { name: "Pi", pkg: "pluxy/pi-setup", page: () => <PiPage />, read: (s, a) => pi(s, a), field: "pi" },
];

const refusedRead = (tool: Tool, reason: string) => {
  const read = tool.read("refused") as Record<string, Record<string, unknown>>;
  const field = read[tool.field] ?? {};
  return {
    ...read,
    [tool.field]: { state: "refused", reason, ...(field.adapter ? { adapter: field.adapter } : {}) },
  };
};

async function opened(tool: Tool, state: string, o: ChannelOptions = {}, applied = false) {
  const ch = channel(o);
  const page = await mount(tool.page, ch.invoke);
  expect(ch.reads.length).toBe(1);
  ch.reads[0]?.answer(tool.read(state, applied));
  await settle();
  return { ch, page };
}

const applies = (ch: ReturnType<typeof channel>) => ch.writes.filter((w) => w.op === "apply");
const captures = (ch: ReturnType<typeof channel>) => ch.calls.filter((c) => c.cmd === "client_key_capture");

describe("Connect and its key", () => {
  for (const tool of TOOLS) {
    test(`${tool.name}: with no key for it here, Connect makes one named for the tool, then writes with it`, async () => {
      const { ch, page } = await opened(tool, "not-configured");
      await page.click(`Connect ${tool.name}`);
      expect(captures(ch).map((c) => c.args)).toEqual([{ label: tool.name, client: tool.pkg }]);
      const made = ch.secrets.at(-1) as { id: string };
      expect(applies(ch).map((w) => [w.pkg, w.input.key, w.input.base_url])).toEqual([
        [tool.pkg, made.id, CORE],
      ]);
      const order = ch.calls.map((c) => (c.cmd === "program_call" ? c.args.op : c.cmd));
      expect(order.indexOf("client_key_capture")).toBeLessThan(order.indexOf("apply"));
      expect(applies(ch)[0]?.input.targets).toEqual(
        (tool.read("not-configured") as { targets: unknown }).targets,
      );
      expect(page.text()).toContain(
        `Connected. If ${tool.name} is running, start it again so it reads the new settings.`,
      );
      expect(ch.reads.length).toBe(2);
    });
  }

  test("after Connect and Disconnect, core looks for the tools again so Tools is not stale", async () => {
    const { page } = await opened(TOOLS[0] as Tool, "not-configured");
    expect(page.scans()).toBe(0);
    await page.click("Connect Claude Code");
    expect(page.scans()).toBe(1);
    const on = await opened(TOOLS[0] as Tool, "configured", {}, true);
    await on.page.click("Disconnect");
    expect(on.ch.writes.map((w) => w.op)).toEqual(["clear"]);
    expect(on.page.scans()).toBe(1);
  });

  test("connected to a pluxy elsewhere, a write on this computer does not ask that pluxy to look again", async () => {
    const { page } = await opened(TOOLS[0] as Tool, "not-configured", { mode: "remote" });
    await page.click("Connect Claude Code");
    expect(page.scans()).toBe(0);
  });

  test("a key bound to this add-on and this pluxy is used again, with no new key", async () => {
    const bound = {
      id: "mine",
      label: "Claude Code",
      client_key: { client: "pluxy/claude-code", core: { mode: "local", origin: CORE } },
    };
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured", { secrets: [bound] });
    expect(page.text()).toContain("Created for Claude Code");
    await page.click("Connect Claude Code");
    expect(captures(ch)).toEqual([]);
    expect(applies(ch).map((w) => w.input.key)).toEqual(["mine"]);
  });

  test("a key bound to another pluxy or another add-on is not used: Connect makes one", async () => {
    const secrets = [
      {
        id: "elsewhere",
        label: "Claude Code",
        client_key: { client: "pluxy/claude-code", core: { origin: "http://127.0.0.1:9999" } },
      },
      { id: "codex", label: "Codex", client_key: { client: "pluxy/codex-setup", core: { origin: CORE } } },
    ];
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured", { secrets });
    expect(page.text()).toContain("None yet");
    await page.click("Connect Claude Code");
    expect(captures(ch).length).toBe(1);
    expect(applies(ch).map((w) => w.input.key)).not.toContain("elsewhere");
    expect(applies(ch).map((w) => w.input.key)).not.toContain("codex");
  });

  test("a cancelled key writes nothing and says nothing", async () => {
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured", {
      capture: () => new Error("cancelled"),
    });
    await page.click("Connect Claude Code");
    expect(captures(ch).length).toBe(1);
    expect(applies(ch)).toEqual([]);
    expect(page.text()).not.toContain("Could not make a key");
    expect(page.text()).not.toContain("cancelled");
  });

  test("a key that could not be made writes nothing and says why", async () => {
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured", {
      capture: () => new Error("pluxy refused it"),
    });
    await page.click("Connect Claude Code");
    expect(applies(ch)).toEqual([]);
    expect(page.text()).toContain("Could not make a key for Claude Code. pluxy refused it");
  });

  test("Use an existing key… enters it natively, bound to the add-on, and Connect then uses it", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    ch.reads[0]?.answer(claudeCode("not-configured"));
    await settle();
    await page.click("Use an existing key…");
    const entered = ch.calls.filter((c) => c.cmd === "client_key_enter");
    expect(entered.map((c) => c.args)).toEqual([
      { label: "Claude Code (your key)", client: "pluxy/claude-code" },
    ]);
    expect(ch.calls.some((c) => c.cmd === "vault_secret_add")).toBe(false);
  });
});

describe("the head, by state", () => {
  const scanned = (installed: boolean) => [
    {
      id: "claude-code",
      name: "Claude Code",
      installed,
      version: "2.1.0",
      config: "~/.claude/settings.json",
      state: "not-configured",
    },
  ];
  for (const [what, found, mode, word] of [
    ["installed", scanned(true), "local", "Not connected"],
    ["not installed", scanned(false), "local", "Not installed"],
    ["with pluxy on another computer", scanned(true), "remote", "Not checked"],
  ] as const) {
    test(`not connected, ${what}: ${word}, Connect, nothing to undo`, async () => {
      const ch = channel({ mode });
      const page = await mount(() => <ClaudeCodePage />, ch.invoke, undefined, [...found]);
      ch.reads[0]?.answer(claudeCode("not-configured"));
      await settle();
      expect(page.text()).toContain(word);
      if (mode === "local") expect(page.text()).toContain("2.1.0");
      expect(page.canPress("Connect Claude Code")).toBe(true);
      expect(page.hasButton("Disconnect")).toBe(false);
    });
  }

  test("the first open reads the default file at once and says so until it answers", async () => {
    const ch = channel();
    const page = await mount(() => <CodexPage />, ch.invoke);
    expect(ch.reads.length).toBe(1);
    expect(ch.reads[0]?.input.targets).toBeUndefined();
    expect(page.text()).toContain("Reading Codex's settings…");
    expect(page.canPress("Connect Codex")).toBe(false);
  });

  test("a file pluxy will not change shows Read this file and Restore backup, and no Connect", async () => {
    for (const tool of TOOLS) {
      const ch = channel();
      const page = await mount(tool.page, ch.invoke);
      ch.reads[0]?.answer(refusedRead(tool, "it is not JSON"));
      await settle();
      expect(page.text()).toContain("Can't change");
      expect(page.text()).toContain(`so ${tool.name} stays as it is.`);
      expect(page.text()).toContain("Why: it is not JSON");
      expect(page.canPress("Read this file")).toBe(true);
      expect(page.canPress("Restore backup")).toBe(true);
      expect(page.hasButton(`Connect ${tool.name}`)).toBe(false);
      expect(page.hasButton("Connect again")).toBe(false);
      expect(page.hasButton("Disconnect")).toBe(false);
    }
  });

  test("Restore backup with nothing to restore says so in plain words", async () => {
    const ch = channel({
      ops: { restore: () => new Error("refused: claude-code is not applied to these targets") },
    });
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    ch.reads[0]?.answer({ ...claudeCode("refused"), settings: { state: "refused", reason: "bad" } });
    await settle();
    await page.click("Restore backup");
    expect(ch.writes.map((w) => w.op)).toEqual(["restore"]);
    expect(page.text()).toContain("There is no copy from before pluxy changed this file.");
  });

  test("settings that point elsewhere say where, with Connect again", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    ch.reads[0]?.answer(claudeCode("needs-update", { base_url: "http://127.0.0.1:9999" }, true));
    await settle();
    expect(page.text()).toContain("Points elsewhere");
    expect(page.text()).toContain(
      "Claude Code's settings point at http://127.0.0.1:9999, not at this pluxy.",
    );
    expect(page.canPress("Connect again")).toBe(true);
    expect(page.canPress("Disconnect")).toBe(true);
  });

  test("tampered add-on read error says files changed and links to Add-ons without showing the path", async () => {
    for (const reason of [
      "/home/me/.local/share/pluxy/addons/pluxy/claude-code changed since it was installed",
      "files in /tmp/addon changed since they were installed",
    ]) {
      const ch = channel();
      const page = await mount(() => <ClaudeCodePage />, ch.invoke);
      ch.reads[0]?.fail(reason);
      await settle();
      expect(page.text()).toContain(
        "The Claude Code add-on's files changed after it was installed, so the app won't run it. Install it again from Add-ons.",
      );
      expect(page.text()).not.toContain("/home/me/.local/share/pluxy");
      expect(page.text()).not.toContain("/tmp/addon");
      expect(page.text()).not.toContain("Could not read Claude Code's settings.");
      const openAddons = all(page.root, "a").find((a) => a.textContent === "Open Add-ons");
      expect(openAddons?.getAttribute("href")).toBe("#/device");
    }
  });

  const LEFT = "Remove pluxy's settings";
  const leftBehind = async (tool: Tool, state: string) => {
    const ch = channel();
    const page = await mount(tool.page, ch.invoke);
    ch.reads[0]?.answer({ ...(tool.read(state) as object), can_undo: true, settings_left: true });
    await settle();
    return { ch, page };
  };

  for (const tool of TOOLS) {
    test(`${tool.name}: a connect that did not finish says its settings are still in the file and takes them out`, async () => {
      for (const state of ["needs-update", "not-configured"]) {
        const { ch, page } = await leftBehind(tool, state);
        const head = page.text();
        expect(head).toContain(
          `Connecting did not finish, and pluxy's settings are still in ${tool.name}'s file.`,
        );
        expect(head).toContain("Not connected");
        expect(head).not.toContain("Points elsewhere");
        expect(head).not.toContain("not at this pluxy");
        expect(page.canPress(`Connect ${tool.name}`)).toBe(true);
        expect(page.hasButton("Disconnect")).toBe(false);
        await page.click(LEFT);
        expect(ch.writes.map((w) => w.op)).toEqual(["clear"]);
        expect(page.text()).toContain(`pluxy's settings are out of ${tool.name}'s file.`);
      }
    });
  }

  test("a connect that stops partway offers to take its settings out at once", async () => {
    const stopped = "pluxy/claude-code stopped before it answered apply";
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured", {
      ops: { apply: () => new Error(stopped) },
    });
    await page.click("Connect Claude Code");
    expect(page.text()).toContain(stopped);
    expect(page.hasButton(LEFT)).toBe(false);
    ch.reads[1]?.fail("pluxy/claude-code crashed (signal: 9); a call may restart it in 1 ms");
    await settle();
    await new Promise((done) => setTimeout(done, 20));
    await settle();
    ch.reads[2]?.answer({ ...claudeCode("needs-update"), can_undo: true, settings_left: true });
    await settle();
    expect(page.text()).toContain(stopped);
    expect(page.text()).toContain("pluxy's settings are still in Claude Code's file.");
    await page.click(LEFT);
    expect(ch.writes.map((w) => w.op)).toEqual(["apply", "clear"]);
  });

  test("a failed connect that left nothing keeps the page as it was read", async () => {
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured", {
      ops: { apply: () => new Error("settings.json changed since it was read") },
    });
    await page.click("Connect Claude Code");
    const before = page.text();
    ch.reads[1]?.answer(claudeCode("configured"));
    await settle();
    expect(page.text()).toBe(before);
    expect(page.hasButton(LEFT)).toBe(false);
  });

  test("a tool that works although its connect did not finish is connected, and can be disconnected", async () => {
    const { ch, page } = await leftBehind(TOOLS[0] as Tool, "configured");
    expect(page.text()).not.toContain("Connecting did not finish");
    expect(page.hasButton(LEFT)).toBe(false);
    await page.click("Disconnect");
    expect(ch.writes.map((w) => w.op)).toEqual(["clear"]);
  });

  test("nothing is offered once pluxy's settings are out of the file", async () => {
    const ch = channel();
    const page = await mount(() => <CodexPage />, ch.invoke);
    ch.reads[0]?.answer({ ...codex("not-configured"), can_undo: true, settings_left: false });
    await settle();
    expect(page.hasButton(LEFT)).toBe(false);
    expect(page.text()).not.toContain("Connecting did not finish");
  });

  test("Claude Desktop honours applied: Disconnect only when pluxy changed the files", async () => {
    const yes = await opened(TOOLS[2] as Tool, "configured", {}, true);
    expect(yes.page.text()).toContain("Connected");
    expect(yes.page.canPress("Disconnect")).toBe(true);
    await yes.page.click("Disconnect");
    expect(yes.ch.writes.map((w) => w.op)).toEqual(["clear"]);
    expect(yes.page.text()).not.toContain("Yes, disconnect");
    const no = await opened(TOOLS[2] as Tool, "configured", {}, false);
    expect(no.page.text()).toContain("Connected");
    expect(no.page.hasButton("Disconnect")).toBe(false);
  });

  test("Claude Desktop with no settings folder offers to create it", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeDesktopPage />, ch.invoke);
    ch.reads[0]?.fail(`${MISSING_LIBRARY}: /home/me/.config/Claude-3p/configLibrary`);
    await settle();
    expect(page.text()).toContain("Claude Desktop has not made its settings folder yet.");
    expect(page.text()).not.toContain("Could not read");
    await page.click("Create settings folder");
    expect(ch.writes.map((w) => w.op)).toEqual(["folders"]);
    expect(ch.reads.length).toBe(2);
  });

  const unmade = (file: string) => ({
    selected: file,
    link: null,
    target: file,
    identity: { link: null, parent: null, file: null },
    sha256: null,
  });
  for (const [name, read, button, line, about] of [
    [
      "Claude Code",
      { ...claudeCode("not-configured"), targets: [unmade(SETTINGS)], create_folder: "/home/me/.claude" },
      "Connect Claude Code",
      "Claude Code has not run here yet. Connect makes its folder.",
      [
        "Before you start it",
        "When Claude Code first starts, it asks you to pick a text style and whether you trust your project folder, but not to sign in.",
      ],
    ],
    [
      "Codex",
      {
        ...codex("not-configured"),
        targets: ["config.toml", "pluxy-model-catalog.json", "auth.json"].map((f) =>
          unmade(`/home/me/.codex/${f}`),
        ),
        create_folder: "/home/me/.codex",
      },
      "Connect Codex",
      "Codex has not run here yet. Connect makes its folder.",
      null,
    ],
    [
      "Pi",
      {
        ...pi("not-configured", false, plugin(false)),
        targets: ["pluxy.json", "settings.json", "pluxy-models.json"].map((f) =>
          unmade(`/home/me/.pi/agent/${f}`),
        ),
        create_folder: "/home/me/.pi/agent",
      },
      "Install plugin",
      "Pi has not run here yet. Install plugin makes its folder and connects Pi.",
      null,
    ],
  ] as const) {
    test(`${name} that has never run here: not connected, and Connect makes its folder in the same write`, async () => {
      const ch = channel();
      const page = await mount(TOOLS.find((t) => t.name === name)?.page as () => VNode, ch.invoke);
      ch.reads[0]?.answer(read);
      await settle();
      expect(page.text()).toContain(line);
      if (about) {
        await page.info(about[0]);
        expect(page.text()).toContain(about[1]);
      }
      expect(page.text()).not.toContain("Could not read");
      expect(page.text()).not.toContain("run Claude Code once");
      await page.click(button);
      expect(applies(ch).map((w) => [w.input.create_folder, w.input.targets])).toEqual([
        [read.create_folder, read.targets],
      ]);
      expect(ch.writes.map((w) => w.op)).toEqual(["apply"]);
    });
  }

  test("Claude Code's folder made: Connect names no folder to make", async () => {
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured");
    expect(page.text()).not.toContain("has not run here yet");
    await page.click("Connect Claude Code");
    expect(applies(ch).map((w) => "create_folder" in w.input)).toEqual([false]);
  });

  test("Codex's folder made: Connect names no folder to make", async () => {
    const { ch, page } = await opened(TOOLS[1] as Tool, "not-configured");
    expect(page.text()).not.toContain("has not run here yet");
    await page.click("Connect Codex");
    expect(applies(ch).map((w) => "create_folder" in w.input)).toEqual([false]);
  });

  test("a read that fails says so, with Try again", async () => {
    const ch = channel();
    const page = await mount(() => <CodexPage />, ch.invoke);
    ch.reads[0]?.fail("disk exploded");
    await settle();
    expect(page.text()).toContain("Could not read Codex's settings. Disk exploded");
    await page.click("Try again");
    expect(ch.reads.length).toBe(2);
  });

  test("an add-on error shows the message Rust sends without a protocol code, and a cancel stops quietly", async () => {
    const claude = channel();
    const claudePage = await mount(() => <ClaudeCodePage />, claude.invoke);
    claude.reads[0]?.fail(
      "/home/me/.claude does not exist yet: run Claude Code once (it makes the folder), then read the settings again",
    );
    await settle();
    expect(claudePage.text()).toContain(
      "Could not read Claude Code's settings. /home/me/.claude does not exist yet: run Claude Code once (it makes the folder), then read the settings again",
    );
    expect(claudePage.text()).not.toMatch(/invalid_request/i);

    const pi = channel();
    const piPage = await mount(() => <PiPage />, pi.invoke);
    pi.reads[0]?.fail("What the add-on looked for could not be found.");
    await settle();
    expect(piPage.text()).toContain(
      "Could not read Pi's settings. What the add-on looked for could not be found.",
    );
    expect(piPage.text()).not.toMatch(/not_found/i);

    const { page } = await opened(TOOLS[0] as Tool, "not-configured", {
      ops: { apply: () => new Error("settings.json is read-only") },
    });
    await page.click("Connect Claude Code");
    expect(page.text()).toContain("settings.json is read-only");
    expect(page.text()).not.toMatch(/permission:/i);

    const { page: cancelPage } = await opened(TOOLS[0] as Tool, "not-configured", {
      ops: { apply: () => new Error("cancelled: confirmation window closed by desktop") },
    });
    await cancelPage.click("Connect Claude Code");
    expect(cancelPage.text()).not.toContain("confirmation window closed by desktop");
    expect(cancelPage.text()).not.toMatch(/cancelled/i);
  });
});

describe("the add-on first", () => {
  test("an add-on that is off says so and offers Turn it on, before any read", async () => {
    const catalog = catalogOf(ADDONS.map((id) => ({ id, enabled: id !== "pluxy/claude-code" })));
    const ch = channel({ catalog });
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    expect(ch.reads).toEqual([]);
    expect(page.text()).toContain("To connect Claude Code, the app needs its Claude Code add-on.");
    await page.click("Turn it on");
    expect(ch.calls.filter((c) => c.cmd === "device_enable").map((c) => c.args)).toEqual([
      { id: "pluxy/claude-code", enabled: true },
    ]);
  });

  test("answering No to Turn it on on a tool page stops quietly", async () => {
    const catalog = catalogOf(ADDONS.map((id) => ({ id, enabled: id !== "pluxy/claude-code" })));
    const ch = channel({ catalog });
    const invoke = (cmd: string, args?: Record<string, unknown>) =>
      cmd === "device_enable"
        ? Promise.reject("native enable cancelled; pluxy/claude-code stays disabled")
        : ch.invoke(cmd, args);
    const page = await mount(() => <ClaudeCodePage />, invoke);
    await page.click("Turn it on");
    expect(page.text()).not.toContain("native enable cancelled");
    expect(page.text()).not.toContain("stays disabled");
    expect(page.canPress("Turn it on")).toBe(true);
  });

  test("a missing add-on links to Add-ons and reads nothing", async () => {
    const ch = channel({
      catalog: catalogOf(ADDONS.filter((id) => id !== "pluxy/codex-setup").map((id) => ({ id }))),
    });
    const page = await mount(() => <CodexPage />, ch.invoke);
    expect(ch.reads).toEqual([]);
    expect(page.text()).toContain("To connect Codex, the app needs its Codex add-on.");
    expect(page.text()).toContain("Open Add-ons");
    expect(page.hasButton("Turn it on")).toBe(false);
  });

  test("safe mode says tool add-ons are paused and reads nothing", async () => {
    const ch = channel({ catalog: catalogOf(undefined, true) });
    const page = await mount(() => <ClaudeDesktopPage />, ch.invoke);
    expect(ch.reads).toEqual([]);
    expect(page.text()).toContain("Safe mode is on, so tool add-ons are paused.");
  });

  test("without the Launcher add-on, Start says what it needs", async () => {
    const ch = channel({
      catalog: catalogOf(ADDONS.filter((id) => id !== "pluxy/execution").map((id) => ({ id }))),
    });
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    expect(page.text()).toContain("Starting Claude Code from here needs the Launcher add-on.");
  });
});

const coreChose = (
  models: Partial<Record<"opus" | "sonnet" | "haiku" | "fable", string>>,
  more: Record<string, unknown> = {},
) => ({
  models: {
    opus: "claude-opus-5-5",
    sonnet: "claude-sonnet-5-5",
    haiku: "claude-haiku-5-5",
    fable: "",
    ...models,
  },
  startup_model: "",
  subagent_model: "",
  ...more,
});

describe("models", () => {
  test("a model pluxy's accounts do not serve has its line, and Connect still writes it", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    ch.reads[0]?.answer(claudeCode("not-configured", { opus: "claude-opus-9" }));
    await settle();
    expect(page.text()).toContain("Your accounts do not offer claude-opus-9.");
    expect(page.text()).not.toContain("Your accounts do not offer claude-sonnet-5-5.");
    expect(page.text()).not.toContain("Your accounts do not offer opus.");
    await page.click("Connect Claude Code");
    expect(applies(ch).map((w) => w.input.opus)).toEqual(["claude-opus-9"]);
  });

  test("a file pluxy has not set up shows the models core chose when Claude Code's own are not served, and Connect writes them", async () => {
    const ch = channel();
    const asked: unknown[] = [];
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, ["fake-gpt-1", "fake-gpt-mini"], [], {
      claudeCodeModels: (settings) => {
        asked.push(settings);
        return coreChose(
          { opus: "fake-gpt-mini", sonnet: "fake-gpt-mini", haiku: "fake-gpt-mini" },
          { startup_model: "opus", preselected: "fake-gpt-mini" },
        );
      },
    });
    const read = claudeCode("not-configured", { opus: "", sonnet: "", haiku: "" });
    ch.reads[0]?.answer(read);
    await settle();
    expect(asked).toEqual([read.settings]);
    await page.info("Model mappings");
    expect(page.text()).toContain("start as the nearest model they do serve.");
    expect(page.text()).not.toContain("Your accounts do not offer");
    expect([page.shown("Opus"), page.shown("Sonnet"), page.shown("Haiku")]).toEqual([
      "fake-gpt-mini",
      "fake-gpt-mini",
      "fake-gpt-mini",
    ]);
    await page.click("Connect Claude Code");
    const input = applies(ch)[0]?.input;
    expect([input?.opus, input?.sonnet, input?.haiku]).toEqual([
      "fake-gpt-mini",
      "fake-gpt-mini",
      "fake-gpt-mini",
    ]);
  });

  test("a file pluxy has not set up keeps Claude Code's own names when pluxy serves no model, and Connect writes them", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, []);
    ch.reads[0]?.answer(claudeCode("not-configured", { opus: "", sonnet: "", haiku: "" }));
    await settle();
    await page.info("Model mappings");
    expect(page.text()).not.toContain("start as the nearest model they do serve.");
    expect(page.shown("Opus")).toBe("claude-opus-5-5");
    await page.click("Connect Claude Code");
    const input = applies(ch)[0]?.input;
    expect([input?.opus, input?.sonnet, input?.haiku]).toEqual([
      "claude-opus-5-5",
      "claude-sonnet-5-5",
      "claude-haiku-5-5",
    ]);
  });

  test("a file pluxy already set up shows what core replaced, and Save puts those in place of the rest", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, ["fake-gpt-1", "my-sonnet"], [], {
      claudeCodeModels: () =>
        coreChose(
          { opus: "my-sonnet", sonnet: "my-sonnet", haiku: "my-sonnet" },
          {
            replaced: [
              { what: "opus", from: "my-opus", to: "my-sonnet" },
              { what: "haiku", from: "my-haiku", to: "my-sonnet" },
            ],
          },
        ),
    });
    ch.reads[0]?.answer(
      claudeCode("configured", { opus: "my-opus", sonnet: "my-sonnet", haiku: "my-haiku" }),
    );
    await settle();
    await page.info("Model mappings");
    expect(page.text()).not.toContain("start as the nearest model they do serve.");
    expect(page.text()).toContain(
      "Opus was my-opus, which pluxy does not serve, so it now shows my-sonnet. Haiku was my-haiku, which pluxy does not serve, so it now shows my-sonnet. Save puts these in Claude Code's settings.",
    );
    expect(page.text()).not.toContain("Sonnet was");
    expect([page.shown("Opus"), page.shown("Sonnet"), page.shown("Haiku")]).toEqual([
      "my-sonnet",
      "my-sonnet",
      "my-sonnet",
    ]);
    await page.click("Save");
    const input = applies(ch)[0]?.input;
    expect([input?.opus, input?.sonnet, input?.haiku]).toEqual(["my-sonnet", "my-sonnet", "my-sonnet"]);
  });

  test("a file the models are as core would pick shows them as they are, with no notice", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, SERVED, [], {
      claudeCodeModels: () => coreChose({}),
    });
    ch.reads[0]?.answer(claudeCode("configured"));
    await settle();
    expect(page.text()).not.toContain("which pluxy does not serve");
    expect([page.shown("Opus"), page.shown("Sonnet"), page.shown("Haiku")]).toEqual([
      "claude-opus-5-5",
      "claude-sonnet-5-5",
      "claude-haiku-5-5",
    ]);
  });

  test("a file pluxy already set up keeps its models when pluxy serves none", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, []);
    ch.reads[0]?.answer(
      claudeCode("configured", { opus: "my-opus", sonnet: "my-sonnet", haiku: "my-haiku" }),
    );
    await settle();
    expect(page.text()).not.toContain("which pluxy does not serve");
    expect(page.shown("Opus")).toBe("my-opus");
    expect(page.shown("Haiku")).toBe("my-haiku");
  });

  test("Claude Code model pickers offer every served model whatever they hold, and Other model lets a custom name be typed", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, ["walk-model-1", "walk-model-2"], [], {
      claudeCodeModels: () =>
        coreChose(
          { opus: "walk-model-2", sonnet: "walk-model-2", haiku: "walk-model-2" },
          { startup_model: "opus" },
        ),
    });
    ch.reads[0]?.answer(claudeCode("not-configured", { opus: "", sonnet: "", haiku: "" }));
    await settle();

    const selectOf = (label: string) =>
      all(page.root, "select").find(
        (s) => s.getAttribute("aria-label") === label || s.getAttribute("aria-label") === `Choose ${label}`,
      );
    const optionValues = (sel: ReturnType<typeof selectOf>) =>
      sel ? all(sel, "option").map((o) => o.value) : [];

    const opusSelect = selectOf("Opus");
    expect(opusSelect).toBeDefined();
    expect(opusSelect?.value).toBe("walk-model-2");
    expect(optionValues(opusSelect)).toContain("walk-model-1");
    expect(optionValues(opusSelect)).toContain("walk-model-2");

    await page.select("Opus", "walk-model-1");
    expect(selectOf("Opus")?.value).toBe("walk-model-1");

    const fableSelect = selectOf("Fable");
    expect(fableSelect).toBeDefined();
    expect(fableSelect?.value).toBe("");
    expect(optionValues(fableSelect)).toContain("");
    expect(optionValues(fableSelect)).toContain("walk-model-1");
    expect(optionValues(fableSelect)).toContain("walk-model-2");

    const startsSelect = selectOf("Starts with");
    expect(startsSelect).toBeDefined();
    expect(startsSelect?.value).toBe("opus");
    expect(optionValues(startsSelect)).toContain("opus");
    expect(optionValues(startsSelect)).toContain("walk-model-1");
    expect(optionValues(startsSelect)).toContain("walk-model-2");

    await page.select("Sonnet", "Other model…");
    await page.type("Sonnet", "claude-sonnet-9");
    await settle();
    expect(page.shown("Sonnet")).toBe("claude-sonnet-9");
    expect(optionValues(selectOf("Sonnet"))).toContain("walk-model-1");
    expect(optionValues(selectOf("Sonnet"))).toContain("walk-model-2");

    await page.select("Sonnet", "walk-model-2");
    expect(selectOf("Sonnet")?.value).toBe("walk-model-2");

    const text = page.text();
    expect(text.indexOf("Starts with")).toBeLessThan(text.indexOf("Model mappings"));
    expect(text.indexOf("Subagents")).toBeLessThan(text.indexOf("Model mappings"));
    expect(text.indexOf("Model mappings")).toBeLessThan(text.indexOf("Opus"));

    await page.click("Connect Claude Code");
    const input = applies(ch)[0]?.input;
    expect([input?.opus, input?.sonnet, input?.haiku]).toEqual([
      "walk-model-1",
      "walk-model-2",
      "walk-model-2",
    ]);
  });

  test("Claude Code 1M note matches default and typed windows and drops unverified claims", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, ["walk-model-1"]);
    ch.reads[0]?.answer(claudeCode("not-configured", { opus: "", sonnet: "", haiku: "" }));
    await settle();
    expect(page.text()).toContain("1M context");
    await page.info("Model mappings");
    expect(page.text()).toContain("[1m]");
    expect(page.text()).toContain("1,000,000");
    expect(page.text()).toContain("200,000");
    expect(page.text()).not.toContain("Claude Code may still add");
    const appCss = await Bun.file(new URL("../src/app.css", import.meta.url)).text();
    expect(appCss).not.toMatch(/\.setting-control\s+\.switch\b/);
    const toolCss = await Bun.file(new URL("../src/toolPage.css", import.meta.url)).text();
    expect(toolCss).toMatch(/\.tool-model.*:is\(input,\s*select\)/);

    await page.open("Context and auto-compaction");
    await page.type("Auto-compact window", "272000");
    await settle();
    expect(page.text()).toContain(
      "Your auto-compact window stays at 272,000 tokens until you change it below.",
    );
    expect(page.text()).not.toContain("sets it to 1,000,000 tokens");

    const chTyped = channel();
    const pageTyped = await mount(() => <ClaudeCodePage />, chTyped.invoke, ["walk-model-1"]);
    chTyped.reads[0]?.answer(claudeCode("configured", { max_context_tokens: 272000 }));
    await settle();
    await pageTyped.info("Model mappings");
    expect(pageTyped.text()).toContain(
      "Your auto-compact window stays at 272,000 tokens until you change it below.",
    );
  });

  test("Claude Code hides Fable's 1M switch while Same as Sonnet and clears it when Fable is reset", async () => {
    const rowOf = (root: Mounted["root"], name: string) =>
      all(root, "div").find(
        (d) =>
          d.getAttribute("data-part") === "setting-row" &&
          all(d, "span").some((s) => s.getAttribute("class") === "setting-name" && s.textContent === name),
      );
    const toggle = async (sw: ReturnType<typeof all>[number] | undefined, on: boolean) => {
      if (!sw) throw new Error("missing switch");
      sw.checked = on;
      await act(async () => {
        sw.dispatchEvent(new Event("change"));
      });
      await settle();
    };

    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, ["walk-model-1", "walk-model-2"]);
    ch.reads[0]?.answer(
      claudeCode("not-configured", { opus: "", sonnet: "", haiku: "", fable: "", fable_1m: true }),
    );
    await settle();

    const fableRow = rowOf(page.root, "Fable");
    expect(fableRow).toBeDefined();
    expect(
      all(fableRow as NonNullable<typeof fableRow>, "input").filter(
        (i) => i.getAttribute("role") === "switch",
      ).length,
    ).toBe(0);
    expect(fableRow?.textContent).toContain("Follows Sonnet's 1M context switch.");

    await page.select("Fable", "walk-model-2");
    const fableSwitch = () =>
      all(rowOf(page.root, "Fable") as NonNullable<typeof fableRow>, "input").find(
        (i) => i.getAttribute("role") === "switch",
      );
    expect(fableSwitch()).toBeDefined();
    expect(rowOf(page.root, "Fable")?.textContent).not.toContain("Follows Sonnet's 1M context switch.");

    await toggle(fableSwitch(), true);
    await page.click("Connect Claude Code");
    expect(applies(ch)[0]?.input).toMatchObject({
      fable: "walk-model-2",
      fable_1m: true,
      max_context_tokens: 1000000,
    });
    ch.pending()?.answer(
      claudeCode("configured", {
        opus: "walk-model-1",
        sonnet: "walk-model-1",
        haiku: "walk-model-1",
        fable: "walk-model-2",
        fable_1m: true,
        max_context_tokens: 1000000,
      }),
    );
    await settle();

    await page.select("Fable", "Same as Sonnet");
    expect(fableSwitch()).toBeUndefined();
    expect(rowOf(page.root, "Fable")?.textContent).toContain("Follows Sonnet's 1M context switch.");
    await page.click("Save");
    expect(applies(ch)[1]?.input).toMatchObject({
      fable: "",
      fable_1m: false,
      max_context_tokens: 200000,
    });
  });

  test("Claude Code 1M switches send *_1m and update only default max_context_tokens", async () => {
    const switchIn = (root: Mounted["root"], rowName: string) => {
      const row = all(root, "div").find(
        (d) =>
          d.getAttribute("data-part") === "setting-row" &&
          all(d, "span").some((s) => s.getAttribute("class") === "setting-name" && s.textContent === rowName),
      );
      const sw = row ? all(row, "input").find((i) => i.getAttribute("role") === "switch") : undefined;
      if (!sw) throw new Error(`no switch in ${rowName}`);
      return sw;
    };
    const toggle = async (root: Mounted["root"], rowName: string, on: boolean) => {
      const sw = switchIn(root, rowName);
      sw.checked = on;
      await act(async () => {
        sw.dispatchEvent(new Event("change"));
      });
      await settle();
    };

    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, ["walk-model-1"]);
    ch.reads[0]?.answer(claudeCode("not-configured", { opus: "", sonnet: "", haiku: "" }));
    await settle();

    await toggle(page.root, "Opus", true);
    await page.click("Connect Claude Code");
    expect(applies(ch)[0]?.input).toMatchObject({
      opus_1m: true,
      sonnet_1m: false,
      haiku_1m: false,
      fable_1m: false,
      max_context_tokens: 1000000,
    });
    ch.pending()?.answer(
      claudeCode("configured", {
        opus: "walk-model-1",
        sonnet: "walk-model-1",
        haiku: "walk-model-1",
        opus_1m: true,
        max_context_tokens: 1000000,
      }),
    );
    await settle();

    await toggle(page.root, "Opus", false);
    await page.click("Save");
    expect(applies(ch)[1]?.input).toMatchObject({
      opus_1m: false,
      max_context_tokens: 200000,
    });
    ch.pending()?.answer(
      claudeCode("configured", {
        opus: "walk-model-1",
        sonnet: "walk-model-1",
        haiku: "walk-model-1",
        opus_1m: false,
        max_context_tokens: 200000,
      }),
    );
    await settle();

    await page.open("Context and auto-compaction");
    await page.type("Auto-compact window", "272000");
    await settle();
    await toggle(page.root, "Sonnet", true);
    await page.click("Save");
    expect(applies(ch)[2]?.input).toMatchObject({
      sonnet_1m: true,
      max_context_tokens: 272000,
    });
    ch.pending()?.answer(
      claudeCode("configured", {
        opus: "walk-model-1",
        sonnet: "walk-model-1",
        haiku: "walk-model-1",
        sonnet_1m: true,
        max_context_tokens: 272000,
      }),
    );
    await settle();

    await toggle(page.root, "Sonnet", false);
    await page.click("Save");
    expect(applies(ch)[3]?.input).toMatchObject({
      sonnet_1m: false,
      max_context_tokens: 272000,
    });
  });

  test("an unserved model warning says what to do, with or without served models", async () => {
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, ["walk-model-1"]);
    ch.reads[0]?.answer(claudeCode("not-configured", { opus: "claude-opus-9" }));
    await settle();
    expect(page.text()).toContain(
      "Your accounts do not offer claude-opus-9. Choose a served model, or add an account that offers it; Connect still saves this name.",
    );

    const chNone = channel();
    const pageNone = await mount(() => <ClaudeCodePage />, chNone.invoke, []);
    chNone.reads[0]?.answer(claudeCode("not-configured", { opus: "claude-opus-9" }));
    await settle();
    expect(pageNone.text()).toContain(
      "Your accounts do not offer claude-opus-9. Add an account that offers it on Accounts; Connect still saves this name.",
    );
  });

  test("Codex clears what an import could not bring once its files are read again", async () => {
    const ch = channel({ ops: { import: () => ({ models: [], missing: ["odd-model"] }) } });
    const page = await mount(() => <CodexPage />, ch.invoke);
    ch.reads[0]?.answer(codex("not-configured"));
    await settle();
    await page.click("Import models from pluxy");
    expect(page.text()).toContain("Codex has no template for: odd-model");
    await page.click("Read this file");
    ch.pending()?.answer(codex("not-configured"));
    await settle();
    expect(page.text()).not.toContain("odd-model");
  });

  test("Codex says nothing about a provider change, because Connect keeps the provider it has", async () => {
    const ch = channel();
    const page = await mount(() => <CodexPage />, ch.invoke);
    const read = codex("not-configured") as { settings: Record<string, unknown> };
    ch.reads[0]?.answer({ ...read, settings: { ...read.settings, provider: "openai" } });
    await settle();
    const text = page.text();
    expect(text).not.toContain("conversations started with");
    expect(text).not.toContain("Remote compaction");
  });

  test("Codex's Connect is held, with its reason, until a default model from the list is chosen", async () => {
    const ch = channel();
    const page = await mount(() => <CodexPage />, ch.invoke);
    const read = codex("not-configured") as { settings: Record<string, unknown> };
    ch.reads[0]?.answer({ ...read, settings: { ...read.settings, models: [], model: null } });
    await settle();
    expect(page.text()).toContain("Import models from pluxy, then choose a default model.");
    expect(page.hasButton("Connect Codex")).toBe(true);
    expect(page.canPress("Connect Codex")).toBe(false);
    await page.open("Settings file, key and backups");
    await page.click("Read this file");
    ch.pending()?.answer(codex("not-configured"));
    await settle();
    expect(page.text()).not.toContain("Import models from pluxy, then choose a default model.");
    expect(page.canPress("Connect Codex")).toBe(true);
  });

  for (const [name, page, read] of [
    ["Codex", () => <CodexPage />, codex("not-configured")],
    ["Claude Desktop", () => <ClaudeDesktopPage />, desktop("not-configured")],
    ["OpenCode", () => <OpenCodePage />, opencode("not-configured")],
  ] as const) {
    test(`${name}: Remove model asks first`, async () => {
      const ch = channel();
      const mounted = await mount(page, ch.invoke);
      ch.reads[0]?.answer(read);
      await settle();
      const before = mounted.text();
      await mounted.click("Remove model");
      expect(mounted.text()).toContain("Yes, remove model");
      expect(mounted.text()).toContain("from the list?");
      await mounted.click("Cancel");
      expect(mounted.text()).toBe(before);
      await mounted.click("Remove model");
      await mounted.click("Yes, remove model");
      expect(mounted.hasButton("Remove model")).toBe(false);
    });
  }
});

const NEVER = [
  /enable add-on/i,
  /this machine/i,
  /\bcore\b/i,
  /\bCLI\b/,
  /client key/i,
  /curated/i,
  /native confirmation/i,
  /upstream model/i,
  /role models/i,
  /agent program path/i,
  /\bvault\b/i,
  /pluxy key add/i,
  /config panel/i,
];

describe("words", () => {
  for (const tool of TOOLS) {
    for (const state of ["not-configured", "configured", "needs-update", "refused"]) {
      test(`${tool.name}, ${state}: no word from the never list`, async () => {
        const { page } = await opened(tool, state, {}, true);
        await page.open("Settings file, key and backups");
        for (const word of NEVER) expect(page.text()).not.toMatch(word);
      });
    }
    test(`${tool.name}, failed read and failed write in the native side's own words: no word from the never list`, async () => {
      const failed = channel();
      const a = await mount(tool.page, failed.invoke);
      failed.reads[0]?.fail("the core at http://127.0.0.1:8317 refused: core's vault is locked");
      await settle();
      expect(a.text()).toContain("Could not read");
      for (const word of NEVER) expect(a.text()).not.toMatch(word);
      const { page } = await opened(tool, "not-configured", {
        ops: { apply: () => new Error("core refused the client key: its native confirmation timed out") },
      });
      await page.click(`Connect ${tool.name}`);
      expect(page.text()).toContain("pluxy refused the key: its confirmation window timed out");
      for (const word of NEVER) expect(page.text()).not.toMatch(word);
    });
    test(`${tool.name}, add-on off: no word from the never list`, async () => {
      const ch = channel({ catalog: catalogOf(ADDONS.map((id) => ({ id, enabled: id !== tool.pkg }))) });
      const page = await mount(tool.page, ch.invoke);
      for (const word of NEVER) expect(page.text()).not.toMatch(word);
    });
  }
});

describe("readExtraTools", () => {
  async function extra(
    readings: Record<string, unknown>,
    catalog = catalogOf(),
    found?: Parameters<typeof readExtraTools>[1],
  ) {
    const ch = channel();
    installWindow(ch.invoke);
    const out = readExtraTools(catalog, found);
    for (let i = 0; i < 20 && ch.reads.length < Object.keys(readings).length; i++) await Promise.resolve();
    await new Promise((r) => setTimeout(r, 0));
    for (const r of ch.reads) {
      const body = readings[r.pkg];
      if (body instanceof Error) r.fail(body.message);
      else r.answer(body);
    }
    return { ch, tools: await out };
  }
  const reading = (state: string, key: "settings" | "config" = "settings", reason?: string) => ({
    targets: pin("/home/me/file"),
    applied: false,
    [key]: { state, ...(reason ? { reason } : {}) },
  });

  test("a reading with settings in it says the tool is installed, and how it stands", async () => {
    const { ch, tools } = await extra({
      "pluxy/claude-desktop": reading("configured"),
      "pluxy/grok-setup": reading("needs-update"),
      "pluxy/hermes-setup": reading("refused", "config", "not YAML"),
    });
    expect(ch.reads.every((r) => r.input.base_url === CORE)).toBe(true);
    expect(
      tools.map((t) => [t.client.id, t.client.installed, t.client.state, t.unchecked, t.reason]),
    ).toEqual([
      ["claude-desktop", true, "configured", false, undefined],
      ["grok-build", true, "needs-update", false, undefined],
      ["hermes", true, "refused", false, "not YAML"],
    ]);
  });

  test("nothing set up, or no reading at all, is unchecked", async () => {
    const off = catalogOf(
      ADDONS.filter((id) => id !== "pluxy/hermes-setup").map((id) => ({
        id,
        enabled: id !== "pluxy/grok-setup",
      })),
    );
    const { ch, tools } = await extra({ "pluxy/claude-desktop": reading("not-configured") }, off);
    expect(ch.reads.map((r) => r.pkg)).toEqual(["pluxy/claude-desktop"]);
    expect(tools.map((t) => [t.client.id, t.client.installed, t.client.state, t.unchecked])).toEqual([
      ["claude-desktop", false, "unchecked", true],
      ["grok-build", false, "unchecked", true],
      ["hermes", false, "unchecked", true],
    ]);
  });

  test("a failed reading is unchecked too", async () => {
    const { tools } = await extra({
      "pluxy/claude-desktop": new Error("boom"),
      "pluxy/grok-setup": reading("configured"),
      "pluxy/hermes-setup": reading("configured", "config"),
    });
    expect(tools[0]?.unchecked).toBe(true);
    expect(tools[0]?.client.state).toBe("unchecked");
  });

  test("with pluxy's own look at this computer, nothing set up reads as installed or not", async () => {
    const found = [
      {
        id: "claude-desktop",
        name: "Claude Desktop",
        installed: true,
        version: "1.2",
        config: "~/.config/Claude-3p",
        state: "unchecked" as const,
      },
      {
        id: "grok-build",
        name: "Grok Build",
        installed: false,
        config: "~/.grok/config.toml",
        state: "unchecked" as const,
      },
      {
        id: "hermes",
        name: "Hermes Agent",
        installed: false,
        config: "~/.hermes/config.yaml",
        state: "unchecked" as const,
      },
    ];
    const { tools } = await extra(
      {
        "pluxy/claude-desktop": reading("not-configured"),
        "pluxy/grok-setup": reading("not-configured"),
        "pluxy/hermes-setup": reading("not-configured", "config"),
      },
      catalogOf(),
      found,
    );
    expect(
      tools.map((t) => [t.client.id, t.client.installed, t.client.state, t.unchecked, t.client.version]),
    ).toEqual([
      ["claude-desktop", true, "not-configured", false, "1.2"],
      ["grok-build", false, "not-configured", false, undefined],
      ["hermes", false, "not-configured", false, undefined],
    ]);
  });
});

const TYPED: Record<string, string> = {
  "Claude Code": "A file",
  Codex: "In a folder",
  "Claude Desktop": "In a folder",
  OpenCode: "A file",
  "Oh My Pi": "In a folder",
  "Grok Build": "A file",
  "Hermes Agent": "A file",
  Pi: "In a folder",
};
const MORE = "Settings file, key and backups";
const bound = (pkg: string) => ({
  id: "mine",
  label: "Mine",
  client_key: { client: pkg, core: { mode: "local", origin: CORE } },
});
const op = (ch: ReturnType<typeof channel>, name: string) =>
  ch.calls.find((c) => c.cmd === "program_call" && c.args.op === name);
const cancels = (ch: ReturnType<typeof channel>) =>
  ch.calls.filter((c) => c.cmd === "program_cancel").map((c) => c.args.ticket);

function copyChoice(page: Mounted, id: string) {
  const copy = all(page.root, "input").find((i) => i.getAttribute("type") === "radio" && i.value === id);
  if (!copy) throw new Error("no saved copy listed");
  return copy;
}

async function pickCopy(page: Mounted, id: string) {
  const copy = copyChoice(page, id);
  expect(copy.disabled).toBe(false);
  await act(async () => {
    copy.dispatchEvent(new Event("change"));
  });
  await settle();
}

describe("saved copies", () => {
  const preview = pi("not-configured");
  const copy = (id: string, created: number, targets = preview.targets) => ({
    id,
    created,
    files: targets.map(({ selected, target }) => ({ selected, target, path: null, exists: true, size: 9 })),
  });
  const first = copy("first", 1_790_000_000_000);
  const second = copy("second", 1_780_000_000_000);
  const diff = (version: typeof first, field?: string) => ({
    backup: version.id,
    same: !field,
    files: version.files.map(({ target }, i) => ({
      target,
      exists: true,
      now_exists: true,
      same: !field || i !== 2,
      readable: true,
      changes: field && i === 2 ? [{ path: [field], restore: "changes" }] : [],
      more: 0,
    })),
  });
  async function copies(ops: ChannelOptions["ops"]) {
    const ch = channel({ ops: { "backup-list": () => ({ backups: [first, second], keep: 10 }), ...ops } });
    const page = await mount(() => <PiPage />, ch.invoke);
    ch.pending()?.answer(preview);
    await settle();
    await page.open(MORE);
    await pickCopy(page, first.id);
    return { ch, page };
  }

  test("a late comparison cannot replace a newer comparison of the same copy or its error", async () => {
    const slow = later();
    let reads = 0;
    const { page } = await copies({
      "backup-diff": ({ backup }) => {
        if (backup === second.id) return new Error("Cannot read second copy");
        return ++reads === 1 ? slow.promise : diff(first, "currentField");
      },
    });
    await pickCopy(page, second.id);
    expect(page.text()).toContain("Cannot read second copy");
    expect(page.canPress("Restore")).toBe(false);
    await pickCopy(page, first.id);
    slow.give(diff(first, "staleField"));
    await settle();
    expect(page.text()).toContain("currentField");
    expect(page.text()).not.toContain("staleField");
    expect(page.text()).not.toContain("Cannot read second copy");
    expect(page.canPress("Restore")).toBe(true);
  });

  test("switching during a comparison restores only the displayed copy and checks it again", async () => {
    const slow = later();
    const restore = later();
    let restored = false;
    const { ch, page } = await copies({
      "backup-diff": ({ backup }) => {
        if (backup === first.id) return slow.promise;
        return diff(second, restored ? undefined : "secondField");
      },
      "backup-restore": () => restore.promise,
    });
    const firstTicket = op(ch, "backup-diff")?.args.ticket;
    await pickCopy(page, second.id);
    expect(page.text()).toContain("secondField");
    expect(typeof firstTicket).toBe("string");
    expect(cancels(ch)).toEqual([firstTicket]);
    await page.click("Restore");
    expect(op(ch, "backup-restore")?.args.input).toEqual({ backup: second.id, targets: preview.targets });
    expect(copyChoice(page, first.id).disabled).toBe(true);
    restored = true;
    restore.give({ outcome: "restored", changed: true });
    await settle();
    ch.pending()?.answer(preview);
    slow.give(new Error("Cannot read first copy"));
    await settle();
    expect(page.text()).not.toContain("Cannot read first copy");
    expect(page.text()).toContain("The files are already the same as this copy.");
    expect(page.canPress("Restore")).toBe(false);
    expect(copyChoice(page, first.id).disabled).toBe(false);
  });

  test("creating and deleting during comparisons never brings back an older selection", async () => {
    const slow = later();
    const making = later();
    const deleting = later();
    const third = copy("third", 1_800_000_000_000);
    let backups = [first, second];
    const { ch, page } = await copies({
      "backup-list": () => ({ backups, keep: 10 }),
      "backup-diff": ({ backup }) => (backup === third.id ? diff(third, "thirdField") : slow.promise),
      "backup-create": () => making.promise,
      "backup-delete": () => deleting.promise,
    });
    await page.click("Create backup");
    expect(copyChoice(page, second.id).disabled).toBe(true);
    backups = [third, first, second];
    making.give({ backup: third.id, deleted: [] });
    await settle();
    expect(page.text()).toContain("thirdField");
    await pickCopy(page, second.id);
    await page.click("Delete");
    expect(copyChoice(page, first.id).disabled).toBe(true);
    expect(op(ch, "backup-delete")?.args.input).toEqual({ backup: second.id });
    backups = [third, first];
    deleting.give({ deleted: second.id });
    await settle();
    slow.give(new Error("Missing copy"));
    await settle();
    expect(page.hasButton("Restore")).toBe(false);
    await pickCopy(page, third.id);
    expect(page.text()).toContain("thirdField");
    expect(page.text()).not.toContain("Missing copy");
  });

  test("a failed restore belongs only to the selected copy", async () => {
    const { page } = await copies({
      "backup-diff": ({ backup }) => diff(backup === first.id ? first : second, "model"),
      "backup-restore": () => new Error("Could not restore first copy"),
    });
    await page.click("Restore");
    expect(page.text()).toContain("Could not restore first copy");
    await pickCopy(page, second.id);
    expect(page.text()).not.toContain("Could not restore first copy");
    expect(page.canPress("Restore")).toBe(true);
  });

  test("a different model file prevents Restore even when the other two targets match", async () => {
    const other = copy("first", first.created, [
      ...preview.targets.slice(0, 2),
      ...pin("/other/pluxy-models.json"),
    ]);
    const { page } = await copies({
      "backup-list": () => ({ backups: [other], keep: 10 }),
      "backup-diff": () => diff(other, "otherField"),
    });
    expect(page.text()).toContain("/other/pluxy-models.json");
    expect(page.canPress("Restore")).toBe(false);
    expect(page.text()).toContain("This copy is for different files.");
    expect(page.canPress("Delete")).toBe(true);
  });

  test("Pi's linked folder help names each file sent for preview", async () => {
    const ch = channel();
    const page = await mount(() => <PiPage />, ch.invoke);
    ch.pending()?.answer(preview);
    await settle();
    await page.open(MORE);
    await page.pick("Linked files");
    await page.info("Folder");
    for (const file of ["pluxy.json", "settings.json", "pluxy-models.json"])
      expect(page.text()).toContain(file);
  });
});

describe("a write goes only to the file the page shows", () => {
  for (const tool of TOOLS) {
    test(`${tool.name}: while Connect's key window is open, the file choice is locked and the write goes to the file read`, async () => {
      const key = later<unknown>();
      const { ch, page } = await opened(tool, "not-configured", { capture: () => key.promise });
      await page.open(MORE);
      await page.click(`Connect ${tool.name}`);
      await expect(page.pick(TYPED[tool.name] as string)).rejects.toThrow("is disabled");
      key.give({ id: "made", label: tool.name, client_key: { client: tool.pkg, core: { origin: CORE } } });
      await settle();
      expect(applies(ch).map((w) => w.input.targets)).toEqual([
        (tool.read("not-configured") as { targets: unknown }).targets,
      ]);
      await page.pick(TYPED[tool.name] as string);
    });

    test(`${tool.name}: leaving the page while the key window is open writes nothing`, async () => {
      const key = later<unknown>();
      const { ch, page } = await opened(tool, "not-configured", { capture: () => key.promise });
      await page.click(`Connect ${tool.name}`);
      await page.leave();
      key.give({ id: "made", label: tool.name, client_key: { client: tool.pkg, core: { origin: CORE } } });
      await settle();
      expect(captures(ch).length).toBe(1);
      expect(applies(ch)).toEqual([]);
    });

    test(`${tool.name}: leaving the page while the write's window is open withdraws it`, async () => {
      const answer = later<unknown>();
      const { ch, page } = await opened(tool, "not-configured", {
        secrets: [bound(tool.pkg)],
        ops: { apply: () => answer.promise },
      });
      await page.click(`Connect ${tool.name}`);
      const ticket = op(ch, "apply")?.args.ticket;
      expect(typeof ticket).toBe("string");
      expect(cancels(ch)).toEqual([]);
      await page.leave();
      expect(cancels(ch)).toEqual([ticket]);
      answer.give(new Error("the call was cancelled while its native confirmation was open"));
      await settle();
    });

    test(`${tool.name}: a backup's write locks the file choice, and leaving the page withdraws it`, async () => {
      const answer = later<unknown>();
      const { ch, page } = await opened(tool, "not-configured", {
        ops: { "backup-create": () => answer.promise },
      });
      await page.open(MORE);
      await page.click("Create backup");
      await expect(page.pick(TYPED[tool.name] as string)).rejects.toThrow("is disabled");
      expect(page.canPress(`Connect ${tool.name}`)).toBe(false);
      const ticket = op(ch, "backup-create")?.args.ticket;
      expect(typeof ticket).toBe("string");
      await page.leave();
      expect(cancels(ch)).toEqual([ticket]);
    });
  }

  test("Disconnect, Restore backup and the settings folder carry a ticket too", async () => {
    const yes = await opened(TOOLS[2] as Tool, "configured", {}, true);
    await yes.page.click("Disconnect");
    expect(typeof op(yes.ch, "clear")?.args.ticket).toBe("string");
    const ch = channel();
    const page = await mount(() => <ClaudeDesktopPage />, ch.invoke);
    ch.reads[0]?.fail(`${MISSING_LIBRARY}: /home/me/.config/Claude-3p/configLibrary`);
    await settle();
    await page.click("Create settings folder");
    expect(typeof op(ch, "folders")?.args.ticket).toBe("string");
  });
});

describe("the add-on list could not be read", () => {
  test("nothing is read or offered until it is, and Try again reads it", async () => {
    let n = 0;
    const ch = channel({
      catalog: () => (n++ === 0 ? new Error("the device catalog is locked") : catalogOf()),
    });
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    expect(ch.reads).toEqual([]);
    expect(page.text()).toContain(
      "Could not check the Claude Code add-on, so nothing is read yet. The device catalog is locked",
    );
    expect(page.hasButton("Connect Claude Code")).toBe(false);
    expect(page.text()).not.toContain(MORE);
    await page.click("Try again");
    expect(ch.reads.length).toBe(1);
    ch.reads[0]?.answer(claudeCode("not-configured"));
    await settle();
    expect(page.canPress("Connect Claude Code")).toBe(true);
  });
});

describe("the add-on list could not be read again", () => {
  for (const tool of TOOLS) {
    test(`${tool.name}: after a good read, nothing is read or written until the list is read again`, async () => {
      let broken = false;
      const ch = channel({
        catalog: () => (broken ? new Error("the device catalog is locked") : catalogOf()),
      });
      const page = await mount(tool.page, ch.invoke);
      ch.reads[0]?.answer(tool.read("not-configured"));
      await settle();
      expect(page.canPress(`Connect ${tool.name}`)).toBe(true);
      broken = true;
      await ch.emit("pluxy-device");
      expect(page.text()).toContain(
        `Could not check the ${tool.name} add-on again, so nothing is read or written until it is. The device catalog is locked`,
      );
      expect(page.hasButton(`Connect ${tool.name}`)).toBe(false);
      expect(page.text()).not.toContain(MORE);
      broken = false;
      await page.click("Try again");
      expect(page.canPress(`Connect ${tool.name}`)).toBe(true);
      expect(ch.writes).toEqual([]);
    });
  }
});

describe("a read that fails after a good one", () => {
  for (const tool of TOOLS) {
    test(`${tool.name}: the reading shown says it may be out of date, and every write waits`, async () => {
      const { ch, page } = await opened(tool, "not-configured");
      await page.open(MORE);
      expect(page.canPress("Create backup")).toBe(true);
      await page.click("Read this file");
      ch.pending()?.fail("disk exploded");
      await settle();
      expect(page.text()).toContain(
        `Could not read ${tool.name}'s settings again, so what this page shows may be out of date. Nothing is written until they are read. Disk exploded`,
      );
      expect(page.canPress(`Connect ${tool.name}`)).toBe(false);
      expect(page.canPress("Restore backup")).toBe(false);
      expect(page.canPress("Create backup")).toBe(false);
      await page.click("Try again");
      ch.pending()?.answer(tool.read("not-configured"));
      await settle();
      expect(page.text()).not.toContain("may be out of date");
      expect(page.canPress(`Connect ${tool.name}`)).toBe(true);
    });
  }
});

describe("privacy mode", () => {
  const alice = <T,>(v: T): T => JSON.parse(JSON.stringify(v).replaceAll("/home/me", "/home/alice"));
  const privately = async (tool: Tool, o: ChannelOptions = {}) => {
    const ch = channel(o);
    const page = await mount(tool.page, ch.invoke, undefined, [], { privacy: true });
    return { ch, page };
  };

  for (const tool of TOOLS) {
    test(`${tool.name}: no path shows the user's name, in the head or under ${MORE}`, async () => {
      const { ch, page } = await privately(tool);
      ch.reads[0]?.answer(alice(tool.read("not-configured")));
      await settle();
      await page.open(MORE);
      expect(page.text()).toContain("…/");
      expect(page.text()).not.toContain("alice");
    });

    test(`${tool.name}: a refused file's path and reason are masked`, async () => {
      const { ch, page } = await privately(tool);
      ch.reads[0]?.answer(alice(refusedRead(tool, "/home/me/settings is not JSON (alice@example.com)")));
      await settle();
      expect(page.text()).toContain("Can't change");
      expect(page.text()).toContain("pluxy will not change …/");
      expect(page.text()).not.toContain("alice");
    });

    test(`${tool.name}: a failed read's path is masked`, async () => {
      const { ch, page } = await privately(tool);
      ch.reads[0]?.fail("cannot open /home/alice/.config/tool/settings.json");
      await settle();
      expect(page.text()).toContain("Could not read");
      expect(page.text()).toContain("…/tool/settings.json");
      expect(page.text()).not.toContain("alice");
    });

    test(`${tool.name}: a backup's files and errors are masked`, async () => {
      const target = "/home/alice/.config/tool/settings.json";
      const { ch, page } = await privately(tool, {
        ops: {
          "backup-list": () => ({
            keep: 10,
            backups: [
              {
                id: "b1",
                created: 1_790_000_000_000,
                files: [{ selected: target, path: null, target, exists: true, size: 9 }],
              },
            ],
          }),
          "backup-diff": () => ({
            same: false,
            files: [
              {
                target,
                exists: true,
                now_exists: true,
                same: false,
                readable: true,
                changes: [{ path: ["env", "EXAMPLE"], restore: "changes" }],
                more: 0,
              },
            ],
          }),
          "backup-create": () => new Error(`could not copy ${target}`),
        },
      });
      ch.reads[0]?.answer(tool.read("not-configured"));
      await settle();
      await page.open(MORE);
      await pickCopy(page, "b1");
      await page.click("Create backup");
      const backups = all(page.root, "div").find((d) => d.getAttribute("class") === "backups");
      expect(backups?.textContent).toContain("…/tool/settings.json");
      expect(backups?.textContent).toContain("could not copy …/tool/settings.json");
      expect(backups?.textContent).not.toContain("alice");
    });
  }

  test("OpenCode's model IDs and names, and Remove model's question, are masked", async () => {
    const { ch, page } = await privately(TOOLS[3] as Tool);
    const read = opencode("not-configured");
    ch.reads[0]?.answer({
      ...read,
      config: {
        ...read.config,
        model: "team/alice@example.com",
        models: [{ id: "team/alice@example.com", name: "alice@example.com's model", attachment: false }],
      },
    });
    await settle();
    expect(page.text()).toContain("Your accounts do not offer team/");
    expect(page.text()).not.toContain("alice");
    await page.click("Remove model");
    expect(page.text()).toContain("from the list?");
    expect(page.text()).not.toContain("alice");
  });

  test("Grok Build's model IDs and names are masked", async () => {
    const { ch, page } = await privately(TOOLS[5] as Tool);
    const read = grok("not-configured");
    ch.reads[0]?.answer({
      ...read,
      settings: {
        ...read.settings,
        model: "alice@example.com-m",
        models: [{ model: "alice@example.com-m", name: "alice@example.com M", context_window: null }],
      },
    });
    await settle();
    expect(page.text()).toContain("Your accounts do not offer ");
    expect(page.text()).not.toContain("alice");
  });

  test("Start's failure to list terminals is masked", async () => {
    const { ch, page } = await privately(TOOLS[6] as Tool, {
      commands: {
        launcher_terminals: () =>
          new Error("cannot list the terminals in /home/alice/.local/share/applications"),
      },
    });
    ch.reads[0]?.answer(hermes("not-configured"));
    await settle();
    expect(page.text()).toContain("cannot list the terminals in …/share/applications");
    expect(page.text()).not.toContain("alice");
  });

  test("Start's recent folders are masked", async () => {
    const { ch, page } = await privately(TOOLS[0] as Tool, {
      commands: { launcher_state: () => ({ history: { "Claude Code": ["/home/alice/project/app"] } }) },
    });
    ch.reads[0]?.answer(claudeCode("not-configured"));
    await settle();
    expect(page.text()).toContain("…/project/app");
    expect(page.text()).not.toContain("alice");
  });

  test("Claude Desktop's alias names its accounts by masked IDs", async () => {
    const read = desktop("not-configured") as { settings: Record<string, unknown> };
    const { ch, page } = await privately(TOOLS[2] as Tool, {
      commands: {
        core_alias_create: () => ({
          alias: "claude-sonnet-5-mine",
          accounts: ["acc_alice01"],
          config_accounts: ["alice-example-com"],
          already: false,
        }),
      },
    });
    ch.reads[0]?.answer({
      ...read,
      settings: {
        ...read.settings,
        models: [{ model: "gpt-6.1-sol", alias: "claude-sonnet-5-mine", one_m: false }],
      },
    });
    await settle();
    await page.click("Create alias in pluxy");
    expect(page.text()).toContain("pluxy now serves claude-sonnet-5-mine on");
    expect(page.text()).not.toContain("alice");
  });
});

describe("the native side's words", () => {
  test("a key that could not be made says pluxy, not core", async () => {
    const { page } = await opened(TOOLS[0] as Tool, "not-configured", {
      capture: () =>
        new Error("core did not make a client key: the core at http://127.0.0.1:8317 answered 500"),
    });
    await page.click("Connect Claude Code");
    expect(page.text()).toContain(
      "Could not make a key for Claude Code. pluxy did not make a key: pluxy at http://127.0.0.1:8317 answered 500",
    );
    expect(page.text()).not.toMatch(/\bcore\b/i);
  });

  test("Claude Desktop's alias refusal says pluxy, not core", async () => {
    const read = desktop("not-configured") as { settings: Record<string, unknown> };
    const { ch, page } = await (async () => {
      const ch = channel({
        commands: { core_alias_create: () => new Error("core serves no model named gpt-6.1-sol") },
      });
      const page = await mount(() => <ClaudeDesktopPage />, ch.invoke);
      return { ch, page };
    })();
    ch.reads[0]?.answer({
      ...read,
      settings: {
        ...read.settings,
        models: [{ model: "gpt-6.1-sol", alias: "claude-sonnet-5-mine", one_m: false }],
      },
    });
    await settle();
    await page.click("Create alias in pluxy");
    expect(page.text()).toContain("pluxy serves no model named gpt-6.1-sol");
    expect(page.text()).not.toMatch(/\bcore\b/i);
  });
});

describe("why Connect or Save is held", () => {
  test("with the app not connected to pluxy, the head says Connect waits for it", async () => {
    const { page } = await opened(TOOLS[0] as Tool, "not-configured", { signedIn: false });
    expect(page.hasButton("Connect Claude Code")).toBe(true);
    expect(page.canPress("Connect Claude Code")).toBe(false);
    expect(page.text()).toContain("Connect waits until the app is connected to pluxy.");
  });

  test("Save held by the form says why beside it", async () => {
    const { page } = await opened(TOOLS[0] as Tool, "configured", {}, true);
    await page.select("Opus", "Other model…");
    await page.type("Opus", "");
    expect(page.hasButton("Save")).toBe(true);
    expect(page.canPress("Save")).toBe(false);
    expect(page.text()).toContain("Opus, Sonnet and Haiku each need a model");
  });
});

describe("back to Default", () => {
  test("choosing Default again reads the default file again", async () => {
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured");
    await page.open(MORE);
    await page.pick("A file");
    await page.pick("Default ~/.claude/settings.json");
    expect(ch.reads.length).toBe(2);
    expect(ch.reads[1]?.input.targets).toBeUndefined();
    ch.reads[1]?.answer(claudeCode("not-configured"));
    await settle();
    expect(page.text()).not.toContain("Reading Claude Code's settings…");
    expect(page.canPress("Connect Claude Code")).toBe(true);
  });
});

describe("the key Connect made", () => {
  test("a write cancelled after the key was made says the key is kept", async () => {
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured", {
      ops: { apply: () => new Error("cancelled") },
    });
    await page.click("Connect Claude Code");
    expect(captures(ch).length).toBe(1);
    expect(page.text()).toContain("The key made for Claude Code is kept: Connect uses it next time.");
  });

  test("pressed again before the key list is read again, Connect uses that key and makes no second", async () => {
    let n = 0;
    const { ch, page } = await opened(TOOLS[0] as Tool, "not-configured", {
      holdSecrets: true,
      ops: { apply: () => (n++ === 0 ? new Error("cancelled") : {}) },
    });
    await page.click("Connect Claude Code");
    await page.click("Connect Claude Code");
    expect(captures(ch).length).toBe(1);
    const made = ch.secrets.at(-1) as { id: string };
    expect(applies(ch).map((w) => w.input.key)).toEqual([made.id, made.id]);
    ch.release();
    await settle();
  });
});

describe("importing served models", () => {
  const load = "Import models from pluxy";
  const id = "gpt-6.1-sol";
  const models = (...ids: string[]) => ({
    status: 200,
    body: {
      models: ids.map((id) => ({
        id,
        upstream: id,
        extension: "test/local",
        accounts: ["local-1"],
        context_length: 400000,
        capabilities: { reasoning: true, reasoning_levels: ["high"] },
      })),
    },
  });

  async function open(Page: typeof OpenCodePage, read: unknown) {
    const unauthorized = mock(() => {});
    let response: unknown = models(id);
    const ch = channel({ commands: { core_call: () => response } });
    const host = appHost({ mode: "local", target: CORE, signed_in: true, remembered: false }, () => {});
    function Tool() {
      const kit = useKit();
      const api = { ...kit.api, servedModels: systemApi(host).servedModels };
      return (
        <KitContext.Provider value={{ ...kit, api, unauthorized }}>
          <Page />
        </KitContext.Provider>
      );
    }
    const page = await mount(() => <Tool />, ch.invoke);
    ch.pending()?.answer(read);
    await settle();
    const start = async () => {
      const next = later();
      response = next.promise;
      await page.click(load);
      return async (reply: unknown) => {
        next.give(reply);
        await settle();
      };
    };
    return { page, ch, start, unauthorized };
  }

  async function toggle(page: Mounted, index: number) {
    const control = all(page.root, "input").filter((i) => i.getAttribute("role") === "switch")[index];
    if (!control) throw new Error("no model switch");
    control.checked = !control.checked;
    await act(async () => {
      control.dispatchEvent(new Event("change"));
    });
  }

  test("OpenCode keeps manual additions, removals and edits made during import", async () => {
    const read = opencode("not-configured");
    read.config.models.unshift({ id: "removed", name: "", attachment: false });
    const { page, ch, start } = await open(OpenCodePage, read);
    const finish = await start();
    await page.click("Remove model");
    await page.click("Yes, remove model");
    await page.type("Display name", "My Sol");
    await toggle(page, 0);
    await page.type("Model ID", "manual");
    await page.click("Add");
    await page.select("Default model", "manual");
    await finish(models(id, "removed", "new"));
    expect(page.shown("Display name")).toBe("My Sol");
    await page.click("Connect OpenCode");
    expect(applies(ch)[0]?.input).toMatchObject({
      model: "manual",
      models: [
        { id, name: "My Sol", attachment: true, reasoning: true, efforts: ["high"] },
        { id: "manual", name: "", attachment: false },
        { id: "new", name: "", attachment: false, reasoning: true, efforts: ["high"] },
      ],
    });
  });

  test("Grok Build keeps an explicit default window without marking the file changed", async () => {
    const { page, start } = await open(GrokPage, grok("configured", true));
    await page.type("Context window", "100000");
    expect(page.hasButton("Save")).toBe(true);
    await page.type("Context window", "200000");
    expect(page.hasButton("Save")).toBe(false);
    const finish = await start();
    await finish(models(id));
    expect(page.shown("Context window")).toBe("200000");
  });

  test("Grok Build keeps a chosen window and unlisted rows across imports", async () => {
    const { page, ch, start } = await open(GrokPage, grok("not-configured"));
    const first = await start();
    await first(models(id, "other", "hidden"));
    const finish = await start();
    await page.type("Context window", "200000");
    await toggle(page, 2);
    await page.select("Default model", "other");
    await finish(models(id, "hidden", "new"));
    expect(page.shown("Context window")).toBe("200000");
    const again = await start();
    await again(models(id, "hidden"));
    await page.click("Connect Grok Build");
    expect(applies(ch)[0]?.input).toMatchObject({
      model: "other",
      models: [
        { model: id, context_window: 200000, reasoning_efforts: ["high"] },
        { model: "other", context_window: 400000 },
        { model: "new", context_window: 400000 },
      ],
    });
  });

  for (const [name, Page, read] of [
    ["OpenCode", OpenCodePage, opencode],
    ["Grok Build", GrokPage, grok],
  ] as const) {
    test(`${name} ignores a sign-in failure that arrives after leaving the page`, async () => {
      const { page, start, unauthorized } = await open(Page, read("not-configured"));
      const finish = await start();
      await page.leave();
      await finish({ status: 401, error: { code: "unauthorized", message: "Sign in again" } });
      expect(unauthorized).not.toHaveBeenCalled();
    });

    test(`${name} releases file actions on failure or cancellation and ignores a late reply`, async () => {
      const { page, ch, start } = await open(Page, read("not-configured"));
      const fail = await start();
      expect(page.canPress(`Connect ${name}`)).toBe(false);
      expect(page.canPress("Read this file")).toBe(false);
      expect(page.text()).not.toContain("Answer the confirmation window");
      await fail({ status: 503, error: { code: "failed", message: "Could not load models" } });
      expect(page.text()).toContain("Could not load models");
      expect(page.canPress(`Connect ${name}`)).toBe(true);
      const late = await start();
      expect(page.text()).not.toContain("Could not load models");
      await page.click("Cancel import");
      expect(page.canPress("Read this file")).toBe(true);
      const retry = await start();
      await late(models("stale"));
      expect(page.canPress(`Connect ${name}`)).toBe(false);
      await retry(models("fresh"));
      await page.click(`Connect ${name}`);
      expect(applies(ch)[0]?.input.models).toHaveLength(2);
      expect(applies(ch)[0]?.input.models).toContainEqual(
        expect.objectContaining(name === "OpenCode" ? { id: "fresh" } : { model: "fresh" }),
      );
    });
  }
});

describe("OpenCode, Oh My Pi, Grok Build, Hermes Agent and Pi", () => {
  const rest = TOOLS.slice(3);

  for (const tool of rest) {
    test(`${tool.name}: an add-on that is off says so and offers Turn it on, before any read`, async () => {
      const ch = channel({ catalog: catalogOf(ADDONS.map((id) => ({ id, enabled: id !== tool.pkg }))) });
      const page = await mount(tool.page, ch.invoke);
      expect(ch.reads).toEqual([]);
      expect(page.text()).toContain(`To connect ${tool.name}, the app needs its ${tool.name} add-on.`);
      expect(page.canPress("Turn it on")).toBe(true);
      expect(page.text()).not.toContain(MORE);
    });

    test(`${tool.name}: connected, it offers Start and Disconnect, and Disconnect asks only in the add-on's window`, async () => {
      const { ch, page } = await opened(tool, "configured", {}, true);
      expect(page.text()).toContain("Connected");
      expect(page.canPress(`Start ${tool.name}`)).toBe(false);
      expect(page.hasButton(`Start ${tool.name}`)).toBe(true);
      await page.click("Disconnect");
      expect(ch.writes.map((w) => w.op)).toEqual(["clear"]);
      expect(typeof op(ch, "clear")?.args.ticket).toBe("string");
    });
  }

  for (const [tool, label] of [
    [rest[1], "Default model"],
    [rest[3], "Default model"],
    [rest[4], "Default model"],
  ] as const) {
    test(`${tool?.name}: a default model pluxy's accounts do not serve has its line, and Connect still writes it`, async () => {
      const { ch, page } = await opened(tool as Tool, "not-configured");
      await page.select(label, "Other model…");
      await page.type(label, "odd-model");
      await settle();
      expect(page.text()).toContain("Your accounts do not offer odd-model.");
      await page.click(`Connect ${tool?.name}`);
      expect(applies(ch).map((w) => w.input.model)).toEqual(["odd-model"]);
    });
  }

  test("Refresh suggestions reads pluxy's models again and leaves the field as it is", async () => {
    let calls = 0;
    const ch = channel();
    const page = await mount(
      () => <OmpPage />,
      ch.invoke,
      () => (calls++ === 0 ? ["gpt-6.1-sol"] : ["gpt-6.1-sol", "newer-model"]),
    );
    ch.reads[0]?.answer(omp("not-configured"));
    await settle();
    const options = () => all(page.root, "option").map((o) => o.value);
    expect(options()).not.toContain("newer-model");
    await page.click("Refresh suggestions");
    expect(options()).toContain("newer-model");
    expect(page.shown("Default model")).toBe("gpt-6.1-sol");
  });

  test(`Hermes Agent: a model ID it cannot write holds Connect and says why`, async () => {
    const { ch, page } = await opened(rest[3] as Tool, "not-configured");
    await page.select("Default model", "Other model…");
    await page.type("Default model", "my model");
    await settle();
    expect(page.text()).toContain('Enter one model ID, with no spaces and no "${".');
    expect(page.text()).not.toContain("Your accounts do not offer my model");
    expect(page.canPress("Connect Hermes Agent")).toBe(false);
    await page.type("Default model", `x${"${"}HOME}`);
    await settle();
    expect(page.canPress("Connect Hermes Agent")).toBe(false);
    await page.type("Default model", "gpt-6.1-sol");
    await settle();
    expect(page.text()).not.toContain("Enter one model ID");
    await page.click("Connect Hermes Agent");
    expect(applies(ch).length).toBe(1);
  });

  test("Hermes Agent: an ID Hermes would read as a number, a date or yes/no holds Connect and says why", async () => {
    const { ch, page } = await opened(rest[3] as Tool, "not-configured");
    await page.select("Default model", "Other model…");
    for (const bad of ["1.5", "yes", "2026-11-14", "0x1F", "1:30"]) {
      await page.type("Default model", bad);
      await settle();
      expect(page.text()).toContain(
        "Hermes Agent would read that as a number, a date or yes/no, not as a model ID.",
      );
      expect(page.text()).not.toContain(`Your accounts do not offer ${bad}`);
      expect([bad, page.canPress("Connect Hermes Agent")]).toEqual([bad, false]);
    }
    await page.type("Default model", "1.5-pro");
    await settle();
    expect(page.text()).not.toContain("Hermes Agent would read that");
    await page.click("Connect Hermes Agent");
    expect(applies(ch).map((w) => w.input.model)).toEqual(["1.5-pro"]);
  });

  test("Oh My Pi: a list, a role, a long ID or a control character is not one model, and Connect waits", async () => {
    const { page } = await opened(rest[1] as Tool, "not-configured");
    await page.select("Default model", "Other model…");
    for (const bad of ["a,b", "@slow", "x".repeat(241), "a\u0007b"]) {
      await page.type("Default model", bad);
      await settle();
      expect(page.text()).toContain(
        "Enter one model ID of at most 240 characters, with no spaces, commas or control characters, not starting with @ or *.",
      );
      expect([bad, page.canPress("Connect Oh My Pi")]).toEqual([bad, false]);
    }
  });

  test("Oh My Pi: before Other files are read, the head names the files typed, not the default one", async () => {
    const { page } = await opened(rest[1] as Tool, "not-configured");
    await page.open(MORE);
    await page.pick("Other files");
    await page.type("Models file", "/home/me/omp/models.yml");
    await page.type("Settings file", "/home/me/omp/config.yml");
    await settle();
    const head = all(page.root, "header").find((h) => h.getAttribute("class") === "tool-hero");
    expect(head?.textContent).toContain("/home/me/omp/models.yml, /home/me/omp/config.yml");
    expect(head?.textContent).not.toContain(".omp/agent");
  });

  test("Pi: a control character is not a model ID, and Connect waits", async () => {
    const { page } = await opened(rest[4] as Tool, "not-configured");
    await page.select("Default model", "Other model…");
    await page.type("Default model", "a\u0000b");
    await settle();
    expect(page.text()).toContain(
      "Enter one model ID of at most 240 characters, with no spaces or control characters.",
    );
    expect(page.canPress("Connect Pi")).toBe(false);
  });

  test("OpenCode: a model listed twice, or a name with a control character, holds Connect and says why", async () => {
    const cases: [{ id: string; name: string; attachment: boolean }[], string][] = [
      [
        [
          { id: "gpt-6.1-sol", name: "", attachment: false },
          { id: "gpt-6.1-sol ", name: "", attachment: false },
        ],
        "A model is listed twice: remove one.",
      ],
      [
        [{ id: "gpt-6.1-sol", name: "GPT\u0007", attachment: false }],
        "Model IDs cannot be empty or hold # or control characters, names cannot hold control characters, and IDs and names are at most 240 characters.",
      ],
    ];
    for (const [models, line] of cases) {
      const ch = channel();
      const page = await mount(() => <OpenCodePage />, ch.invoke);
      const r = opencode("not-configured");
      ch.reads[0]?.answer({ ...r, config: { ...r.config, models } });
      await settle();
      expect(page.text()).toContain(line);
      expect(page.canPress("Connect OpenCode")).toBe(false);
    }
  });

  test("Grok Build: model text the add-on refuses, or a model listed twice, holds Connect and says why", async () => {
    const entry = (model: string, name: string | null = null) => ({ model, name, context_window: null });
    const cases: [Record<string, unknown>, string][] = [
      [
        { models: [entry("gpt 6")], model: "gpt 6" },
        "Each model listed needs an ID of 1 to 240 characters with no spaces or control characters, and a name of at most 240 characters with no control characters.",
      ],
      [
        { models: [entry("gpt-6.1-sol", "GPT\u0000")] },
        "Each model listed needs an ID of 1 to 240 characters with no spaces or control characters, and a name of at most 240 characters with no control characters.",
      ],
      [{ models: [entry("gpt-6.1-sol"), entry("gpt-6.1-sol ")] }, "A model is listed twice: turn one off."],
    ];
    for (const [settings, line] of cases) {
      const ch = channel();
      const page = await mount(() => <GrokPage />, ch.invoke);
      const r = grok("not-configured");
      ch.reads[0]?.answer({ ...r, settings: { ...r.settings, ...settings } });
      await settle();
      expect(page.text()).toContain(line);
      expect(page.canPress("Connect Grok Build")).toBe(false);
    }
  });

  test("Grok Build: each reason Connect is held has its own line", async () => {
    const reasons = {
      none: "Import models from pluxy and list at least one.",
      window: "Each context window must be a whole number from 1 to 100000000.",
      model: "Choose a default model from the models listed.",
      many: "Grok Build takes at most 256 models from here: turn some off.",
    };
    const read = (settings: Record<string, unknown>) => {
      const r = grok("not-configured");
      return { ...r, settings: { ...r.settings, ...settings } };
    };
    const entry = (model: string, context_window: number | null = null) => ({
      model,
      name: null,
      context_window,
    });
    const cases: [Record<string, unknown>, string[]][] = [
      [{ models: [], model: null }, [reasons.none]],
      [{ models: [entry("gpt-6.1-sol", 0)] }, [reasons.window, "A whole number from 1 to 100000000."]],
      [{ models: [entry("gpt-6.1-sol")], model: null }, [reasons.model]],
      [
        {
          models: Array.from({ length: 257 }, (_, i) => entry(`m${i}`, i === 0 ? 0 : null)),
          model: "elsewhere",
        },
        [reasons.many, reasons.window, reasons.model],
      ],
    ];
    for (const [settings, lines] of cases) {
      const ch = channel();
      const page = await mount(() => <GrokPage />, ch.invoke);
      ch.reads[0]?.answer(read(settings));
      await settle();
      for (const line of Object.values(reasons)) {
        if (lines.includes(line)) expect(page.text()).toContain(line);
        else expect(page.text()).not.toContain(line);
      }
      expect(page.hasButton("Connect Grok Build")).toBe(true);
      expect(page.canPress("Connect Grok Build")).toBe(false);
    }
  });

  test("Grok Build: Import models from pluxy adds the models it serves, and a model turned off is not written", async () => {
    const { ch, page } = await opened(rest[2] as Tool, "not-configured");
    await page.click("Import models from pluxy");
    const listed = () =>
      all(page.root, "label")
        .filter((l) => l.textContent.includes("List in Grok Build"))
        .flatMap((l) => all(l, "input"))
        .map((i) => i.checked);
    expect(listed()).toEqual([true, true, true, true]);
    const off = all(page.root, "input").filter((i) => i.getAttribute("type") === "checkbox")[1];
    if (!off) throw new Error("no second switch");
    off.checked = false;
    await act(async () => {
      off.dispatchEvent(new Event("change"));
    });
    await settle();
    expect(listed()).toEqual([true, false, true, true]);
    await page.click("Connect Grok Build");
    const written = ((applies(ch)[0]?.input.models ?? []) as { model: string }[]).map((m) => m.model);
    expect(written.length).toBe(3);
    expect(written).toContain("gpt-6.1-sol");
  });

  test("OpenCode: providers.pluxy in the file holds Connect and says what to do", async () => {
    const ch = channel();
    const page = await mount(() => <OpenCodePage />, ch.invoke);
    const r = opencode("not-configured");
    ch.reads[0]?.answer({ ...r, config: { ...r.config, v2_provider: true, old_provider: true } });
    await settle();
    expect(page.text()).toContain("This file has providers.pluxy");
    expect(page.text()).toContain("Connect waits until providers.pluxy is out of the file.");
    expect(page.text()).toContain("cpa-gui");
    expect(page.canPress("Connect OpenCode")).toBe(false);
  });

  test("OpenCode: a model pluxy's accounts do not serve has its line, and a model added by hand is written", async () => {
    const { ch, page } = await opened(rest[0] as Tool, "not-configured");
    await page.type("Model ID", "odd-model");
    await page.click("Add");
    expect(page.text()).toContain("Your accounts do not offer odd-model.");
    expect(page.text()).not.toContain("Your accounts do not offer gpt-6.1-sol.");
    await page.click("Connect OpenCode");
    expect(((applies(ch)[0]?.input.models ?? []) as { id: string }[]).map((m) => m.id)).toEqual([
      "gpt-6.1-sol",
      "odd-model",
    ]);
  });

  test("Pi without its plugin offers Install plugin, which makes the key and installs it in one press", async () => {
    const ch = channel();
    const page = await mount(() => <PiPage />, ch.invoke);
    ch.reads[0]?.answer(pi("not-configured", false, plugin(false)));
    await settle();
    expect(page.text()).toContain("Not installed");
    expect(page.text()).toContain("The plugin lets Pi reach pluxy.");
    expect(page.hasButton("Connect Pi")).toBe(false);
    expect(page.hasButton("Update plugin")).toBe(false);
    expect(page.hasButton("Uninstall plugin")).toBe(false);
    await page.click("Install plugin");
    expect(captures(ch).map((c) => c.args)).toEqual([{ label: "Pi", client: "pluxy/pi-setup" }]);
    expect(applies(ch).length).toBe(1);
  });

  test("Pi: a plugin folder pluxy did not install holds Install plugin and says what to do", async () => {
    const ch = channel();
    const page = await mount(() => <PiPage />, ch.invoke);
    ch.reads[0]?.answer(pi("not-configured", false, { ...plugin(false), foreign: true }));
    await settle();
    expect(page.text()).toContain("a folder named pluxy-provider that pluxy did not put there");
    expect(page.text()).toContain("Install plugin waits until that folder is moved.");
    expect(page.canPress("Install plugin")).toBe(false);
  });

  test("Pi: Update plugin, offered only when a newer plugin is ready, updates the folder read; Uninstall plugin asks first", async () => {
    const current = await opened(rest[4] as Tool, "configured", {}, true);
    expect(current.page.hasButton("Update plugin")).toBe(false);
    const newer = channel();
    const ahead = await mount(() => <PiPage />, newer.invoke);
    newer.reads[0]?.answer(pi("configured", true, { ...plugin(), version: "1.1.0", update: true }));
    await settle();
    expect(ahead.text()).toContain("Version 1.1.0");
    expect(ahead.text()).not.toContain("is ready");
    expect(ahead.text()).toContain("The plugin lets Pi reach pluxy.");
    expect(ahead.hasButton("Update plugin")).toBe(false);
    const ch = channel();
    const page = await mount(() => <PiPage />, ch.invoke);
    const agent = "/home/me/profiles/work/agent";
    const read = pi(
      "configured",
      true,
      { ...plugin(), version: "0.9.0", update: true, pin: pluginPin(agent) },
      agent,
    );
    ch.reads[0]?.answer(read);
    await settle();
    expect(page.text()).toContain("Version 0.9.0; 1.0.0 is ready");
    await page.click("Update plugin");
    expect(op(ch, "update")?.args.input).toEqual({ targets: read.targets, plugin: pluginPin(agent) });
    expect(typeof op(ch, "update")?.args.ticket).toBe("string");
    ch.pending()?.answer(pi("configured", true));
    await settle();
    expect(page.text()).toContain("The Pi plugin is updated.");
    await page.click("Uninstall plugin");
    expect(page.text()).toContain("Uninstall the Pi plugin? Pi's settings for pluxy stay.");
    expect(ch.writes.map((w) => w.op)).toEqual(["update"]);
    await page.click("Yes, uninstall plugin");
    expect(ch.writes.map((w) => w.op)).toEqual(["update", "uninstall"]);
    expect(op(ch, "uninstall")?.args.input).toEqual({
      targets: pi("configured").targets,
      plugin: pluginPin(),
    });
  });

  test("Pi: Update plugin and Uninstall plugin refused as changed since the reading say so, and nothing is done", async () => {
    const changed =
      "the Pi plugin's folder changed since the preview (the target changed since the preview (the link, or what it resolves to): /home/me/.pi/agent/pluxy-provider/.pluxy-adapter.json; preview it again)";
    const refuse = () => new Error(changed);
    const ch = channel({ ops: { update: refuse, uninstall: refuse } });
    const page = await mount(() => <PiPage />, ch.invoke);
    ch.reads[0]?.answer(pi("configured", true, { ...plugin(), version: "0.9.0", update: true }));
    await settle();
    const reads = ch.reads.length;
    await page.click("Update plugin");
    await settle();
    expect(op(ch, "update")?.args.input).toEqual({ targets: pi("configured").targets, plugin: pluginPin() });
    expect(page.text().toLowerCase()).toContain(changed.toLowerCase());
    expect(page.text()).not.toContain("The Pi plugin is updated.");
    expect(page.text()).toContain("Version 0.9.0; 1.0.0 is ready");
    expect(ch.reads.length).toBe(reads);
    await page.click("Uninstall plugin");
    await page.click("Yes, uninstall plugin");
    await settle();
    expect(ch.writes.map((w) => w.op)).toEqual(["update", "uninstall"]);
    expect(page.text().toLowerCase()).toContain(changed.toLowerCase());
    expect(page.text()).not.toContain("The Pi plugin is uninstalled.");
    expect(ch.reads.length).toBe(reads);
  });

  test("Pi: Uninstall plugin from a reading that found no copy of pluxy's carries no plugin pin", async () => {
    const ch = channel();
    const page = await mount(() => <PiPage />, ch.invoke);
    ch.reads[0]?.answer({
      ...pi("needs-update", true, plugin(false)),
      pi: { ...pi("needs-update", true, plugin(false)).pi, registered: true },
    });
    await settle();
    await page.click("Uninstall plugin");
    await page.click("Yes, uninstall plugin");
    expect(op(ch, "uninstall")?.args.input).toEqual({ targets: pi("needs-update").targets, plugin: null });
  });
});

describe("intent from address query", () => {
  const withHash = (hash: string) => {
    const replaced: string[] = [];
    Object.defineProperty(globalThis, "location", {
      configurable: true,
      value: { hash, pathname: "/", search: "" },
    });
    Object.defineProperty(globalThis, "history", {
      configurable: true,
      value: {
        state: null,
        replaceState: (_state: unknown, _title: string, url: string) => {
          replaced.push(url);
          const idx = url.indexOf("#");
          if (idx >= 0) (globalThis.location as { hash: string }).hash = url.slice(idx);
        },
      },
    });
    return replaced;
  };

  afterEach(() => {
    Reflect.deleteProperty(globalThis, "location");
    Reflect.deleteProperty(globalThis, "history");
  });

  test("do=connect strips the query, writes once with served models, and shows the Connected note", async () => {
    const replaced = withHash("#/tools/claude-code?do=connect");
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, ["gpt-6.1-sol"], [], {
      claudeCodeModels: () => coreChose({ opus: "gpt-6.1-sol", sonnet: "gpt-6.1-sol", haiku: "gpt-6.1-sol" }),
    });
    expect(replaced).toEqual(["/#/tools/claude-code"]);
    ch.reads[0]?.answer(claudeCode("not-configured"));
    await settle();
    expect(applies(ch)).toHaveLength(1);
    expect(applies(ch)[0]?.input.opus).toBe("gpt-6.1-sol");
    expect(page.text()).toContain(
      "Connected. If Claude Code is running, start it again so it reads the new settings.",
    );
  });

  test("do=connect does not write when fields are held or pluxy is not connected", async () => {
    withHash("#/tools/claude-code?do=connect");
    const blocked = channel({ signedIn: false });
    const blockedPage = await mount(() => <ClaudeCodePage />, blocked.invoke);
    blocked.reads[0]?.answer(claudeCode("not-configured"));
    await settle();
    expect(applies(blocked)).toHaveLength(0);
    expect(blockedPage.text()).toContain("Connect waits until the app is connected to pluxy.");

    withHash("#/tools/claude-code?do=connect");
    const invalid = channel();
    const invalidPage = await mount(() => <ClaudeCodePage />, invalid.invoke);
    invalid.reads[0]?.answer(claudeCode("needs-update", { max_context_tokens: 50 }));
    await settle();
    expect(applies(invalid)).toHaveLength(0);
    expect(invalidPage.text()).toContain("auto-compact window");
  });

  test("do=connect is dropped when the first read fails: a later read writes nothing", async () => {
    withHash("#/tools/claude-code?do=connect");
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    ch.reads[0]?.fail("the file is locked");
    await settle();
    await page.click("Try again");
    ch.pending()?.answer(claudeCode("not-configured"));
    await settle();
    expect(applies(ch)).toHaveLength(0);
    expect(page.canPress("Connect Claude Code")).toBe(true);
  });

  test("do=connect writes nothing when the page is set to WSL, since the Tools row described this computer", async () => {
    withHash("#/tools/claude-code?do=connect");
    const ch = channel({ wsl: { distros: ["Ubuntu"] } });
    const saved = { wsl: { distro: "Ubuntu", user: "me" } };
    await mount(() => <ClaudeCodePage />, ch.invoke, SERVED, [], {
      prefs: { "environment.pluxy/claude-code": JSON.stringify(saved) },
    });
    await settle();
    ch.reads.at(-1)?.answer(claudeCode("not-configured"));
    await settle();
    expect(ch.reads[0]?.environment).toEqual(saved);
    expect(applies(ch)).toHaveLength(0);
  });

  test("do=connect still connects when WSL is there but the page is set to this computer", async () => {
    withHash("#/tools/claude-code?do=connect");
    const ch = channel({ wsl: { distros: ["Ubuntu"] } });
    await mount(() => <ClaudeCodePage />, ch.invoke, SERVED);
    await settle();
    ch.reads.at(-1)?.answer(claudeCode("not-configured"));
    await settle();
    expect(applies(ch)).toHaveLength(1);
  });

  test("do=disconnect writes nothing when the page is set to WSL", async () => {
    withHash("#/tools/claude-code?do=disconnect");
    const ch = channel({ wsl: { distros: ["Ubuntu"] } });
    const saved = { wsl: { distro: "Ubuntu", user: "me" } };
    await mount(() => <ClaudeCodePage />, ch.invoke, SERVED, [], {
      prefs: { "environment.pluxy/claude-code": JSON.stringify(saved) },
    });
    await settle();
    ch.reads.at(-1)?.answer(claudeCode("configured", {}, true));
    await settle();
    expect(ch.reads[0]?.environment).toEqual(saved);
    expect(ch.writes).toEqual([]);
  });

  test("do=disconnect calls clear once when applied and shows the Disconnected note", async () => {
    const replaced = withHash("#/tools/claude-code?do=disconnect");
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    expect(replaced).toEqual(["/#/tools/claude-code"]);
    ch.reads[0]?.answer(claudeCode("configured", {}, true));
    await settle();
    expect(ch.writes.map((w) => w.op)).toEqual(["clear"]);
    expect(page.text()).toContain("Disconnected. Claude Code is back as it was.");
  });

  test("do=disconnect takes out what a connect that did not finish left", async () => {
    withHash("#/tools/claude-code?do=disconnect");
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    ch.reads[0]?.answer({ ...claudeCode("needs-update"), can_undo: true, settings_left: true });
    await settle();
    expect(ch.writes.map((w) => w.op)).toEqual(["clear"]);
    expect(page.text()).toContain("pluxy's settings are out of Claude Code's file.");
  });

  test("do=disconnect writes nothing when pluxy did not make the settings, and says so", async () => {
    withHash("#/tools/claude-code?do=disconnect");
    const ch = channel();
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    ch.reads[0]?.answer(claudeCode("configured", {}, false));
    await settle();
    expect(ch.writes).toEqual([]);
    expect(page.text()).toContain(
      "pluxy did not make these settings, so Disconnect has nothing to put back.",
    );
  });
});

describe("Send a test request", () => {
  const boundWithId = {
    id: "mine",
    label: "Claude Code",
    client_key: { client: "pluxy/claude-code", core: { mode: "local", origin: CORE }, key_id: "ck-7" },
  };

  test("a connected tool sends one test with its bound key and shows who answered", async () => {
    const sent: unknown[] = [];
    const ch = channel({ secrets: [boundWithId] });
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, SERVED, [], {
      testClient: (id, body) => {
        sent.push([id, body]);
        return {
          status: 200,
          body: {
            result: {
              ok: true,
              tool: "claude-code",
              api: "messages",
              model: "claude-sonnet-5-5",
              account_name: "Work Claude",
              request_id: "trace-42",
              status: 200,
              latency_ms: 1200,
            },
          },
        };
      },
    });
    ch.reads[0]?.answer(claudeCode("configured", {}, true));
    await settle();
    await page.click("Send a test request");
    expect(sent).toEqual([["claude-code", { key_id: "ck-7" }]]);
    expect(page.text()).toContain("Work Claude");
    expect(all(page.root, "a").map((a) => a.getAttribute("href"))).toContain("#/requests?trace=trace-42");
  });

  test("a tool not connected has no test button", async () => {
    const ch = channel({ secrets: [boundWithId] });
    const page = await mount(() => <ClaudeCodePage />, ch.invoke);
    ch.reads[0]?.answer(claudeCode("not-configured"));
    await settle();
    expect(page.text()).not.toContain("Send a test request");
  });
});

describe("a test line from before", () => {
  test("goes away once the tool is connected or disconnected again", async () => {
    const ch = channel({ secrets: [bound("pluxy/claude-code")] });
    const page = await mount(() => <ClaudeCodePage />, ch.invoke, SERVED, [], {
      testClient: () => ({
        status: 200,
        body: {
          result: {
            ok: false,
            tool: "claude-code",
            api: "messages",
            model: "opus",
            status: 404,
            error: "no account serves opus",
            latency_ms: 10,
          },
        },
      }),
    });
    ch.reads[0]?.answer(claudeCode("configured", {}, true));
    await settle();
    await page.click("Send a test request");
    expect(page.text()).toContain("no account serves opus");
    await page.click("Disconnect");
    await settle();
    expect(page.text()).not.toContain("no account serves opus");
  });
});

describe("tool page stylesheet", () => {
  test("toolPage.css sizes type from theme tokens, with no raw px font-size", () => {
    const css = readFileSync(join(import.meta.dir, "../src/toolPage.css"), "utf8");
    const fontSizes = [...css.matchAll(/font-size\s*:\s*([^;]+);/g)].map((m) => m[1]?.trim());
    expect(fontSizes.length).toBeGreaterThan(0);
    expect(fontSizes.filter((v) => !v?.includes("var(--px-font-size"))).toEqual([]);
  });
});

describe("agent tools, through core", () => {
  const AGENT_TOOLS: { tool: Tool; id: string }[] = [
    { tool: TOOLS[0] as Tool, id: "claude-code" },
    { tool: TOOLS[1] as Tool, id: "codex" },
    { tool: TOOLS[3] as Tool, id: "opencode" },
    { tool: TOOLS[7] as Tool, id: "pi" },
  ];
  const coreSees = (id: string, name: string, agentTools: string, connected = false) => ({
    id,
    name,
    installed: true,
    config: "",
    state: connected ? "configured" : "not-configured",
    can_connect: true,
    agent_tools: agentTools,
  });
  const ok = (client: unknown) => ({ status: 200, body: { client, files: [] } });
  const refused = (message: string) => ({ status: 409, error: { code: "conflict", message } });

  async function withCore(
    tool: Tool,
    state: string,
    o: {
      applied?: boolean;
      found?: () => unknown[];
      agentTools?: (id: string, on: boolean) => unknown;
      channel?: ChannelOptions;
    } = {},
  ) {
    const ch = channel(o.channel);
    const turns: { after: number; what: string }[] = [];
    const agentTools = (id: string, on: boolean) => {
      turns.push({ after: ch.writes.length, what: `agent-tools ${on ? "on" : "off"}` });
      return o.agentTools?.(id, on);
    };
    const page = await mount(tool.page, ch.invoke, SERVED, o.found ?? [], { agentTools });
    ch.reads[0]?.answer(tool.read(state, o.applied));
    await settle();
    const turnsAfter = (n: number) => turns.filter((x) => x.after === n).map((x) => x.what);
    const order = () => [
      ...ch.writes.flatMap((w, i) => [...turnsAfter(i), w.op]),
      ...turnsAfter(ch.writes.length),
    ];
    return { ch, page, order };
  }
  const section = (page: Mounted) =>
    all(page.root, "section").find((s) => s.getAttribute("data-part") === "tool-agent-section");
  const control = (page: Mounted) => {
    const found = section(page);
    if (!found) throw new Error("no Agent tools section");
    const input = all(found, "input")[0];
    if (!input) throw new Error("no Agent tools control");
    return input;
  };
  const turn = async (page: Mounted, checked: boolean) => {
    const input = control(page);
    input.checked = checked;
    await act(async () => {
      input.dispatchEvent(new Event("change"));
    });
    await settle();
  };

  for (const { tool, id } of AGENT_TOOLS) {
    test(`${tool.name}: Connect writes the tool's settings, then asks core to add its agent tools, ticked by default`, async () => {
      const { page, order } = await withCore(tool, "not-configured", {
        found: () => [coreSees(id, tool.name, "off")],
        agentTools: (_id, on) => ok(coreSees(id, tool.name, on ? "on" : "off", true)),
      });
      const box = control(page);
      expect(box.getAttribute("type")).toBe("checkbox");
      expect(box.checked).toBe(true);
      expect(section(page)?.textContent).toContain(
        `${tool.name}'s agent can ask pluxy about quota, models, routes and failed requests.`,
      );
      await page.click(`Connect ${tool.name}`);
      expect(order()).toEqual(["apply", "agent-tools on"]);
      expect(page.agentTools()).toEqual([{ id, on: true }]);
      expect(page.text()).toContain(`Connected. If ${tool.name} is running`);
    });
  }

  test("unticked, Connect writes the tool's settings and leaves agent tools out", async () => {
    const { ch, page } = await withCore(TOOLS[0] as Tool, "not-configured", {
      found: () => [coreSees("claude-code", "Claude Code", "off")],
    });
    await turn(page, false);
    expect(control(page).checked).toBe(false);
    await page.click("Connect Claude Code");
    expect(applies(ch).length).toBe(1);
    expect(page.agentTools()).toEqual([]);
  });

  test("when core cannot add them, Connect still connects and says why the agent tools are missing", async () => {
    const { ch, page } = await withCore(TOOLS[1] as Tool, "not-configured", {
      found: () => [coreSees("codex", "Codex", "off")],
      agentTools: () => refused("the installed pluxy/codex-setup cannot add pluxy's agent tools to Codex"),
    });
    await page.click("Connect Codex");
    expect(applies(ch).length).toBe(1);
    expect(page.text()).toContain("Connected. If Codex is running");
    expect(page.text()).toContain(
      "Its agent tools could not be added: the installed pluxy/codex-setup cannot add pluxy's agent tools to Codex",
    );
  });

  test("connected, the page shows a switch that turns them on and off through core", async () => {
    let on = false;
    const { page } = await withCore(TOOLS[0] as Tool, "configured", {
      applied: true,
      found: () => [coreSees("claude-code", "Claude Code", on ? "on" : "off", true)],
      agentTools: (_id, want) => {
        on = want;
        return ok(coreSees("claude-code", "Claude Code", want ? "on" : "off", true));
      },
    });
    expect(control(page).getAttribute("role")).toBe("switch");
    expect(control(page).checked).toBe(false);
    await turn(page, true);
    expect(page.agentTools()).toEqual([{ id: "claude-code", on: true }]);
    expect(control(page).checked).toBe(true);
    expect(page.text()).toContain("Agent tools are on. Start Claude Code again so it reads the change.");
  });

  test("a change made elsewhere shows on the open page when core says the tool changed", async () => {
    let on = true;
    const { page } = await withCore(TOOLS[0] as Tool, "configured", {
      applied: true,
      found: () => [coreSees("claude-code", "Claude Code", on ? "on" : "off", true)],
    });
    expect(control(page).checked).toBe(true);
    on = false;
    const reads = page.setupReads();
    await page.coreEvent("request.finished");
    expect(page.setupReads()).toBe(reads);
    await page.coreEvent("client.changed");
    expect(page.setupReads()).toBe(reads + 1);
    expect(control(page).checked).toBe(false);
  });

  test("Disconnect takes the agent tools out through core first, then puts the tool's settings back", async () => {
    const { page, order } = await withCore(TOOLS[0] as Tool, "configured", {
      applied: true,
      found: () => [coreSees("claude-code", "Claude Code", "on", true)],
      agentTools: () => ok(coreSees("claude-code", "Claude Code", "off", true)),
    });
    await page.click("Disconnect");
    expect(order()).toEqual(["agent-tools off", "clear"]);
    expect(page.agentTools()).toEqual([{ id: "claude-code", on: false }]);
    expect(page.text()).toContain("Disconnected. Claude Code is back as it was.");
  });

  test("Disconnect stops, and says why, when core cannot take the agent tools out", async () => {
    const { ch, page } = await withCore(TOOLS[0] as Tool, "configured", {
      applied: true,
      found: () => [coreSees("claude-code", "Claude Code", "on", true)],
      agentTools: () => refused("pluxy/claude-code is turned off"),
    });
    await page.click("Disconnect");
    expect(ch.writes.map((w) => w.op)).toEqual([]);
    expect(page.text()).toContain(
      "Disconnect stopped: could not first take pluxy's agent tools out of Claude Code. pluxy/claude-code is turned off",
    );
  });

  test("no agent tools are offered for a tool that cannot have them, a pluxy elsewhere, or a file other than the default", async () => {
    const omp = await withCore(TOOLS[4] as Tool, "not-configured", {
      found: () => [coreSees("omp", "Oh My Pi", "unsupported")],
    });
    expect(section(omp.page)).toBeUndefined();
    const remote = await withCore(TOOLS[0] as Tool, "not-configured", {
      found: () => [coreSees("claude-code", "Claude Code", "off")],
      channel: { mode: "remote" },
    });
    expect(section(remote.page)).toBeUndefined();
    await remote.page.click("Connect Claude Code");
    expect(remote.page.agentTools()).toEqual([]);
    const other = await withCore(TOOLS[0] as Tool, "not-configured", {
      found: () => [coreSees("claude-code", "Claude Code", "off")],
    });
    expect(section(other.page)).toBeDefined();
    await other.page.open("Settings file, key and backups");
    await other.page.pick("A file");
    expect(section(other.page)).toBeUndefined();
  });
});
