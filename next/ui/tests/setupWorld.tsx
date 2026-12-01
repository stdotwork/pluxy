import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import {
  type Account,
  api,
  type Package,
  type Setup,
  type SetupClient,
  type SetupImport,
  type SetupPick,
  type SetupPool,
  type SetupSignIn,
} from "../kit/api";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, settle } from "./fakeDom";

export interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

export const SCANNED = "2026-11-20T10:00:00Z";

export const pick = (id: string, title: string, more: Partial<SetupPick> = {}): SetupPick => ({
  id,
  kind: "provider",
  title,
  summary: `${title} accounts.`,
  installed: false,
  suggested: false,
  ...more,
});

export const client = (id: string, name: string, more: Partial<SetupClient> = {}): SetupClient => ({
  id,
  name,
  installed: true,
  version: "2.4.1",
  config: `~/.${id}/settings.json`,
  state: "not-configured",
  ...more,
});

export const account = (id: string, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  ...more,
});

export const CLAUDE_PICK = pick("pluxy/claude", "Claude", {
  summary: "Claude models with a Claude subscription or an Anthropic API key.",
});
export const CODEX_PICK = pick("pluxy/codex", "Codex");
export const CLAUDE_CODE = client("claude-code", "Claude Code");

export const IMPORT: SetupImport = {
  kind: "cliproxyapi",
  config: "~/.cli-proxy-api/config.yaml",
  auth_dir: "~/.cli-proxy-api/auths",
  accounts: 3,
};

export interface WorldInit {
  firstRun?: boolean;
  unscanned?: boolean;
  scanning?: boolean;
  picks?: SetupPick[];
  clients?: SetupClient[];
  signIns?: SetupSignIn[];
  imports?: SetupImport[];
  pools?: SetupPool[];
  skipped?: string[];
  updateCheck?: boolean;
  registries?: number;
  reachable?: boolean;
  accounts?: Account[];
  packages?: Package[];
  running?: string[];
  methods?: { extension: string; methods: { method: string; kind: string; label: string }[] }[];
  address?: string;
  prefs?: Record<string, string>;
  reply?: (call: Call) => Reply<unknown> | Promise<Reply<unknown>> | undefined;
}

const ok = (body: unknown = {}): Reply<unknown> => ({ status: 200, body });

export function world(init: WorldInit = {}) {
  const calls: Call[] = [];
  const state = {
    setup: {
      first_run: init.firstRun ?? true,
      scanning: init.scanning ?? false,
      scanned_at: init.unscanned ? undefined : SCANNED,
      found: {
        clients: init.clients ?? [CLAUDE_CODE],
        sign_ins: init.signIns ?? [],
        imports: init.imports ?? [],
        core: { listen: "127.0.0.1:8317", reachable_from_network: init.reachable ?? false },
      },
      picks: structuredClone(init.picks ?? [CLAUDE_PICK, CODEX_PICK]),
      pools: init.pools ?? [],
      skipped: [...(init.skipped ?? [])],
      update_check: init.updateCheck,
      registries: init.registries ?? 1,
    } as Setup,
    accounts: [...(init.accounts ?? [])],
    packages: [...(init.packages ?? [])],
    running: init.running,
    made: 0,
  };
  const running = () =>
    state.running ?? [
      ...state.accounts.map((a) => a.extension ?? ""),
      ...state.setup.picks.filter((p) => p.installed).map((p) => p.id),
      ...state.packages.filter((p) => p.enabled).map((p) => p.id),
    ];
  const prefs = new Map<string, string>(Object.entries(init.prefs ?? {}));
  const answer = async (call: Call): Promise<Reply<unknown>> => {
    calls.push(call);
    const given = await init.reply?.(call);
    if (given) return given;
    const { method, path } = call;
    if (method === "GET" && path === "/setup") return ok(structuredClone(state.setup));
    if (method === "POST" && path === "/setup/scan") {
      state.setup.scanned_at = SCANNED;
      state.setup.scanning = false;
      return ok(structuredClone(state.setup));
    }
    if (method === "POST" && path === "/setup/apply") {
      const body = call.body as { picks?: string[]; update_check?: boolean };
      if (body.update_check !== undefined) state.setup.update_check = body.update_check;
      const ids = body.picks ?? [];
      for (const id of ids) {
        const p = state.setup.picks.find((x) => x.id === id);
        if (p) p.installed = true;
      }
      return ok({
        results: ids.map((id) => ({ id, status: "done" })),
        update_check: state.setup.update_check,
      });
    }
    if (method === "POST" && path === "/setup/skip") {
      const step = (call.body as { step: string }).step;
      if (!state.setup.skipped.includes(step)) state.setup.skipped.push(step);
      return ok(structuredClone(state.setup));
    }
    const connect = /^\/setup\/clients\/([^/]+)\/connect$/.exec(path);
    if (method === "POST" && connect) {
      const found = state.setup.found.clients.find((c) => c.id === connect[1]);
      if (!found) return { status: 404, error: { code: "not_found", message: "no such tool" } };
      found.state = "configured";
      found.connected_by_pluxy = true;
      return ok({ client: structuredClone(found), files: [{ path: found.config, change: "changed" }] });
    }
    if (method === "POST" && path === "/setup/done") {
      state.setup.first_run = false;
      return ok({ first_run: false });
    }
    if (method === "POST" && path === "/setup/import")
      return ok({ dry_run: true, brought: [], changed: [], not_brought: [], needs: [] });
    if (method === "GET" && path === "/packages") return ok({ packages: state.packages });
    if (method === "GET" && path === "/status") return ok({ extensions: running().map((id) => ({ id })) });
    if (method === "GET" && path === "/accounts") return ok({ accounts: structuredClone(state.accounts) });
    if (method === "GET" && path === "/login-methods") {
      return ok({
        extensions:
          init.methods ??
          state.setup.picks
            .filter((p) => p.kind === "provider")
            .map((p) => ({
              extension: p.id,
              methods: [{ method: "browser", kind: "browser", label: `${p.title} sign-in` }],
            })),
      });
    }
    if (method === "POST" && path === "/accounts") {
      const body = call.body as { extension: string };
      const id = `acc_${String(state.accounts.length + 1).padStart(8, "0")}`;
      state.accounts.push(account(id, { extension: body.extension }));
      return ok({
        login: { id: "login-1", account: id, extension: body.extension, method: "browser", state: "done" },
      });
    }
    if (method === "GET" && /^\/accounts\/[^/]+\/models$/.test(path)) {
      return ok({
        models: [
          { id: "model-a", names: null },
          { id: "model-b", names: null },
          { id: "hidden", names: null, excluded: true },
        ],
      });
    }
    if (method === "POST" && /^\/accounts\/[^/]+\/test$/.test(path)) {
      return ok({ result: { ok: true, model: "model-a", latency_ms: 420 } });
    }
    if (method === "GET" && path.startsWith("/setup/clients/")) {
      const id = path.split("/")[3] ?? "";
      return ok({
        tool: id,
        name: id,
        base_url: "http://127.0.0.1:8317",
        key: "<client-key>",
        files: [
          {
            path: `~/.${id}/settings.json`,
            content: `{"url": "http://127.0.0.1:8317", "key": "<client-key>"}`,
          },
        ],
      });
    }
    if (method === "POST" && path === "/client-keys") {
      state.made++;
      const label = (call.body as { label?: string } | undefined)?.label;
      return {
        status: 201,
        body: {
          key: { id: `key-${state.made}`, masked: "sk-***11", label },
          value: `sk-secret-${state.made}`,
        },
      };
    }
    return { status: 404, error: { code: "not_found", message: "no such call" } };
  };
  const host: Host = {
    call: async <T,>(method: Method, path: string, body?: unknown) =>
      (await answer({ method, path, body })) as Reply<T>,
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: {
      get: (name) => prefs.get(name) ?? null,
      set: (name, value) => {
        if (value === null) prefs.delete(name);
        else prefs.set(name, value);
      },
    },
    features: new Set<Feature>(["signOut"]),
    address: init.address ?? "http://127.0.0.1:8317",
  };
  const signedOut = { times: 0 };
  const changed = { times: 0 };
  const firstRun: boolean[] = [];
  const kit = {
    host,
    api: api(host),
    unauthorized: () => {
      signedOut.times++;
    },
    extensionsChanged: () => {
      changed.times++;
    },
    setupFirstRun: (first: boolean) => {
      firstRun.push(first);
    },
  } as Kit;
  const mount = async (tree: ComponentChildren) => {
    const m = await mountIn(<KitContext.Provider value={kit}>{tree}</KitContext.Provider>);
    await flush();
    return m;
  };
  const sent = (method: Method, path: string) => calls.filter((c) => c.method === method && c.path === path);
  return { calls, state, signedOut, changed, firstRun, prefs, host, mount, sent };
}

export const attribute = (node: FakeNode, name: string) =>
  node.attributes.find((a) => a.name === name)?.value;
export const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
export const withPart = (root: FakeNode, part: string) =>
  descend(root).filter((n) => attribute(n, "data-part") === part);

export const screen = (root: FakeNode) => must(withPart(root, "setup-step")[0], "setup step on screen");
export const atStep = (root: FakeNode) => attribute(screen(root), "data-step");
export const heading = (root: FakeNode) => must(all(screen(root), "h2")[0], "step heading");
export const foot = (root: FakeNode) => must(withPart(screen(root), "setup-foot")[0], "step footer");
export const footLabels = (root: FakeNode) => all(foot(root), "button").map((b) => b.textContent);
export const primaryOf = (root: FakeNode) =>
  must(
    all(foot(root), "button").find((b) => attribute(b, "data-variant") === "primary"),
    "primary button",
  );

const railList = (root: FakeNode) => all(must(withPart(root, "setup-rail")[0], "step rail"), "li");
export const rail = (root: FakeNode) =>
  railList(root).map((li) => ({
    step: attribute(li, "data-step"),
    state: attribute(li, "data-state"),
    text: li.textContent,
  }));
export const railSteps = (root: FakeNode) => railList(root).flatMap((li) => attribute(li, "data-step") ?? []);

export async function goRail(root: FakeNode, step: string) {
  const item = must(
    railList(root).find((li) => attribute(li, "data-step") === step),
    `rail item ${step}`,
  );
  await press(must(all(item, "button")[0], `button of rail item ${step}`));
}

export const buttons = (root: FakeNode) => all(root, "button");

export function buttonIn(root: FakeNode, label: string): FakeNode {
  const found = all(root, "button").find((b) => b.textContent === label);
  if (!found) throw new Error(`no button ${label} in ${root.textContent.slice(0, 300)}`);
  return found;
}

export const hasButton = (root: FakeNode, label: string) =>
  all(root, "button").some((b) => b.textContent === label);

export function linkIn(root: FakeNode, label: string): FakeNode {
  const found = all(root, "a").find((a) => a.textContent === label);
  if (!found) throw new Error(`no link ${label} in ${root.textContent.slice(0, 300)}`);
  return found;
}

export function must<T>(value: T | undefined | null, what = "value"): T {
  if (value === undefined || value === null) throw new Error(`no ${what}`);
  return value;
}

export async function flush() {
  for (let i = 0; i < 4; i++) await settle();
}

export async function press(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await flush();
}

export async function choose(select: FakeNode, value: string) {
  select.value = value;
  await act(async () => {
    select.dispatchEvent(new Event("change"));
  });
  await flush();
}

export async function tick(input: FakeNode, checked: boolean) {
  input.checked = checked;
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
  await flush();
}

export const pickRows = (root: FakeNode) => withPart(root, "setup-pick");
export const pickIds = (root: FakeNode) => pickRows(root).map((row) => attribute(row, "data-pick"));
export function pickRow(root: FakeNode, id: string): FakeNode {
  const row = pickRows(root).find((r) => attribute(r, "data-pick") === id);
  if (!row) throw new Error(`no pick ${id}`);
  return row;
}
export const box = (row: FakeNode) => must(all(row, "input")[0], "checkbox");
