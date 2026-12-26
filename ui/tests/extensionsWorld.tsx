import { afterEach, beforeEach, jest } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import {
  type Account,
  api,
  type CommandsReply,
  type ExtensionStatus,
  type Gate,
  type Package,
  type Registry,
  type RegistryPackage,
  type RoutingStrategies,
  type Settings,
  type SlotReply,
  type Source,
  type Status,
  type UpdatesReply,
} from "../kit/api";
import { Toasts } from "../kit/base/toasts";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { type Kit, KitContext } from "../kit/ui";
import { all, FakeNode, fakeWindow, mountIn, restoreDom, settle } from "./fakeDom";

export interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

export interface Stream {
  on?: (event: CoreEvent) => void;
  ended?: (why?: string) => void;
}

export interface InstallBody {
  source: Source;
  enable?: boolean;
  version?: string;
  trial?: boolean;
  replace?: boolean;
  allow_unverified?: boolean;
  expect_sha256?: string;
}

export type Asked =
  | { kind: "install"; body: InstallBody }
  | { kind: "upload"; query: URLSearchParams }
  | { kind: "update"; id: string };

export const SETTINGS: Settings = {
  schema: {
    type: "object",
    properties: {
      greeting: { type: "string", title: "Greeting", description: "Said first." },
      token: { type: "string", title: "Export token", writeOnly: true },
      verbose: { type: "boolean", title: "Detailed view" },
    },
  },
  values: { greeting: "hi", verbose: false },
  set: ["token"],
};

export const SHA = "ab".repeat(32);

export const pkg = (id: string, more: Partial<Package> = {}): Package => ({
  id,
  version: "1.4.0",
  registry: "official",
  source: { kind: "registry", registry: "official", id },
  url: "https://example.invalid/x.zip",
  sha256: "0123456789abcdef0123456789abcdef",
  enabled: true,
  installed_at: "2026-11-20T10:00:00Z",
  state: "active",
  ...more,
});

export const copy = (id: string, more: Partial<ExtensionStatus> = {}): ExtensionStatus => ({
  id,
  version: "1.4.0",
  generation: 1,
  state: "active",
  pid: 4242,
  restarts: 0,
  crashes_in_a_row: 0,
  active_requests: 0,
  current: true,
  ...more,
});

export const listed = (id: string, more: Partial<RegistryPackage> = {}): RegistryPackage => ({
  id,
  releases: [{ version: "2.0.0", protocol: [0], platforms: ["linux/amd64"], runs_here: true }],
  ...more,
});

export const registry = (
  name: string,
  packages: (string | RegistryPackage)[],
  more: Partial<Registry> = {},
): Registry => ({
  name,
  packages: packages.map((p) => (typeof p === "string" ? listed(p) : p)),
  ...more,
});

export const gate = (id: string, more: Partial<Gate> = {}): Gate => ({
  id,
  version: "2.0.0",
  source: { kind: "registry", registry: "community", id },
  title: "Low quota ping",
  summary: "Tells you when an account is running low.",
  kinds: ["listener"],
  permissions: ["accounts.read", "notify"],
  sha256: SHA,
  tier: "unverified",
  notice: "It runs as you.",
  ...more,
});

export interface WorldInit {
  packages?: Package[];
  status?: Partial<Status>;
  copies?: ExtensionStatus[];
  registries?: Registry[];
  checkedAt?: string | null;
  fail?: (call: Call) => Reply<unknown> | undefined;
  gate?: (asked: Asked) => Gate | undefined;
  settings?: Settings | "none";
  accounts?: Account[];
  strategies?: RoutingStrategies;
  commands?: CommandsReply;
  pieces?: (path: string) => SlotReply | undefined;
  hold?: Promise<void>;
  holdReads?: Promise<void>;
  stream?: Stream;
  upload?: boolean;
  uploadId?: string;
  hash?: string;
}

const unmounts: (() => Promise<void>)[] = [];

export const place = { hash: "#/extensions", replaced: [] as string[] };

export function lifecycle() {
  const hadHTMLElement = Object.getOwnPropertyDescriptor(globalThis, "HTMLElement");
  const hadLocation = Object.getOwnPropertyDescriptor(globalThis, "location");
  const hadHistory = Object.getOwnPropertyDescriptor(globalThis, "history");
  beforeEach(() => {
    unmounts.length = 0;
    place.hash = "#/extensions";
    place.replaced.length = 0;
    Object.defineProperty(globalThis, "HTMLElement", { configurable: true, value: FakeNode });
    Object.defineProperty(globalThis, "location", {
      configurable: true,
      value: {
        get hash() {
          return place.hash;
        },
        set hash(next: string) {
          place.hash = next;
          fakeWindow()?.dispatch("hashchange");
        },
      },
    });
    Object.defineProperty(globalThis, "history", {
      configurable: true,
      value: {
        state: null,
        replaceState(_state: unknown, _title: string, url: string) {
          place.hash = url;
          place.replaced.push(url);
        },
      },
    });
  });
  afterEach(() => {
    if (jest.isFakeTimers()) {
      jest.clearAllTimers();
      jest.useRealTimers();
    }
  });
  afterEach(async () => {
    for (const unmount of unmounts.splice(0)) await unmount();
    restoreDom();
    for (const [name, had] of [
      ["HTMLElement", hadHTMLElement],
      ["location", hadLocation],
      ["history", hadHistory],
    ] as const) {
      if (had) Object.defineProperty(globalThis, name, had);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
}

const gateReply = (g: Gate): Reply<unknown> => ({
  status: 409,
  error: { code: "unverified", message: "unverified: ask first" },
  details: { error: { code: "unverified" }, gate: g },
});

export function world(init: WorldInit = {}) {
  place.hash = init.hash ?? "#/extensions";
  const calls: Call[] = [];
  const uploads: { path: string; size: number }[] = [];
  const packages = init.packages ?? [
    pkg("pluxy/claude", { title: "Claude", kinds: ["provider"], tier: "bundled" }),
    pkg("pluxy/codex", {
      title: "Codex",
      kinds: ["provider"],
      tier: "bundled",
      enabled: false,
      state: "disabled",
    }),
  ];
  const lists = init.registries ?? [registry("official", [listed("pluxy/gemini", { title: "Gemini" })])];
  let checkedAt = init.checkedAt ?? null;
  let changed = 0;
  let unauthorized = 0;

  const find = (id: string) => packages.find((p) => p.id === id);
  const added = (id: string, source: Source, o: { version?: string; trial?: boolean }): Package => {
    const p = pkg(id, {
      version: o.version ?? "2.0.0",
      trial: o.trial || undefined,
      source,
      registry: source.registry ?? "",
    });
    const at = packages.findIndex((x) => x.id === id);
    if (at >= 0) packages.splice(at, 1);
    packages.push(p);
    return p;
  };

  const answer = (call: Call): Reply<unknown> => {
    calls.push(call);
    const { method, path } = call;
    const refused = init.fail?.(call);
    if (refused) return refused;
    if (method === "GET" && path === "/packages")
      return { status: 200, body: { packages: structuredClone(packages) } };
    if (method === "GET" && path === "/status") {
      const body: Status = {
        safe_mode: false,
        desired: { revision: 2, at: "2026-11-20T10:00:00Z" },
        active: { revision: 2, at: "2026-11-20T10:00:00Z" },
        extensions: init.copies ?? [copy("pluxy/claude", { active_requests: 3 })],
        version: "dev",
        commit: "unknown",
        built: "unknown",
        ...init.status,
      };
      return { status: 200, body };
    }
    if (method === "GET" && path === "/registries") return { status: 200, body: { registries: [...lists] } };
    if (method === "GET" && path === "/packages/updates") {
      const body: UpdatesReply = {
        checked_at: checkedAt,
        updates: packages.flatMap((p) =>
          p.update
            ? [{ id: p.id, installed: p.version, version: p.update, tier: p.tier ?? "unverified" }]
            : [],
        ),
        errors: [],
      };
      return { status: 200, body };
    }
    if (method === "POST" && path === "/packages/updates/check") {
      checkedAt = "2026-12-02T09:00:00Z";
      return { status: 200, body: { checked_at: checkedAt, updates: [], errors: [] } };
    }
    if (method === "GET" && path === "/accounts")
      return { status: 200, body: { accounts: init.accounts ?? [] } };
    if (method === "GET" && path === "/routing/strategies")
      return { status: 200, body: init.strategies ?? { strategies: [], selected: "", in_use: "" } };
    if (method === "GET" && path === "/extensions/commands")
      return { status: 200, body: init.commands ?? { commands: [] } };
    if (method === "GET" && path.startsWith("/pieces?")) {
      const slot = new URLSearchParams(path.slice(path.indexOf("?") + 1)).get("slot") ?? "";
      return { status: 200, body: init.pieces?.(path) ?? { slot, pieces: [], suggestions: [] } };
    }
    if (method === "GET" && path.endsWith("/config")) {
      return init.settings === "none"
        ? { status: 404, error: { code: "not_found", message: "no settings" } }
        : { status: 200, body: init.settings ?? SETTINGS };
    }
    if (method === "PATCH" && path.endsWith("/config"))
      return { status: 200, body: init.settings ?? SETTINGS };
    if (method === "POST" && path === "/packages") {
      const body = call.body as InstallBody;
      if (!body.allow_unverified) {
        const g = init.gate?.({ kind: "install", body });
        if (g) return gateReply(g);
      }
      const id = body.source.id ?? `acme/${body.source.kind}-added`;
      return { status: 201, body: { package: added(id, body.source, body) } };
    }
    const action = /^\/packages\/(.+)\/(enable|disable|keep|update|rollback|pin|unpin)$/.exec(path);
    if (method === "POST" && action) {
      const [, id = "", what] = action;
      const p = find(id);
      if (!p) return { status: 404, error: { code: "not_found", message: "not installed" } };
      if (what === "enable" || what === "disable") {
        p.enabled = what === "enable";
        p.state = p.enabled ? "active" : "disabled";
      }
      if (what === "keep") p.trial = undefined;
      if (what === "pin") p.pinned = true;
      if (what === "unpin") p.pinned = false;
      if (what === "update") {
        const sent = call.body as { allow_unverified?: boolean } | undefined;
        if (!sent?.allow_unverified) {
          const g = init.gate?.({ kind: "update", id });
          if (g) return gateReply(g);
        }
        p.previous = { version: p.version };
        p.version = p.update ?? p.version;
        p.update = undefined;
      }
      if (what === "rollback") {
        const back = p.previous?.version ?? p.version;
        p.previous = { version: p.version };
        p.version = back;
      }
      return { status: 200, body: { package: structuredClone(p) } };
    }
    if (method === "DELETE" && path.startsWith("/packages/")) {
      const at = packages.findIndex((p) => path === `/packages/${p.id}`);
      if (at >= 0) packages.splice(at, 1);
      return { status: 204 };
    }
    return { status: 404, error: { code: "not_found", message: "no such call" } };
  };

  const host: Host = {
    call: async <T,>(method: Method, path: string, body?: unknown) => {
      if (init.hold && method !== "GET") await init.hold;
      if (init.holdReads && method === "GET") await init.holdReads;
      return answer({ method, path, body }) as Reply<T>;
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set<Feature>(),
  };
  if (init.upload !== false) {
    host.upload = async <T,>(path: string, data: Blob) => {
      if (init.hold) await init.hold;
      uploads.push({ path, size: data.size });
      calls.push({ method: "POST", path, body: data });
      const query = new URLSearchParams(path.slice(path.indexOf("?") + 1));
      const refused = init.fail?.({ method: "POST", path, body: data });
      if (refused) return refused as Reply<T>;
      if (query.get("allow_unverified") !== "true") {
        const g = init.gate?.({ kind: "upload", query });
        if (g) return gateReply(g) as Reply<T>;
      }
      const source: Source = { kind: "file" };
      const p = added(init.uploadId ?? "acme/uploaded", source, {
        version: query.get("version") ?? undefined,
        trial: query.get("trial") === "true",
      });
      return { status: 201, body: { package: p } } as Reply<T>;
    };
  }
  const stream = init.stream;
  if (stream) {
    host.events = (_types, on, ended) => {
      stream.on = on;
      stream.ended = ended;
      return () => {
        stream.on = undefined;
        stream.ended = undefined;
      };
    };
  }
  const toasts = new Toasts({ set: () => 0, clear: () => {}, now: () => 0 });
  const kit = {
    host,
    api: api(host),
    toasts,
    unauthorized: () => {
      unauthorized++;
    },
    extensionsChanged: () => {
      changed++;
    },
    events: createEventHub(host),
  } as Kit;
  const mount = async (tree: ComponentChildren) => {
    const m = await mountIn(<KitContext.Provider value={kit}>{tree}</KitContext.Provider>);
    unmounts.push(m.unmount);
    return m;
  };
  const emit = async (event: Omit<CoreEvent, "id" | "at">) => {
    await act(async () => {
      stream?.on?.({ id: 1, at: "2026-12-01T10:00:00Z", ...event });
    });
    await settle();
  };
  const end = async (why?: string) => {
    await act(async () => {
      stream?.ended?.(why);
    });
    await settle();
  };
  const advance = async (ms: number) => {
    await act(async () => {
      jest.advanceTimersByTime(ms);
    });
    await settle();
  };
  const sent = (method: Method, prefix: string) =>
    calls.filter((c) => c.method === method && c.path.startsWith(prefix));
  return {
    calls,
    uploads,
    packages,
    mount,
    emit,
    end,
    advance,
    sent,
    toasts,
    changed: () => changed,
    signedOut: () => unauthorized,
  };
}

export const attribute = (node: FakeNode, name: string) =>
  node.attributes.find((a) => a.name === name)?.value;
export const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
export const withClass = (root: FakeNode, cls: string) =>
  descend(root).filter((n) => (attribute(n, "class") ?? "").split(" ").includes(cls));
export const withPart = (root: FakeNode, part: string) =>
  descend(root).filter((n) => attribute(n, "data-part") === part);

const nameOf = (b: FakeNode) => attribute(b, "aria-label") ?? b.textContent;
export const buttonNamed = (root: FakeNode, name: string) => {
  const found = all(root, "button").find((b) => nameOf(b) === name);
  if (!found)
    throw new Error(
      `no button ${name} among ${all(root, "button").map(nameOf).join(" | ")} in ${root.textContent.slice(0, 200)}`,
    );
  return found;
};
export const hasButton = (root: FakeNode, name: string) =>
  all(root, "button").some((b) => nameOf(b) === name);
export const linkNamed = (root: FakeNode, name: string) => {
  const found = all(root, "a").find((a) => a.textContent === name);
  if (!found) throw new Error(`no link ${name} in ${root.textContent.slice(0, 200)}`);
  return found;
};

export const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
export const type = async (input: FakeNode, value: string) => {
  input.value = value;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
  await settle();
};
export const choose = async (select: FakeNode, value: string) => {
  select.value = value;
  await act(async () => {
    select.dispatchEvent(new Event("change"));
  });
  await settle();
};
export const tick = async (input: FakeNode, checked: boolean) => {
  input.checked = checked;
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
  await settle();
};
export const submit = async (form: FakeNode) => {
  await act(async () => {
    form.dispatchEvent(new Event("submit"));
  });
  await settle();
};

export const rowOf = (root: FakeNode, id: string) => {
  const row = withPart(root, "ext-row").find((r) => attribute(r, "data-package") === id);
  if (!row) throw new Error(`no row for ${id}`);
  return row;
};
export const hasRow = (root: FakeNode, id: string) =>
  withPart(root, "ext-row").some((r) => attribute(r, "data-package") === id);
export const groupOf = (root: FakeNode, id: string) => {
  const group = withPart(root, "ext-purpose").find((g) => attribute(g, "data-purpose") === id);
  if (!group) throw new Error(`no group ${id}`);
  return group;
};
export const hasGroup = (root: FakeNode, id: string) =>
  withPart(root, "ext-purpose").some((g) => attribute(g, "data-purpose") === id);
export const tabNamed = (root: FakeNode, name: string) => {
  const found = withPart(root, "view-tab").find((t) => t.textContent === name);
  if (!found) throw new Error(`no tab ${name}`);
  return found;
};
export const segment = (root: FakeNode, label: string) => {
  const found = withPart(root, "segment").find((s) => s.textContent === label);
  const input = found && all(found, "input")[0];
  if (!input) throw new Error(`no choice ${label}`);
  return input;
};
export const rowIds = (root: FakeNode) => withPart(root, "ext-row").map((r) => attribute(r, "data-package"));
export const dialogText = (root: FakeNode) =>
  withPart(root, "dialog")
    .map((d) => d.textContent)
    .join("");
