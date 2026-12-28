import { Channel, invoke } from "@tauri-apps/api/core";
import { flushSync } from "preact/compat";
import { type CoreEvent, isCoreEvent } from "../../ui/kit/events";
import type { CallOptions, Feature, Host, Method, Reply } from "../../ui/kit/host";
import { plainError } from "./connectionCopy";

export type Mode = "managed" | "local" | "remote";

export interface Connection {
  mode?: Mode;
  target?: string;
  connection?: string;
  other_core?: boolean;
  signed_in: boolean;
  // Display only. Signing in survives a temporary loss of contact with core.
  unreachable?: boolean;
  local_key?: boolean;
  remembered: boolean;
  keyring_pending?: boolean;
  starting?: boolean;
  key_file?: string;
  key_refused?: string;
  key_save_failed?: string;
  url?: string;
  ca_file?: string;
  core_path?: string;
  core_source?: string;
  core?: {
    state: "running" | "stopped" | "recovering" | "paused" | "missing";
    pid?: number;
    version?: string;
    adopt?: string;
    detail?: string;
    stop_reason?: "stopped_by_user" | "not_started";
    repair?: "settings" | "address";
    background: boolean;
  };
  error?: string;
  link?: "https" | "here" | "tailscale" | "tailscale_off" | "plain";
  home?: string;
  quit_stops?: boolean;
}

export interface ConnectionChange {
  mode: Mode;
  url?: string;
  ca_file?: string;
  core_path?: string;
  core_source?: string;
}

export interface Versions {
  source?: string;
  available: { version: string }[];
  source_error?: string;
  installed: {
    id: string;
    kind: "signed" | "adopted" | "bundled";
    version?: string;
    adopted_from?: string;
  }[];
  selected?: string;
  previous?: string;
  failed?: { version: string; reason: string };
  outcome?: {
    seq: number;
    action: "install" | "rollback" | "adopt";
    version: string;
    result: "done" | "cancelled" | "failed";
    detail?: string;
  };
  bundled?: { version: string; problem?: string };
}

export async function reply<T>(cmd: string, args?: Record<string, unknown>): Promise<Reply<T>> {
  try {
    return { status: 200, body: await invoke<T>(cmd, args) };
  } catch (e) {
    return { status: 400, error: { code: "refused", message: String(e) } };
  }
}

let signingOut: Promise<unknown> = Promise.resolve();
const afterSignOut = <T>(cmd: string, args: Record<string, unknown>) => {
  const send = () => invoke<T>(cmd, args);
  return signingOut.then(send, send);
};

export const connectionGet = () => invoke<Connection>("connection_get");
export const connectionSet = (change: ConnectionChange) =>
  afterSignOut<Connection>("connection_set", { change });
export interface KeyEntryResult {
  status: "signed_in" | "wrong_key" | "cancelled" | "error";
  connection: Connection;
}
export const keyEntry = (change?: ConnectionChange) =>
  afterSignOut<KeyEntryResult>("key_entry", { change: change ?? null });
export const viewHome = (home: { address: string; id: string; name: string }) =>
  afterSignOut<KeyEntryResult>("view_home", home);
export const viewDevice = () => afterSignOut<Connection>("view_device", {});
export const certificateChoose = () => invoke<string | null>("certificate_choose");
export const canChooseFiles = () =>
  typeof navigator !== "undefined" &&
  /\bLinux\b/.test(navigator.userAgent) &&
  !/Android/.test(navigator.userAgent);
export const coreAskAgain = async (c: Connection): Promise<Connection> => {
  await invoke("core_call", { method: "GET", path: "/status", body: null, core: c.connection ?? null });
  return connectionGet();
};
export const coreRestart = () => invoke<Connection>("core_restart");
export const coreVersions = () => invoke<Versions>("core_versions");
export const coreInstall = (version: string) => invoke<void>("core_install", { version });
export const coreRollback = (version: string) => invoke<void>("core_rollback", { version });
export const coreAdopt = () => invoke<void>("core_adopt");
export const panelOpen = () => invoke<void>("panel_open");
export const coreStart = () => invoke<Connection>("core_start");
export const coreRepair = () => invoke<Connection>("core_repair");
export const coreAction = (c: Connection) => (c.core?.state === "running" ? coreRestart : coreStart);

export function sameCore(a: Connection, b: Connection): boolean {
  return (
    a.mode === b.mode &&
    a.target === b.target &&
    a.connection === b.connection &&
    Boolean(a.other_core) === Boolean(b.other_core) &&
    a.signed_in === b.signed_in &&
    Boolean(a.keyring_pending) === Boolean(b.keyring_pending) &&
    Boolean(a.starting) === Boolean(b.starting)
  );
}

export type RefreshKind = "remount" | "show" | "show-and-host";

export function refreshKind(prev: Connection, next: Connection): RefreshKind {
  if (!sameCore(prev, next)) return "remount";
  return prev.remembered !== next.remembered ? "show-and-host" : "show";
}

type EventMessage = { kind: "event"; event: unknown } | { kind: "ended"; why: string | null };

export const usable = (c: Connection) => Boolean(c.target && c.signed_in && !c.other_core);

export function coreEvents(
  core: string | null,
  types: readonly string[],
  on: (event: CoreEvent) => void,
  ended: (why?: string) => void,
): () => void {
  let id: number | undefined;
  let finished = false;
  const channel = new Channel<EventMessage>();
  channel.onmessage = (message) => {
    if (finished) return;
    if (message.kind === "event") {
      if (isCoreEvent(message.event)) on(message.event);
      return;
    }
    finished = true;
    ended(message.why ?? undefined);
  };
  const close = (opened: number) => invoke<void>("core_events_close", { id: opened }).catch(() => {});
  invoke<number>("core_events_open", { types: [...types], core, on: channel }).then(
    (opened) => {
      id = opened;
      if (finished) close(opened);
    },
    (e) => {
      if (finished) return;
      finished = true;
      ended(String(e));
    },
  );
  return () => {
    if (finished) return;
    finished = true;
    if (id !== undefined) close(id);
  };
}

const ROTATE = "/management-key/rotate";

const ROTATION_REFUSALS = new Set([
  "finish native key entry first",
  "a rotation is already in progress",
  "only the app's window may call this",
]);

function read(name: string): string | null {
  try {
    return localStorage.getItem(name);
  } catch {
    return null;
  }
}

function write(name: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(name);
    else localStorage.setItem(name, value);
  } catch {}
}

function withLogin<T>(reply: Reply<T>): Reply<T> {
  const login = (reply.details as { error?: { login?: unknown } } | undefined)?.error?.login;
  return reply.error && typeof login === "string" ? { ...reply, error: { ...reply.error, login } } : reply;
}

export function appHost(
  conn: Connection,
  changed: (c: Connection) => void,
  refreshed: (c: Connection) => void = () => {},
  current: () => boolean = () => true,
  unavailable: (down: boolean) => void = () => {},
): Host {
  // A single read can fail while core still answers, as can the event stream.
  let missedRead = false;
  let missedStream = false;
  let reported: boolean | undefined;
  const contact = (result: "answered" | "read-failed" | "stream-failed") => {
    if (conn.mode === "managed" || !current()) return;
    if (result === "answered") {
      missedRead = false;
      missedStream = false;
    } else if (result === "read-failed") missedRead = true;
    else missedStream = true;
    const down = missedRead && missedStream;
    // The window may still be showing a failure from the previous host for this core.
    if (reported === down || (!down && result !== "answered")) return;
    reported = down;
    unavailable(down);
  };

  let signed = conn.signed_in;
  const core = conn.connection ?? null;
  const features = new Set<Feature>(["rotateManagementKey", "confirmsKeyReplacement"]);
  if (conn.mode === "local" || conn.mode === "remote") features.add("signOut");
  if (conn.mode === "managed") {
    features.add("httpOnly");
    features.add("followsCoreAddress");
  }
  return {
    async call<T>(method: Method, path: string, body?: unknown, options?: CallOptions): Promise<Reply<T>> {
      try {
        if (method === "POST" && path === ROTATE) {
          let reply: Reply<T>;
          try {
            reply = await invoke<Reply<T>>("management_key_rotate");
          } catch (e) {
            const why = String(e);
            if (ROTATION_REFUSALS.has(why)) return { status: 409, error: { code: "refused", message: why } };
            throw e;
          }
          connectionGet().then(refreshed, () => {});
          return reply;
        }
        const answer = await invoke<Reply<T>>("core_call", {
          method,
          path,
          body: body ?? null,
          core,
          ...(options?.ifMatch === undefined ? {} : { ifMatch: options.ifMatch }),
        });
        if (answer.status >= 200 && answer.status < 300) contact("answered");
        else if (
          method === "GET" &&
          answer.status === 0 &&
          !options?.signal?.aborted &&
          ["io", "dns", "timeout", "tls", "tailscale"].includes(answer.error?.code ?? "")
        )
          contact("read-failed");
        return withLogin(answer);
      } catch (e) {
        return { status: 0, error: { code: "unavailable", message: String(e) } };
      }
    },
    async upload<T>(path: string, data: Blob): Promise<Reply<T>> {
      try {
        return await invoke<Reply<T>>("core_upload", new Uint8Array(await data.arrayBuffer()), {
          headers: core ? { "x-pluxy-path": path, "x-pluxy-core": core } : { "x-pluxy-path": path },
        });
      } catch (e) {
        return { status: 0, error: { code: "unavailable", message: String(e) } };
      }
    },
    signedIn: () => signed,
    async signIn() {
      const result = await keyEntry();
      signed = result.connection.signed_in;
      changed(result.connection);
      return result.status === "signed_in" ? undefined : (result.connection.error ?? "Sign-in cancelled");
    },
    signOut() {
      if (!current()) return;
      signed = false;
      flushSync(() => changed({ ...conn, signed_in: false }));
      signingOut = invoke<Connection>("sign_out", { core }).then(changed, (e) =>
        changed({ ...conn, signed_in: false, error: `signing out: ${e}` }),
      );
    },
    prefs: {
      get: (name) => read(`pluxy.${name}`),
      set: (name, value) => write(`pluxy.${name}`, value),
    },
    features,
    address: conn.target?.replace(/\/+$/, "") || undefined,
    restartCore:
      conn.mode === "managed"
        ? async () => {
            let next: Connection;
            try {
              next = await coreRestart();
            } catch (e) {
              throw new Error(plainError(String(e)));
            }
            if (next.error) throw new Error(plainError(next.error) ?? next.error);
            refreshed(next);
          }
        : undefined,
    saveFile: (name, text) => invoke<string>("file_save", { name, text }),
    events: (types, on, ended) =>
      coreEvents(
        core,
        types,
        (event) => {
          if (event.type === "ready") contact("answered");
          on(event);
        },
        (why) => {
          if (why === "unreachable") contact("stream-failed");
          ended(why);
        },
      ),
  };
}

export const privacyGet = () => invoke<boolean>("privacy_get");
export const privacySet = (on: boolean) => invoke<boolean>("privacy_set", { on });
export type Rgb = [number, number, number];
export const appearanceSet = (dark: boolean, followsSystem: boolean, page: Rgb) =>
  invoke<void>("appearance_set", { dark, followsSystem, page });

export interface StartupPreferences {
  autostart_enabled: boolean;
  silent_start_enabled: boolean;
  start_core_on_launch: boolean;
}
export interface StartupView extends StartupPreferences {
  registration_owned: boolean;
  registration_conflict: boolean;
  sign_in: boolean;
}
export const startupGet = () => invoke<StartupView>("startup_get");
export const startupSet = (preferences: StartupPreferences) =>
  invoke<StartupView>("startup_set", { preferences });

export type Background =
  | { state: "hidden" }
  | { state: "unavailable"; reason: string }
  | { state: "taken"; config: string | null; asked: boolean }
  | { state: "off" }
  | { state: "on"; logs: string };
export const backgroundGet = () => invoke<Background>("background_get");
export const backgroundSet = (on: boolean) => invoke<Background>("background_set", { on });
export const backgroundRemoveTaken = (config: string) =>
  invoke<Background>("background_remove_taken", { config });

export type RemovalOutcome = "done" | "nothing" | "failed";
export interface RemovalStep {
  what: string;
  outcome: RemovalOutcome;
  detail: string;
}
export interface RemovalReport {
  steps: RemovalStep[];
}
export interface RemovalPlan {
  program: "uninstaller" | "by_hand";
  store: string;
}
export const removalPlan = () => invoke<RemovalPlan>("removal_plan");
export const removalRun = () => invoke<RemovalReport>("removal_run");
export const removalFinish = (keepSignIns: boolean) =>
  invoke<RemovalReport>("removal_finish", { keepSignIns });

export type CloseBehavior = "ask" | "exit" | "minimize-to-tray";
export interface WindowPreferences {
  close_behavior: CloseBehavior;
  tray: boolean;
  ask_without_tray: boolean;
  notifications?: boolean;
}
export const windowGet = () => invoke<WindowPreferences>("window_get");
export const windowSet = (closeBehavior: CloseBehavior) =>
  invoke<WindowPreferences>("window_set", { closeBehavior });
export const notificationsSet = (on: boolean) => invoke<WindowPreferences>("notifications_set", { on });
export type ClosePromptKind = "ask" | "no-tray";
export const windowClose = (
  action: Exclude<CloseBehavior, "ask">,
  remember: boolean,
  kind: ClosePromptKind,
) => invoke<void>("window_close", { action, remember, kind });

export type TailscaleState =
  | "not_installed"
  | "not_running"
  | "logged_out"
  | "needs_approval"
  | "stopped"
  | "starting"
  | "running"
  | "other_user"
  | "unknown";
export type TailscaleAction = "sign_in" | "reconnect" | "open_tailscale";
export type TailscaleNext =
  | { kind: "link"; label: string; url: string }
  | { kind: "action"; label: string; action: TailscaleAction; consent: boolean }
  | { kind: "command"; label: string; command: string }
  | { kind: "refresh"; label: string };
export interface TailscaleMachine {
  name: string;
  dns_name?: string;
  ips: string[];
  os: string;
  online: boolean;
}
export interface TailscaleStatus {
  state: TailscaleState;
  message: string;
  next?: TailscaleNext;
  login_url?: string;
  tailnet?: string;
  magic_dns: boolean;
  https: boolean;
  this_machine?: TailscaleMachine;
  peers: TailscaleMachine[];
}
export interface TailscaleWay {
  url: string;
  reach: "serve" | "direct";
  remote_management: boolean;
}
export interface TailscalePluxy {
  name: string;
  dns_name?: string;
  os: string;
  ways: TailscaleWay[];
}
export interface TailscaleDiscovery {
  state: TailscaleState;
  message: string;
  next?: TailscaleNext;
  machines: TailscalePluxy[];
  checked: number;
  online: number;
  complete: boolean;
}
export type TailscaleProblemCode =
  | Exclude<TailscaleState, "running">
  | "not_operator"
  | "no_app"
  | "changed"
  | "no_answer"
  | "tailscale_refused"
  | "refused"
  | "ended"
  | "ports_taken"
  | "funnel";
export interface TailscaleProblem {
  code: TailscaleProblemCode;
  message: string;
  next?: TailscaleNext;
}
export interface TailscaleActionPlan {
  action: TailscaleAction;
  plan?: string;
  steps: string[];
  commands: string[];
  problem?: TailscaleProblem;
  status: TailscaleStatus;
}
export const tailscaleStatus = () => invoke<TailscaleStatus>("tailscale_status");
export const tailscalePluxyMachines = () => invoke<TailscaleDiscovery>("tailscale_pluxy_machines");
export const tailscaleActionPreview = (action: TailscaleAction) =>
  invoke<TailscaleActionPlan>("tailscale_action_preview", { action });
export const tailscaleActionRun = (action: TailscaleAction, plan: string) =>
  invoke<TailscaleStatus>("tailscale_action_run", { action, plan });

const PROBLEM_CODES: readonly string[] = [
  "not_installed",
  "not_running",
  "logged_out",
  "needs_approval",
  "stopped",
  "starting",
  "other_user",
  "unknown",
  "not_operator",
  "no_app",
  "changed",
  "no_answer",
  "tailscale_refused",
  "refused",
] satisfies TailscaleProblemCode[];

const isProblemCode = (code: unknown): code is TailscaleProblemCode =>
  typeof code === "string" && PROBLEM_CODES.includes(code);

const ACTIONS: readonly string[] = ["sign_in", "reconnect", "open_tailscale"] satisfies TailscaleAction[];
const isAction = (a: unknown): a is TailscaleAction => typeof a === "string" && ACTIONS.includes(a);

function nextOf(n: unknown): TailscaleNext | undefined {
  if (typeof n !== "object" || n === null || !("kind" in n) || !("label" in n)) return undefined;
  const { kind, label } = n;
  if (typeof label !== "string") return undefined;
  if (kind === "refresh") return { kind, label };
  if (kind === "link" && "url" in n && typeof n.url === "string") return { kind, label, url: n.url };
  if (kind === "command" && "command" in n && typeof n.command === "string")
    return { kind, label, command: n.command };
  if (
    kind === "action" &&
    "action" in n &&
    isAction(n.action) &&
    "consent" in n &&
    typeof n.consent === "boolean"
  )
    return { kind, label, action: n.action, consent: n.consent };
  return undefined;
}

export function tailscaleProblemOf(e: unknown): TailscaleProblem {
  if (typeof e === "object" && e !== null && "code" in e && "message" in e) {
    const { code, message } = e;
    if (isProblemCode(code) && typeof message === "string") {
      const next = "next" in e ? nextOf(e.next) : undefined;
      return next ? { code, message, next } : { code, message };
    }
  }
  return { code: "refused", message: String(e) };
}
