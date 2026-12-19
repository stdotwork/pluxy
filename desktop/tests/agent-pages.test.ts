import { describe, expect, test } from "bun:test";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import type { VNode } from "preact";
import type { SetupClient } from "../../ui/kit/api";
import {
  agentPages,
  listsTools,
  type RowAction,
  rowAction,
  SETUP_CLIENT_PAGES,
  setupOffersNeeded,
  toolAction,
} from "../src/agentPages";
import type { DeviceCatalog, DevicePackage } from "../src/device";
import { Checking } from "../src/toolRows";

describe("agentPages", () => {
  test("each page names the package of a tool manifest in coding-tools", () => {
    const tools = join(import.meta.dir, "../../coding-tools");
    const declared = readdirSync(tools, { withFileTypes: true })
      .filter((d) => d.isDirectory() && existsSync(join(tools, d.name, "pluxy-extension.json")))
      .map((d) => JSON.parse(readFileSync(join(tools, d.name, "pluxy-extension.json"), "utf8")).id as string);
    expect(declared.length).toBeGreaterThan(0);
    const pages = agentPages();
    expect(pages.length).toBeGreaterThan(0);
    for (const page of pages) expect(declared).toContain(page.package);
  });

  test("no page ID and no package ID is listed twice", () => {
    const pages = agentPages();
    expect(new Set(pages.map((p) => p.id)).size).toBe(pages.length);
    expect(new Set(pages.map((p) => p.package)).size).toBe(pages.length);
  });
});

describe("the tool pages", () => {
  test("each opens under Tools", () => {
    for (const page of agentPages()) expect(page.under).toBe("tools");
  });
});

describe("rows and their add-ons", () => {
  const catalog = (...packages: [string, boolean][]): DeviceCatalog => ({
    safe_mode: false,
    packages: packages.map(
      ([id, enabled]) => ({ id, enabled, authorized: true, tier: "native" }) as unknown as DevicePackage,
    ),
  });
  const agents = agentPages();
  const client = (id: string, state: SetupClient["state"] = "not-configured", installed = true) =>
    ({ id, name: id, installed, config: "", state }) as SetupClient;
  const offers = [
    {
      name: "curated",
      packages: [{ id: "pluxy/codex-setup", versions: ["1.0.0"], trust: "verified" as const }],
    },
  ];
  const action = (c: SetupClient, view: Parameters<typeof rowAction>[2]): RowAction =>
    rowAction(c, agents, view);
  const on = catalog(["pluxy/claude-code", true]);

  test("every tool of core's scan, and the three the app reads, names a page that exists, but those core connects alone", () => {
    const source = readFileSync(join(import.meta.dir, "../../internal/core/setup.go"), "utf8");
    const table = /\nvar clientSpecs = \[\]clientProbeSpec\{\n([\s\S]*?)\n\}\n/.exec(source)?.[1] ?? "";
    const scanned = [...table.matchAll(/^\t\tid:\s+"([^"]+)",$/gm)].map((m) => m[1]);
    expect(scanned.length).toBeGreaterThan(0);
    const coreOnly = ["gemini-cli", "aider", "crush", "kilo"];
    expect(Object.keys(SETUP_CLIENT_PAGES).sort()).toEqual(
      scanned.filter((id) => !coreOnly.includes(id)).sort(),
    );
    for (const id of coreOnly) expect(scanned).toContain(id);
    expect(Object.keys(SETUP_CLIENT_PAGES)).toHaveLength(8);
    const ids = agents.map((p) => p.id);
    for (const page of Object.values(SETUP_CLIENT_PAGES)) expect(ids).toContain(page);
  });

  test("with the add-on on: configured offers Disconnect; not-configured, needs-update and unchecked offer Connect", () => {
    const view = { catalog: on, offers: [] };
    expect(action(client("claude-code", "configured"), view)).toEqual({
      kind: "disconnect",
      page: "claude-code",
    });
    for (const state of ["not-configured", "needs-update", "unchecked"] as const)
      expect(action(client("claude-code", state), view)).toEqual({
        kind: "connect",
        page: "claude-code",
      });
    expect(action(client("claude-code", "not-configured", false), view)).toEqual({ kind: "none" });
    expect(action(client("claude-code", "configured", false), view)).toEqual({ kind: "none" });
  });

  test("a tool pluxy's core connected is left to the kit's own buttons, which go through core", () => {
    const view = { catalog: on, offers: [] };
    for (const state of ["configured", "needs-update"] as const) {
      expect(action({ ...client("claude-code", state), connected_by_pluxy: true }, view)).toEqual({
        kind: "none",
      });
    }
  });

  test("a tool core can connect gets the kit's own one-click Connect, whatever the device's add-ons are", () => {
    for (const view of [
      {},
      { catalog: on, offers: [] },
      { catalog: catalog(["pluxy/claude-code", false]), offers },
    ])
      for (const state of ["not-configured", "needs-update"] as const) {
        const tool = { ...client("opencode", state), can_connect: true };
        expect(action(tool, view)).toEqual({ kind: "none" });
        expect(toolAction(agents, view, () => {})(tool)).toBeUndefined();
      }
    const byHand = { ...client("opencode", "configured"), can_connect: true };
    expect(action(byHand, { catalog: catalog(["pluxy/opencode", true]), offers: [] })).toEqual({
      kind: "disconnect",
      page: "opencode",
    });
  });

  test("a tool with no page in the app, which core connects, is left to the kit's own Connect", () => {
    for (const id of ["gemini-cli", "aider", "crush", "kilo"]) {
      for (const state of ["not-configured", "needs-update", "configured"] as const) {
        const tool = { ...client(id, state), can_connect: true, connected_by_pluxy: state === "configured" };
        expect(action(tool, { catalog: on, offers: [] })).toEqual({ kind: "none" });
        expect(toolAction(agents, { catalog: on, offers: [] }, () => {})(tool)).toBeUndefined();
      }
    }
  });

  test("a row whose settings pluxy refused gives no Connect button from the app", () => {
    expect(action(client("claude-code", "refused"), { catalog: on, offers: [] })).toEqual({
      kind: "none",
    });
  });

  test("an add-on installed but off or offered by a registry gives Connect with its add-on step", () => {
    const off = catalog(["pluxy/claude-code", false]);
    expect(action(client("claude-code"), { catalog: off, offers: [] })).toEqual({
      kind: "connect",
      page: "claude-code",
      pkg: "pluxy/claude-code",
      step: "enable",
    });
    expect(action(client("codex"), { catalog: on, offers })).toEqual({
      kind: "connect",
      page: "codex",
      pkg: "pluxy/codex-setup",
      step: "install",
      registry: "curated",
      version: "1.0.0",
      trust: "verified",
    });
  });

  test("while the device's add-ons or the registries are read, the row says it is checking", () => {
    expect(action(client("claude-code"), {})).toEqual({ kind: "checking" });
    expect(action(client("codex"), { catalog: on })).toEqual({ kind: "checking" });
    expect(action(client("claude-code"), { catalog: on })).toEqual({
      kind: "connect",
      page: "claude-code",
    });
  });

  test("with no add-on to be had, the app gives no button, and neither for a tool it has no page for", () => {
    expect(action(client("codex"), { catalog: on, offers: [] })).toEqual({ kind: "none" });
    expect(action(client("some-new-tool"), { catalog: on, offers })).toEqual({ kind: "none" });
    expect(toolAction(agents, { catalog: on, offers: [] }, () => {})(client("codex"))).toBeUndefined();
  });

  test("in safe mode, or when the add-ons cannot be read, the app returns undefined so the kit's own action shows", () => {
    const safe = { ...catalog(["pluxy/claude-code", false]), safe_mode: true };
    for (const view of [
      { catalog: safe, offers },
      { catalog: safe, offers: [] },
      { catalog: on, unread: true, offers },
    ])
      for (const id of ["claude-code", "codex"]) {
        expect(action(client(id), view)).toEqual({ kind: "none" });
        expect(toolAction(agents, view, () => {})(client(id))).toBeUndefined();
      }
  });

  test("configured renders quiet Disconnect, not-configured renders Connect (primary when first), checking shows Checking", () => {
    const run = toolAction(agents, { catalog: on, offers: [] }, () => {});
    const disconnect = run(client("claude-code", "configured")) as VNode<{
      variant: string;
      children: string;
    }>;
    expect(disconnect.props.children).toBe("Disconnect");
    expect(disconnect.props.variant).toBe("quiet");
    const first = run(client("claude-code", "not-configured"), true) as VNode<{
      variant: string;
      children: string;
    }>;
    expect(first.props.children).toBe("Connect");
    expect(first.props.variant).toBe("primary");
    const second = run(client("claude-code", "not-configured"), false) as VNode<{
      variant: string;
      children: string;
    }>;
    expect(second.props.children).toBe("Connect");
    expect(second.props.variant).toBe("quiet");
    expect((toolAction(agents, {}, () => {})(client("pi")) as VNode).type).toBe(Checking);
  });
});

describe("setupOffersNeeded", () => {
  test("the registries are read only for a signed-in window whose core runs on this computer", () => {
    expect(setupOffersNeeded({ target: "http://127.0.0.1:1", signed_in: true, mode: "managed" })).toBe(true);
    expect(setupOffersNeeded({ target: "http://127.0.0.1:1", signed_in: true, mode: "local" })).toBe(true);
    expect(setupOffersNeeded({ target: "http://127.0.0.1:1", signed_in: false, mode: "local" })).toBe(false);
    expect(setupOffersNeeded({ signed_in: true, mode: "local" })).toBe(false);
    expect(setupOffersNeeded({ target: "https://core.example", signed_in: true, mode: "remote" })).toBe(
      false,
    );
  });
});

test("the app reads its own tools again whenever the Tools list or Setup opens, not on a tool's page", () => {
  for (const hash of ["#/tools", "#/tools/", "#tools", "#/tools?x=1", "#/setup", "#/setup/tools"]) {
    expect(listsTools(hash)).toBe(true);
  }
  for (const hash of ["#/tools/hermes", "#/tools/other", "#/accounts", ""]) {
    expect(listsTools(hash)).toBe(false);
  }
});
