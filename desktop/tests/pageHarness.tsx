import { afterEach } from "bun:test";
import { render, type VNode } from "preact";
import { act } from "preact/test-utils";
import type { EventSignal } from "../../ui/kit/events";
import { PrivacyContext, privacyMasks } from "../../ui/kit/privacy";
import { type Kit, KitContext } from "../../ui/kit/ui";

export class FakeNode {
  nodeType = 1;
  nodeName: string;
  localName: string;
  namespaceURI: string;
  ownerDocument: FakeDocument;
  parentNode: FakeNode | null = null;
  childNodes: FakeNode[] = [];
  attributes: { name: string; value: string }[] = [];
  style: Record<string, string> = {};
  checked = false;
  disabled = false;
  open = false;
  value = "";
  private listeners = new Map<string, ((event: Event) => void)[]>();
  private ownText = "";

  constructor(document: FakeDocument, tag: string, namespaceURI = "http://www.w3.org/1999/xhtml") {
    this.ownerDocument = document;
    this.nodeName = tag.toUpperCase();
    this.localName = tag;
    this.namespaceURI = namespaceURI;
  }

  get firstChild(): FakeNode | null {
    return this.childNodes[0] ?? null;
  }

  get nextSibling(): FakeNode | null {
    if (!this.parentNode) return null;
    const at = this.parentNode.childNodes.indexOf(this);
    return this.parentNode.childNodes[at + 1] ?? null;
  }

  get textContent(): string {
    return this.ownText + this.childNodes.map((child) => child.textContent).join("");
  }

  set textContent(value: string) {
    this.ownText = value;
    this.childNodes = [];
  }

  set innerHTML(value: string) {
    this.textContent = value;
  }

  appendChild(node: FakeNode) {
    return this.insertBefore(node, null);
  }

  insertBefore(node: FakeNode, before: FakeNode | null) {
    if (node.parentNode) node.parentNode.removeChild(node);
    const at = before ? this.childNodes.indexOf(before) : -1;
    if (at === -1) this.childNodes.push(node);
    else this.childNodes.splice(at, 0, node);
    node.parentNode = this;
    return node;
  }

  removeChild(node: FakeNode) {
    const at = this.childNodes.indexOf(node);
    if (at === -1) throw new Error("node is not a child");
    this.childNodes.splice(at, 1);
    node.parentNode = null;
    return node;
  }

  remove() {
    this.parentNode?.removeChild(this);
  }

  setAttribute(name: string, value: string) {
    const found = this.attributes.find((attribute) => attribute.name === name);
    if (found) found.value = String(value);
    else this.attributes.push({ name, value: String(value) });
  }

  getAttribute(name: string) {
    return this.attributes.find((attribute) => attribute.name === name)?.value ?? null;
  }

  removeAttribute(name: string) {
    this.attributes = this.attributes.filter((attribute) => attribute.name !== name);
  }

  showModal() {
    this.open = true;
  }

  close() {
    this.open = false;
  }

  addEventListener(name: string, listener: (event: Event) => void) {
    const listeners = this.listeners.get(name) ?? [];
    listeners.push(listener);
    this.listeners.set(name, listeners);
  }

  removeEventListener(name: string, listener: (event: Event) => void) {
    this.listeners.set(
      name,
      (this.listeners.get(name) ?? []).filter((current) => current !== listener),
    );
  }

  dispatchEvent(event: Event) {
    Object.defineProperty(event, "target", { configurable: true, value: this });
    Object.defineProperty(event, "currentTarget", { configurable: true, value: this });
    for (const listener of this.listeners.get(event.type) ?? []) listener.call(this, event);
    return true;
  }

  focus() {}

  contains(node: FakeNode | null): boolean {
    for (let at = node; at; at = at.parentNode) if (at === this) return true;
    return false;
  }

  getBoundingClientRect() {
    return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0 };
  }
}

class FakeText extends FakeNode {
  private data: string;

  constructor(document: FakeDocument, data: string) {
    super(document, "#text", "http://www.w3.org/1999/xhtml");
    this.nodeType = 3;
    this.nodeName = "#text";
    this.data = String(data);
  }

  get textContent() {
    return this.data;
  }

  set textContent(value: string) {
    this.data = value;
  }
}

export class FakeDocument {
  nodeType = 9;
  visibilityState: DocumentVisibilityState = "visible";
  body = new FakeNode(this, "body");

  createElement(tag: string) {
    return new FakeNode(this, tag);
  }

  createElementNS(namespaceURI: string, tag: string) {
    return new FakeNode(this, tag, namespaceURI);
  }

  createTextNode(data: string) {
    return new FakeText(this, data);
  }

  addEventListener() {}

  removeEventListener() {}
}

const original = {
  document: Object.getOwnPropertyDescriptor(globalThis, "document"),
  window: Object.getOwnPropertyDescriptor(globalThis, "window"),
};

afterEach(() => {
  for (const name of ["document", "window"] as const) {
    const was = original[name];
    if (was) Object.defineProperty(globalThis, name, was);
    else Reflect.deleteProperty(globalThis, name);
  }
});

export interface Read {
  pkg: string;
  input: { targets?: { file?: string; root?: string }[]; base_url?: string };
  environment: unknown;
  answered: boolean;
  answer: (body: unknown) => void;
  fail: (message: string) => void;
}

export interface Write {
  pkg: string;
  op: string;
  input: { targets?: { target: string }[]; key?: string; [k: string]: unknown };
  environment: unknown;
}

export interface Wsl {
  distros: string[];
  users?: string[];
}

export const ADDONS = [
  "pluxy/claude-code",
  "pluxy/codex-setup",
  "pluxy/claude-desktop",
  "pluxy/opencode",
  "pluxy/omp-setup",
  "pluxy/grok-setup",
  "pluxy/hermes-setup",
  "pluxy/pi-setup",
  "pluxy/execution",
];

export function catalogOf(
  packages: { id: string; enabled?: boolean; authorized?: boolean }[] = ADDONS.map((id) => ({ id })),
  safe = false,
) {
  return {
    safe_mode: safe,
    packages: packages.map((p) => ({
      id: p.id,
      enabled: p.enabled ?? true,
      authorized: p.authorized ?? true,
      tier: "native",
      trust: "verified",
      imports_allowed: false,
      source: { kind: "registry", name: "curated" },
      active: { pages: [] },
    })),
  };
}

export const CORE = "http://127.0.0.1:8317";

export interface ChannelOptions {
  wsl?: Wsl;
  secrets?: unknown[];
  catalog?: unknown;
  capture?: (args: { label: string; client: string }) => unknown;
  mode?: string;
  signedIn?: boolean;
  holdSecrets?: boolean;
  commands?: Record<string, (args: Record<string, unknown>) => unknown>;
  ops?: Record<string, (input: Record<string, unknown>) => unknown>;
}

export function channel(o: ChannelOptions = {}) {
  const reads: Read[] = [];
  const writes: Write[] = [];
  const calls: { cmd: string; args: Record<string, unknown> }[] = [];
  const records: unknown[] = [];
  const secrets = [...(o.secrets ?? [{ id: "k1", label: "My key" }])];
  const held: (() => void)[] = [];
  const listeners = new Map<number, { event: string; handler: number }>();
  let secretReads = 0;
  const invoke = (cmd: string, args: Record<string, unknown> = {}): Promise<unknown> => {
    calls.push({ cmd, args });
    const own = o.commands?.[cmd];
    if (own) {
      const answer = own(args);
      return Promise.resolve(answer).then((a) => {
        if (a instanceof Error) throw a.message;
        return a;
      });
    }
    switch (cmd) {
      case "environments_get":
        return Promise.resolve({ available: o.wsl !== undefined, environments: records });
      case "environment_add": {
        const { distro, user } = args as { distro: string; user: string };
        const record = { distro, user, uid: 1000, home: `/home/${user}`, arch: "amd64", checked_at: 1 };
        records.push(record);
        return Promise.resolve(record);
      }
      case "device_list": {
        const c = typeof o.catalog === "function" ? o.catalog() : (o.catalog ?? catalogOf());
        return c instanceof Error ? Promise.reject(c.message) : Promise.resolve(c);
      }
      case "vault_secrets": {
        const listed = { secrets: [...secrets] };
        if (!o.holdSecrets || secretReads++ === 0) return Promise.resolve(listed);
        return new Promise((resolve) => held.push(() => resolve({ secrets: [...secrets] })));
      }
      case "client_key_capture": {
        const a = args as { label: string; client: string };
        const made = o.capture
          ? o.capture(a)
          : {
              id: `made-${secrets.length}`,
              label: a.label,
              client_key: { client: a.client, core: { mode: "local", origin: CORE }, masked: "sk-…made" },
            };
        return Promise.resolve(made).then((m) => {
          if (m instanceof Error) throw m.message;
          secrets.push(m);
          return m;
        });
      }
      case "connection_get":
        return Promise.resolve({
          signed_in: o.signedIn ?? true,
          remembered: false,
          target: CORE,
          mode: o.mode ?? "local",
        });
      case "launcher_state":
        return Promise.resolve({ history: {} });
      case "launcher_terminals":
        return Promise.resolve({ terminals: [{ id: "automatic", label: "Automatic" }] });
      case "plugin:event|listen": {
        const id = listeners.size + 1;
        listeners.set(id, args as { event: string; handler: number });
        return Promise.resolve(id);
      }
      case "plugin:event|unlisten":
        listeners.delete((args as { eventId: number }).eventId);
        return Promise.resolve({});
      case "program_call": {
        const {
          op,
          input,
          package: pkg,
          environment,
        } = args as {
          op: string;
          input: Read["input"];
          package: string;
          environment?: unknown;
        };
        if (pkg === "pluxy/wsl") {
          if (op === "distros")
            return Promise.resolve({
              installed: true,
              distros: (o.wsl?.distros ?? []).map((name) => ({ name, default: false, version: null })),
            });
          return Promise.resolve({
            users: (o.wsl?.users ?? ["me"]).map((name) => ({
              name,
              uid: 1000,
              home: `/home/${name}`,
              default: false,
              root: false,
            })),
          });
        }
        if (op === "preview")
          return new Promise((resolve, reject) => {
            const read: Read = {
              pkg,
              input,
              environment: environment ?? null,
              answered: false,
              answer: (body) => {
                read.answered = true;
                resolve(body);
              },
              fail: (message) => {
                read.answered = true;
                reject(message);
              },
            };
            reads.push(read);
          });
        if (op === "backup-list" && !o.ops?.["backup-list"])
          return Promise.resolve({ backups: [], keep: 10 });
        writes.push({ pkg, op, input: input as Write["input"], environment: environment ?? null });
        const answer = o.ops?.[op]?.(input as Record<string, unknown>) ?? {};
        return Promise.resolve(answer).then((a) => {
          if (a instanceof Error) throw a.message;
          return a;
        });
      }
      default:
        return Promise.resolve({});
    }
  };
  const pending = () => [...reads].reverse().find((r) => !r.answered);
  const release = () => {
    for (const r of held.splice(0)) r();
  };
  const emit = async (event: string) => {
    const callbacks = (
      window as unknown as { __TAURI_INTERNALS__: { callbacks: Map<number, (e: unknown) => void> } }
    ).__TAURI_INTERNALS__.callbacks;
    await act(async () => {
      for (const l of [...listeners.values()].filter((x) => x.event === event))
        callbacks.get(l.handler)?.({ event, id: 0, payload: null });
    });
    await settle();
  };
  return { reads, writes, calls, invoke, pending, secrets, release, emit };
}

export type Channel = ReturnType<typeof channel>;

export async function settle(rounds = 6) {
  for (let round = 0; round < rounds; round++) {
    await act(async () => {
      for (let i = 0; i < 20; i++) await Promise.resolve();
    });
  }
}

export function all(root: FakeNode, tag: string): FakeNode[] {
  return [...(root.localName === tag ? [root] : []), ...root.childNodes.flatMap((child) => all(child, tag))];
}

export const SERVED = ["claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "gpt-6.1-sol"];

export function installWindow(invoke: Channel["invoke"]) {
  const document = new FakeDocument();
  const callbacks = new Map<number, (e: unknown) => void>();
  Object.defineProperty(globalThis, "document", { configurable: true, value: document });
  Object.defineProperty(globalThis, "window", {
    configurable: true,
    value: {
      __TAURI_INTERNALS__: {
        invoke,
        callbacks,
        transformCallback: (callback: (e: unknown) => void) => {
          callbacks.set(callbacks.size + 1, callback);
          return callbacks.size;
        },
      },
      __TAURI_EVENT_PLUGIN_INTERNALS__: { unregisterListener() {} },
      addEventListener() {},
      removeEventListener() {},
    },
  });
  return document;
}

export function later<T = unknown>() {
  let give: (v: T) => void = () => {};
  const promise = new Promise<T>((resolve) => {
    give = resolve;
  });
  return { promise, give };
}

export async function mount(
  page: () => VNode,
  invoke: Channel["invoke"],
  served: string[] | (() => string[]) = SERVED,
  found: unknown[] | (() => unknown[]) = [],
  o: {
    privacy?: boolean;
    testClient?: (id: string, body?: unknown) => unknown;
    claudeCodeModels?: (settings: unknown) => unknown;
    prefs?: Record<string, string>;
    agentTools?: (id: string, on: boolean) => unknown;
  } = {},
) {
  const document = installWindow(invoke);
  const scans: number[] = [];
  const agentTools: { id: string; on: boolean }[] = [];
  const setupReads: number[] = [];
  const followers = new Set<{ types: readonly string[]; on: (signal: EventSignal) => void }>();
  const kit = {
    host: { prefs: { get: (k: string) => o.prefs?.[k] ?? null, set: () => {} } },
    api: {
      codexModels: async () => ({ status: 200, body: { models: [] } }),
      servedModels: async () => ({
        status: 200,
        body: { models: (typeof served === "function" ? served() : served).map((id) => ({ id })) },
      }),
      setup: async () => {
        setupReads.push(Date.now());
        return { status: 200, body: { found: { clients: typeof found === "function" ? found() : found } } };
      },
      setAgentTools: async (id: string, on: boolean) => {
        agentTools.push({ id, on });
        return (
          o.agentTools?.(id, on) ?? { status: 404, error: { code: "not_found", message: "no such call" } }
        );
      },
      testClient: async (id: string, body?: unknown) => o.testClient?.(id, body),
      claudeCodeModels: async (settings: unknown) =>
        o.claudeCodeModels
          ? { status: 200, body: o.claudeCodeModels(settings) }
          : { status: 503, body: undefined },
      scanSetup: async () => {
        scans.push(Date.now());
        return { status: 202 };
      },
    },
    unauthorized: () => {},
    extensionsChanged: () => {},
    events: {
      subscribe: (types: readonly string[], on: (signal: EventSignal) => void) => {
        const follower = { types, on };
        followers.add(follower);
        return () => followers.delete(follower);
      },
    },
  } as unknown as Kit;
  const root = document.createElement("main");
  document.body.appendChild(root);
  await act(async () => {
    render(
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={privacyMasks(!!o.privacy)}>{page()}</PrivacyContext.Provider>
      </KitContext.Provider>,
      root,
    );
  });
  await settle();

  const labelled = (label: string) =>
    all(root, "label").filter((l) =>
      l.childNodes.some((c) => c.localName === "span" && c.textContent === label),
    );
  const field = (label: string) => {
    const found =
      labelled(label).flatMap((l) => all(l, "input"))[0] ??
      all(root, "input").find((i) => i.getAttribute("aria-label") === label) ??
      all(root, "select").find((s) => s.getAttribute("aria-label") === label);
    if (!found) throw new Error(`no field labelled ${label}`);
    return found;
  };
  const buttons = (label: string) => all(root, "button").filter((b) => b.textContent === label);
  const button = (label: string) => buttons(label).find((b) => !b.disabled) ?? buttons(label)[0];
  return {
    root,
    scans: () => scans.length,
    agentTools: () => [...agentTools],
    setupReads: () => setupReads.length,
    coreEvent: async (type: string) => {
      await act(async () => {
        for (const f of [...followers]) {
          if (f.types.length === 0 || f.types.includes(type))
            f.on({ kind: "event", event: { id: 1, type, at: "2026-12-15T10:00:00Z" } });
        }
      });
      await settle();
    },
    text: () => root.textContent,
    shown: (label: string) => field(label).value,
    leave: async () => {
      await act(async () => {
        render(null, root);
      });
      await settle();
    },
    pick: async (label: string) => {
      const radio = labelled(label).flatMap((l) => all(l, "input"))[0];
      if (!radio) throw new Error(`no choice labelled ${label}`);
      if (radio.disabled) throw new Error(`choice ${label} is disabled`);
      await act(async () => {
        radio.dispatchEvent(new Event("change"));
      });
      await settle();
    },
    select: async (label: string, option: string) => {
      const select = all(root, "select").find(
        (s) => s.getAttribute("aria-label") === label || s.getAttribute("aria-label") === `Choose ${label}`,
      );
      if (!select) throw new Error(`no select labelled ${label}`);
      if (select.disabled) throw new Error(`select ${label} is disabled`);
      const match = all(select, "option").find((o) => o.textContent === option || o.value === option);
      if (!match) throw new Error(`no option ${option} in ${label}`);
      select.value = match.value;
      await act(async () => {
        select.dispatchEvent(new Event("change"));
      });
      await settle();
    },
    type: async (label: string, value: string) => {
      const input =
        labelled(label).flatMap((l) => all(l, "input"))[0] ??
        all(root, "input").find((i) => i.getAttribute("aria-label") === label);
      if (!input) throw new Error(`no field labelled ${label}`);
      if (input.disabled) throw new Error(`field ${label} is disabled`);
      input.value = value;
      await act(async () => {
        input.dispatchEvent(new Event("input"));
      });
    },
    open: async (label: string) => {
      const summary = all(root, "summary").find((s) => s.textContent === label);
      const details = summary?.parentNode;
      if (!details) throw new Error(`no collapsed part ${label}`);
      details.open = true;
      await act(async () => {
        details.dispatchEvent(new Event("toggle"));
      });
      await settle();
    },
    info: async (label: string) => {
      const found = all(root, "button").filter(
        (b) => b.getAttribute("data-part") === "info" && b.getAttribute("aria-label") === label,
      );
      if (found.length === 0) throw new Error(`no info button labelled ${label}`);
      for (const b of found)
        await act(async () => {
          b.dispatchEvent(new Event("click"));
        });
      await settle();
    },
    hasButton: (label: string) => buttons(label).length > 0,
    canPress: (label: string) => buttons(label).some((b) => !b.disabled),
    click: async (label: string) => {
      const b = button(label);
      if (!b) throw new Error(`no button labelled ${label}`);
      if (b.disabled) throw new Error(`button ${label} is disabled`);
      await act(async () => {
        b.dispatchEvent(new Event("click"));
      });
      await settle();
    },
  };
}

export type Mounted = Awaited<ReturnType<typeof mount>>;
