import type { ComponentChildren } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import { problem, type SetupClient } from "../../ui/kit/api";
import { chatModelGroups, type ModelGroup } from "../../ui/kit/api/system";
import { Info, StateChip } from "../../ui/kit/base";
import type { Reply } from "../../ui/kit/host";
import {
  AgentToolsSection,
  agentToolsProblemText,
  choiceFor,
  useAgentToolsChoice,
} from "../../ui/kit/pages/agentTools";
import {
  sendTestWord,
  settingsLeftLine,
  TestLine,
  toolStateChip,
  useToolTest,
} from "../../ui/kit/pages/tool";
import { ToolMark } from "../../ui/kit/pages/toolMark";
import { NoteLine, type RowNote, removeSettingsWord } from "../../ui/kit/pages/tools";
import { ToolUpdateCard } from "../../ui/kit/pages/toolUpdate";
import { providerName } from "../../ui/kit/parts";
import { SettingRow } from "../../ui/kit/parts/settingRow";
import { toolState } from "../../ui/kit/parts/toolRow";
import { usePrivacy } from "../../ui/kit/privacy";
import { strings } from "../../ui/kit/strings";
import { Button, Choices, Notice, useAction, useCoreEvents, useKit, useLoad } from "../../ui/kit/ui";
import { LAUNCHER } from "./addonItems";
import { Backups } from "./backups";
import { folderWait } from "./clientHelp";
import { type DeviceCatalog, device } from "./device";
import { historyKey } from "./environment";
import { type Environment, PathText, plainPath } from "./environmentBlock";
import { type Connection, connectionGet, reply } from "./host";
import { keptTerminal, launcherProblem, useDeviceChanged } from "./startCli";
import { cancelled, nativeReply, plainReply, useShown } from "./toolWords";

const t = strings("toolPage", {
  onThisComputer: "On this computer",
  reading: "Reading {tool}'s settings…",
  elsewhere: "{tool}'s settings point at {address}, not at this pluxy.",
  refused: "pluxy will not change {path}, so {tool} stays as it is.",
  why: "Why: {reason}",
  refusedHow: "How to fix it",
  refusedFix: "Fix the file and press Read this file, or put back the copy from before pluxy changed it.",
  addon: "To connect {tool}, the app needs its {tool} add-on.",
  safeMode: "Safe mode is on, so tool add-ons are paused.",
  readFailed: "Could not read {tool}'s settings. {reason}",
  tampered:
    "The {tool} add-on's files changed after it was installed, so the app won't run it. Install it again from Add-ons.",
  stale:
    "Could not read {tool}'s settings again, so what this page shows may be out of date. Nothing is written until they are read. {reason}",
  addonsUnread: "Could not check the {tool} add-on, so nothing is read yet. {reason}",
  addonsAgain: "Could not check the {tool} add-on again, so nothing is read or written until it is. {reason}",
  noPluxy: "Connect waits until the app is connected to pluxy.",
  keyKept: "The key made for {tool} is kept: Connect uses it next time.",
  waiting: "Answer the confirmation window to go on.",
  doneConnected: "Connected. If {tool} is running, start it again so it reads the new settings.",
  doneDisconnected: "Disconnected. {tool} is back as it was.",
  doneRemoved: "pluxy's settings are out of {tool}'s file.",
  keyFailed: "Could not make a key for {tool}. {reason}",
  noBackup: "There is no copy from before pluxy changed this file.",
  unserved:
    "Your accounts do not offer {model}. Choose a served model, or add an account that offers it; Connect still saves this name.",
  unservedNone:
    "Your accounts do not offer {model}. Add an account that offers it on Accounts; Connect still saves this name.",
  chooseModel: "Choose {label}",
  otherModel: "Other model…",
  refreshSuggestions: "Refresh suggestions",
  suggestionsFailed: "Could not read the models pluxy serves. {reason}",
  connect: "Connect {tool}",
  update: "Connect again",
  save: "Save",
  disconnect: "Disconnect",
  notMine:
    "pluxy did not make these settings, so Disconnect has nothing to put back. To stop {tool} using pluxy, change its settings by hand.",
  readFile: "Read this file",
  restoreBackup: "Restore backup",
  turnOn: "Turn it on",
  openAddons: "Open Add-ons",
  tryAgain: "Try again",
  start: "Start {tool}",
  startTitle: "Start",
  folder: "Folder",
  recent: "Recent folders",
  recentPick: "Recent",
  terminal: "Terminal",
  windowsConsole: "Windows console",
  needFolder: "Start stays off until you choose a folder.",
  needLauncher: "Starting {tool} from here needs the Launcher add-on.",
  more: "Settings file, key and backups",
  whichFile: "Which file",
  fileDefault: "Default",
  program: "Program to start",
  programNote: "Leave empty to use {program} from the system.",
  key: "Key",
  keyMade: "Created for {tool}",
  keyEntered: "Entered by you",
  keyNone: "None yet",
  keyNote: "The app keeps the key. {tool} gets it only after you confirm.",
  keyPick: "Which key",
  useExisting: "Use an existing key…",
  enteredLabel: "{tool} (your key)",
  changes: "What Connect changes",
  writesTo: "Writes to",
  addressNow: "Address now",
  addressAfter: "Address after",
  keyInFile: "Key in the file",
  nothing: "None",
  yes: "Yes",
  no: "No",
  backups: "Backups",
  restoreNote: "Puts the file back as it was before pluxy first changed it.",
  leftAsIs: "What pluxy does with it",
  agentOffFailed: "Disconnect stopped: could not first take pluxy's agent tools out of {tool}. {reason}",
});

const DONE = { connect: "doneConnected", disconnect: "doneDisconnected", remove: "doneRemoved" } as const;

export interface Secret {
  id: string;
  label: string;
  created?: number;
  client_key?: { client: string; core?: { mode?: string; origin: string }; key_id?: string; masked?: string };
}

export function originOf(address: string | undefined | null): string | undefined {
  if (!address) return undefined;
  try {
    return new URL(address).origin;
  } catch {
    return address.replace(/\/+$/, "");
  }
}

export function usableKeys(
  pkg: string,
  address: string | undefined,
  secrets: Secret[] | undefined,
): Secret[] {
  const here = originOf(address);
  return (secrets ?? []).filter((s) => {
    const k = s.client_key;
    if (!k) return true;
    return k.client === pkg && here !== undefined && originOf(k.core?.origin) === here;
  });
}

export function keyFor(
  pkg: string,
  address: string | undefined,
  secrets: Secret[] | undefined,
  chosen: string,
): Secret | undefined {
  const usable = usableKeys(pkg, address, secrets);
  const bound = usable.filter((s) => s.client_key);
  return usable.find((s) => s.id === chosen) ?? bound.sort((a, b) => (b.created ?? 0) - (a.created ?? 0))[0];
}

export const keyMadeFor = (key: Secret, tool: string) => !!key.client_key && key.label === tool;

export const answeredNo = (e: string | undefined) =>
  cancelled(e) || !!e?.startsWith("native enable cancelled;");

export const sentence = (s: string) => (s.startsWith("pluxy") ? s : s.charAt(0).toUpperCase() + s.slice(1));

const NOT_APPLIED = "is not applied to these targets";
const RESTARTS = /a call may restart it in (\d+) ms/;
const TAMPERED = /changed since (it was|they were) installed/;

export type ToolIntent = "connect" | "disconnect";

function readIntent(): ToolIntent | undefined {
  const hash = typeof location === "undefined" ? "" : location.hash;
  const q = hash.indexOf("?");
  if (q === -1) return undefined;
  const params = new URLSearchParams(hash.slice(q + 1));
  const value = params.get("do");
  if (value !== "connect" && value !== "disconnect") return undefined;
  params.delete("do");
  const rest = params.toString();
  const next = hash.slice(0, q) + (rest ? `?${rest}` : "");
  try {
    if (typeof history !== "undefined" && typeof history.replaceState === "function") {
      const base = `${location.pathname ?? ""}${location.search ?? ""}`;
      history.replaceState(history.state ?? null, "", `${base}${next}`);
    }
  } catch {}
  return value;
}

export type AddonState = "loading" | "unread" | "on" | "missing" | "off" | "safe";

export function addonState(catalog: DeviceCatalog | undefined, pkg: string): AddonState {
  if (!catalog) return "loading";
  if (catalog.safe_mode) return "safe";
  const p = catalog.packages.find((x) => x.id === pkg);
  if (!p) return "missing";
  if (!p.enabled || (p.tier === "native" && !p.authorized)) return "off";
  return "on";
}

function useCatalog() {
  const catalog = useLoad("appExtensions", () => device.list().then(plainReply));
  useDeviceChanged(catalog.reload);
  const unread = catalog.phase === "failed";
  return { catalog, data: unread ? undefined : catalog.data, unread, again: unread && !!catalog.data };
}

export interface ReadBack {
  state: "configured" | "not-configured" | "needs-update" | "refused";
  reason?: string;
  base_url?: string | null;
  key_set?: boolean;
}

export interface Pin {
  selected: string;
  target: string;
  link: string | null;
  [k: string]: unknown;
}

export interface ToolPreview {
  targets: Pin[];
  applied: boolean;
  settings_left?: boolean;
}

const leftBehind = (preview: ToolPreview | undefined, settings: ReadBack | undefined): boolean =>
  preview?.settings_left === true && settings?.state !== "configured" && settings?.state !== "refused";

export function installedOf(
  found: boolean | undefined,
  state: ReadBack["state"] | undefined,
): boolean | undefined {
  if (state === "configured" || state === "needs-update" || state === "refused") return true;
  return found;
}

export function readingState(found: boolean | undefined, settings: ReadBack): string {
  const installed = installedOf(found, settings.state);
  return toolState({ installed: installed === true, state: settings.state }, installed === undefined);
}

export interface ExtraTool {
  client: SetupClient;
  unchecked: boolean;
  reason?: string;
}

const EXTRA = [
  {
    id: "claude-desktop",
    name: "Claude Desktop",
    pkg: "pluxy/claude-desktop",
    config: "~/.config/Claude-3p",
  },
  { id: "grok-build", name: "Grok Build", pkg: "pluxy/grok-setup", config: "~/.grok/config.toml" },
  { id: "hermes", name: "Hermes Agent", pkg: "pluxy/hermes-setup", config: "~/.hermes/config.yaml" },
] as const;

export async function readExtraTools(
  catalog: DeviceCatalog | undefined,
  found?: SetupClient[],
): Promise<ExtraTool[]> {
  const conn = await connectionGet().catch(() => undefined);
  const core = conn?.signed_in ? conn.target : undefined;
  return Promise.all(
    EXTRA.map(async (x): Promise<ExtraTool> => {
      const seen = found?.find((c) => c.id === x.id);
      let settings: ReadBack | undefined;
      let target: string | undefined;
      let left = false;
      if (addonState(catalog, x.pkg) === "on") {
        const r = await nativeReply<ToolPreview & { settings?: ReadBack; config?: ReadBack }>(
          "program_call",
          {
            package: x.pkg,
            op: "preview",
            input: core ? { base_url: core } : {},
          },
        );
        settings = r.body?.settings ?? r.body?.config;
        target = r.body?.targets?.[0]?.target;
        left = leftBehind(r.body, settings);
      }
      const installed = installedOf(seen?.installed, settings?.state);
      const unchecked = !settings || installed === undefined;
      const state = left ? "not-configured" : settings?.state;
      return {
        client: {
          id: x.id,
          name: x.name,
          installed: installed === true,
          ...(seen?.version ? { version: seen.version } : {}),
          config: target ?? seen?.config ?? x.config,
          state: unchecked || !state ? "unchecked" : state,
        },
        unchecked,
        ...(settings?.state === "refused" && settings.reason ? { reason: settings.reason } : {}),
      };
    }),
  );
}

let tickets = 0;
const newTicket = () => `tool-page-${Date.now().toString(36)}-${++tickets}`;

export type ToolCall = <T>(op: string, input: Record<string, unknown>) => Promise<Reply<T>>;

export function useToolSetup<P extends ToolPreview>(o: {
  pkg: string;
  name: string;
  scan: string;
  env?: Environment;
  importing?: boolean;
  selection: Record<string, unknown>;
  previewWith?: (found: SetupClient | undefined) => Record<string, unknown>;
  isDefault: boolean;
  canRead: boolean;
  settings: (p: P) => ReadBack;
  onRead: (p: P) => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const { catalog, data, unread, again } = useCatalog();
  const addon: AddonState = unread ? "unread" : addonState(data, o.pkg);
  const launcher: AddonState = unread ? "unread" : addonState(data, LAUNCHER);
  const [conn, setConn] = useState<Connection | null>();
  useEffect(() => {
    connectionGet().then(setConn, () => setConn(null));
  }, []);
  const core = conn?.signed_in ? conn.target : undefined;
  const secrets = useLoad("secrets", () => nativeReply<{ secrets?: Secret[] }>("vault_secrets"));
  const [chosen, setChosen] = useState("");
  const [made, setMade] = useState<Secret>();
  const listed = secrets.data?.secrets;
  const known = made && !listed?.some((k) => k.id === made.id) ? [...(listed ?? []), made] : listed;
  const keys = usableKeys(o.pkg, core, known);
  const key = keyFor(o.pkg, core, known, chosen);
  const served = useLoad("models", () => api.servedModels());
  const [scan, setScan] = useState<SetupClient>();
  const [scanAgain, setScanAgain] = useState(0);
  const rescan = () => setScanAgain((n) => n + 1);
  useCoreEvents(["client.changed", "config.changed", "core.started"], rescan);
  const local = !!conn && conn.mode !== "remote";
  useEffect(() => {
    if (!local) return;
    let live = true;
    api.setup().then(
      (r) => {
        if (live && r.body) setScan(r.body.found.clients.find((c) => c.id === o.scan));
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [local, scanAgain]);
  const found = local && !o.env?.selection ? scan : undefined;
  const agentChoice = useAgentToolsChoice();
  const [agentNote, setAgentNote] = useState<RowNote>();

  const environment = o.env ? { environment: o.env.selection } : {};
  const call: ToolCall = (op, input) =>
    nativeReply("program_call", { package: o.pkg, op, input, ...environment });

  const asked = { ...o.selection, ...o.previewWith?.(found) };
  const chosenFiles = JSON.stringify([o.env?.mode ?? null, o.env?.selection ?? null, o.selection]);
  const selected = JSON.stringify([o.env?.mode ?? null, o.env?.selection ?? null, asked]);
  const { preview, hold, readFor, isCurrent } = usePreview<P>(selected);
  const [readingKey, setReadingKey] = useState<string>();
  const [readError, setReadError] = useState<{ key: string; message: string }>();
  const [initialIntent] = useState(readIntent);
  const intent = useRef<ToolIntent | undefined>(initialIntent);
  const intentFor = useRef<string | undefined>(undefined);
  const reads = useRef(0);
  const onRead = useRef(o.onRead);
  onRead.current = o.onRead;
  const readPreview = () => call<P>("preview", { ...asked, ...(core ? { base_url: core } : {}) });
  const load = async () => {
    const key = selected;
    intentFor.current ??= chosenFiles;
    const n = ++reads.current;
    setReadingKey(key);
    const r = await readFor(key, readPreview);
    if (n === reads.current) setReadingKey(undefined);
    if (!isCurrent(key)) return;
    if (r.error || chosenFiles !== intentFor.current || o.env?.selection) intent.current = undefined;
    setReadError(r.error ? { key, message: r.error.message } : undefined);
    if (r.body) onRead.current(r.body);
  };
  const showLeftBehind = async (at: string) => {
    let r = await readPreview();
    const wait = Number(RESTARTS.exec(r.error?.message ?? "")?.[1]);
    if (wait > 0) {
      await new Promise((done) => setTimeout(done, wait));
      if (!still(at)) return;
      r = await readPreview();
    }
    if (r.body?.settings_left && still(at)) hold(at, r.body);
  };
  const connKnown = conn !== undefined;
  const pending = !!o.env?.pending;
  const autoRead = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!o.isDefault) autoRead.current = undefined;
    if (!connKnown || addon !== "on" || pending || !o.isDefault || autoRead.current === selected) return;
    autoRead.current = selected;
    load();
  }, [connKnown, addon, pending, selected]);
  const reading = readingKey === selected;
  const failed = readError?.key === selected ? readError.message : undefined;
  const stale = !!preview && failed !== undefined;
  const settings = preview ? o.settings(preview) : undefined;
  const left = leftBehind(preview, settings);
  const state = left ? "not-configured" : settings ? readingState(found?.installed, settings) : undefined;
  const agentClient = o.isDefault && settings && settings.state !== "refused" ? found : undefined;
  const agentConnected = settings?.state === "configured";

  const live = useRef(true);
  const tickets = useRef(new Set<string>());
  useEffect(() => {
    live.current = true;
    const open = tickets.current;
    return () => {
      live.current = false;
      for (const ticket of open) reply("program_cancel", { ticket });
      open.clear();
    };
  }, []);
  const writeCall: ToolCall = async (op, input) => {
    const ticket = newTicket();
    tickets.current.add(ticket);
    try {
      return await nativeReply("program_call", { package: o.pkg, op, input, ticket, ...environment });
    } finally {
      tickets.current.delete(ticket);
    }
  };
  const still = (at: string) => live.current && isCurrent(at);
  const setAgentTools = async (on: boolean): Promise<string | undefined> => {
    const r = await api.setAgentTools(o.scan, on);
    if (r.status === 401) {
      unauthorized();
      return "";
    }
    const why = problem(r);
    if (why !== undefined) return p.text(why);
    if (r.body && live.current) setScan(r.body.client);
    return undefined;
  };
  const takeIntent = (): ToolIntent | undefined => {
    const next = intent.current;
    intent.current = undefined;
    return next;
  };
  const [working, setWorking] = useState<string>();
  const [outside, setOutside] = useState(false);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<"connect" | "disconnect" | "remove" | false>(false);
  const [kept, setKept] = useState(false);
  const busyNow = useRef(false);
  const run = async (name: string, step: () => Promise<string | undefined>) => {
    if (busyNow.current) return;
    busyNow.current = true;
    setWorking(name);
    setError(undefined);
    setDone(false);
    setKept(false);
    setAgentNote(undefined);
    const out = await step();
    busyNow.current = false;
    if (!live.current) return;
    setWorking(undefined);
    if (out) setError(out);
  };
  const failure = (r: Reply<unknown>, map?: (m: string) => string): string | undefined => {
    if (!r.error) return undefined;
    const m = r.error.message;
    if (cancelled(m)) return "";
    return map ? map(m) : m;
  };
  const connect = (input: Record<string, unknown>) =>
    run("connect", async () => {
      const at = selected;
      const shown = preview;
      if (!shown || stale) return undefined;
      const addTools = !!agentClient && choiceFor(agentClient, agentChoice, agentConnected) === true;
      let id = key?.id;
      let fresh = false;
      if (!id) {
        const capture = await nativeReply<Secret>("client_key_capture", { label: o.name, client: o.pkg });
        if (!capture.body) {
          secrets.reload();
          const m = capture.error?.message ?? "";
          return cancelled(m) ? undefined : t("keyFailed", { tool: o.name, reason: sentence(m) });
        }
        id = capture.body.id;
        fresh = true;
        setMade(capture.body);
        setChosen(id);
        secrets.reload();
        if (!still(at)) {
          setKept(true);
          return undefined;
        }
      }
      const r = await writeCall("apply", { targets: shown.targets, base_url: core, key: id, ...input });
      secrets.reload();
      if (!still(at)) return undefined;
      const e = failure(r);
      if (e !== undefined) {
        setKept(fresh);
        if (e) void showLeftBehind(at);
        return e;
      }
      setDone("connect");
      if (addTools) {
        const why = await setAgentTools(true);
        if (!live.current) return undefined;
        if (why) setAgentNote({ tone: "danger", text: agentToolsProblemText(why), reason: why });
      }
      load();
      if (local) void api.scanSetup();
      return undefined;
    });
  const undo = (op: "clear" | "restore") =>
    run(op, async () => {
      const at = selected;
      if (!preview || stale) return undefined;
      if (op === "clear" && agentClient?.agent_tools === "on") {
        const why = await setAgentTools(false);
        if (why !== undefined) return why && t("agentOffFailed", { tool: o.name, reason: sentence(why) });
        if (!still(at)) return undefined;
      }
      const r = await writeCall(op, { targets: preview.targets });
      if (!still(at)) return undefined;
      const e = failure(r, (m) => (m.includes(NOT_APPLIED) ? t("noBackup") : m));
      if (e !== undefined) return e;
      if (op === "clear") setDone(left ? "remove" : "disconnect");
      load();
      if (local) void api.scanSetup();
      return undefined;
    });
  const write = (name: string, step: (call: ToolCall) => Promise<Reply<unknown>>, after: () => void = load) =>
    run(name, async () => {
      const at = selected;
      const r = await step(writeCall);
      if (!still(at)) return undefined;
      const e = failure(r);
      if (e !== undefined) return e;
      after();
      return undefined;
    });
  const turnOn = () =>
    run("addon", async () => {
      const r = plainReply(await device.setEnabled(o.pkg, true));
      catalog.reload();
      return r.error && answeredNo(r.error.message) ? "" : failure(r);
    });
  const enterKey = () =>
    run("key", async () => {
      const r = await nativeReply<Secret>("client_key_enter", {
        label: t("enteredLabel", { tool: o.name }),
        client: o.pkg,
      });
      secrets.reload();
      if (r.body) setChosen(r.body.id);
      return failure(r);
    });
  const locked = !!working || outside || !!o.importing;
  const busy = locked || reading;
  const blocked = connKnown && !core ? [t("noPluxy")] : [];

  return {
    name: o.name,
    pkg: o.pkg,
    scan: o.scan,
    env: o.env,
    addon,
    launcher,
    retryAddons: catalog.reload,
    addonsError: unread ? catalog.error : undefined,
    addonsAgain: again,
    turnOn,
    conn,
    core,
    call,
    secrets,
    keys,
    key,
    setChosen,
    enterKey,
    served,
    found,
    preview,
    settings,
    state,
    left,
    canDisconnect: preview?.applied === true || preview?.settings_left === true,
    reading,
    failed,
    stale,
    load,
    canRead: o.canRead && addon === "on" && !pending && connKnown,
    isDefault: o.isDefault,
    working,
    busy,
    locked,
    confirming: (!!working || outside) && working !== "key",
    current: () => still(selected),
    setOutside,
    writable: addon === "on" && !busy && !!preview && !stale && !o.env?.pending,
    blocked,
    error,
    done,
    kept,
    setDone,
    intent: intent.current,
    takeIntent,
    connect,
    disconnect: () => undo("clear"),
    restore: () => undo("restore"),
    write,
    agent: agentClient && {
      client: agentClient,
      connected: agentConnected,
      choice: agentChoice,
      note: agentNote,
      setNote: setAgentNote,
      changed: rescan,
    },
  };
}

export type ToolSetup = ReturnType<typeof useToolSetup>;

export function ToolHead(props: {
  tool?: string;
  name: string;
  version?: string;
  state?: string;
  where?: string;
  path?: string;
  facts?: (string | undefined)[];
  lines?: ComponentChildren;
  linesTone?: "warn";
  actions?: ComponentChildren;
}) {
  const chip = props.state ? toolStateChip(props.state) : undefined;
  const version = props.version ?? props.facts?.[0];
  const path =
    props.path ??
    (props.facts && props.facts.length > 1 ? props.facts.slice(1).filter(Boolean).join(" · ") : undefined);
  const where = props.where ?? t("onThisComputer");
  return (
    <>
      <header class="tool-hero" data-part="tool-hero">
        {props.tool && <ToolMark id={props.tool} name={props.name} size="large" />}
        <div class="tool-hero-text">
          <div class="tool-hero-top">
            <h2 class="tool-hero-name">{props.name}</h2>
            {version && <span class="tool-hero-version muted mono">{version}</span>}
            {chip && <StateChip tone={chip.tone}>{chip.word}</StateChip>}
          </div>
          <p class="tool-hero-where">
            <span>{where}</span>
            {path && (
              <>
                {" · "}
                <span class="mono" title={path}>
                  {path}
                </span>
              </>
            )}
          </p>
        </div>
      </header>
      {props.lines && (
        <section
          class="tool-callout"
          data-part="tool-callout"
          data-tone={props.linesTone ?? chip?.tone}
          role="status"
        >
          <div class="tool-callout-text">{props.lines}</div>
        </section>
      )}
      {props.actions && (
        <div class="tool-actions" data-part="tool-actions">
          {props.actions}
        </div>
      )}
    </>
  );
}

export function ToolAgentTools(props: { s: ToolSetup }) {
  const agent = props.s.agent;
  if (!agent) return null;
  return (
    <>
      <ToolUpdateCard client={agent.client} onNote={agent.setNote} onChanged={agent.changed} />
      <AgentToolsSection
        client={agent.client}
        connected={agent.connected}
        choice={agent.connected ? undefined : agent.choice}
        onDone={agent.setNote}
        onChanged={agent.changed}
      >
        {agent.note && <NoteLine note={agent.note} />}
      </AgentToolsSection>
    </>
  );
}

export function LinkButton(props: { href: string; primary?: boolean; children: ComponentChildren }) {
  return (
    <a class="btn" data-part="button" data-variant={props.primary ? "primary" : "quiet"} href={props.href}>
      {props.children}
    </a>
  );
}

export function ToolTop(props: {
  s: ToolSetup;
  start?: Start;
  facts: (string | undefined)[];
  paths: string[];
  held?: string[];
  form: () => Record<string, unknown>;
  failedRead?: { line: string; action: ComponentChildren };
  lines?: ComponentChildren;
  connectLabel?: string;
  choosing?: boolean;
}) {
  const { s } = props;
  const test = useToolTest(s.scan, () => {
    const keyId = s.key?.client_key?.key_id;
    return keyId ? { key_id: keyId } : undefined;
  });
  const shown = useShown();
  const tool = s.name;
  const path = props.paths.map(shown.path).join(", ");
  const held = [...s.blocked, ...(props.held ?? [])];
  const busy = s.busy || !!s.env?.pending;
  const canWrite = s.writable && !!s.core;
  const intentReady =
    s.intent === "disconnect"
      ? !!s.settings
      : s.intent === "connect"
        ? !!s.settings && s.served.phase !== "loading" && !props.choosing
        : false;
  useEffect(() => {
    if (s.done) test.clear();
  }, [s.done]);
  const [armed, setArmed] = useState(false);
  const [notMine, setNotMine] = useState(false);
  useEffect(() => {
    if (intentReady && !armed) setArmed(true);
  }, [intentReady, armed]);
  useEffect(() => {
    if (!armed) return;
    const action = s.takeIntent();
    if (!action) return;
    if (action === "connect") {
      if (
        (s.settings?.state === "not-configured" || s.settings?.state === "needs-update") &&
        canWrite &&
        held.length === 0
      ) {
        void s.connect(props.form());
      }
    } else if (action === "disconnect") {
      if (s.canDisconnect && canWrite) {
        void s.disconnect();
      } else if (!s.canDisconnect) {
        setNotMine(true);
      }
    }
  }, [armed]);
  const lines: ComponentChildren[] = [];
  let actions: ComponentChildren[] = [];
  let state: string | undefined;
  const readButton = (
    <Button key="read" variant="primary" onClick={s.load} disabled={busy || !s.canRead}>
      {t("readFile")}
    </Button>
  );
  const tryAgain = (
    <Button key="again" variant="primary" onClick={s.load} disabled={busy || !s.canRead}>
      {t("tryAgain")}
    </Button>
  );
  const connectButton = (label: string) => (
    <Button
      key="connect"
      variant="primary"
      busy={s.working === "connect"}
      onClick={() => s.connect(props.form())}
      disabled={!canWrite || held.length > 0}
    >
      {label}
    </Button>
  );
  const disconnect = s.canDisconnect && (
    <Button key="disconnect" busy={s.working === "clear"} onClick={s.disconnect} disabled={!canWrite}>
      {s.left ? removeSettingsWord() : t("disconnect")}
    </Button>
  );
  if (s.addon === "unread") {
    lines.push(
      <Notice key="addons" tone="danger">
        {t(s.addonsAgain ? "addonsAgain" : "addonsUnread", {
          tool,
          reason: sentence(shown.text(s.addonsError) ?? ""),
        })}
      </Notice>,
    );
    actions.push(
      <Button key="addons" variant="primary" onClick={s.retryAddons}>
        {t("tryAgain")}
      </Button>,
    );
  } else if (s.addon !== "on" && s.addon !== "loading") {
    lines.push(<p key="addon">{s.addon === "safe" ? t("safeMode") : t("addon", { tool })}</p>);
    actions.push(
      s.addon === "off" ? (
        <Button
          key="on"
          variant="primary"
          busy={s.working === "addon"}
          onClick={s.turnOn}
          disabled={!!s.working}
        >
          {t("turnOn")}
        </Button>
      ) : (
        <LinkButton key="open" href="#/device" primary>
          {t("openAddons")}
        </LinkButton>
      ),
    );
  } else if (s.failed !== undefined && !s.preview) {
    if (TAMPERED.test(s.failed)) {
      lines.push(
        <Notice key="failed" tone="danger">
          {t("tampered", { tool })}
        </Notice>,
      );
      actions.push(
        <LinkButton key="open" href="#/device" primary>
          {t("openAddons")}
        </LinkButton>,
      );
    } else if (props.failedRead) {
      lines.push(<p key="failed">{props.failedRead.line}</p>);
      actions.push(props.failedRead.action);
    } else {
      lines.push(
        <Notice key="failed" tone="danger">
          {t("readFailed", { tool, reason: sentence(shown.text(s.failed)) })}
        </Notice>,
      );
      actions.push(tryAgain);
    }
  } else if (!s.settings) {
    if (s.reading || s.addon === "loading" || (s.isDefault && !s.env?.pending)) {
      lines.push(<p key="reading">{t("reading", { tool })}</p>);
      actions.push(
        <Button key="connect" variant="primary" disabled>
          {t("connect", { tool })}
        </Button>,
      );
    } else if (!s.env?.pending) {
      actions.push(readButton);
    }
  } else {
    const st = s.settings;
    state = s.state;
    if (st.state === "refused") {
      lines.push(
        <p key="refused">
          {t("refused", { path, tool })} <Info label={t("refusedHow")}>{t("refusedFix")}</Info>
        </p>,
      );
      if (st.reason) {
        lines.push(
          <p key="why" class="muted">
            {t("why", { reason: shown.text(st.reason) })}
          </p>,
        );
      }
      actions.push(readButton);
      actions.push(
        <Button key="restore" busy={s.working === "restore"} onClick={s.restore} disabled={!s.writable}>
          {t("restoreBackup")}
        </Button>,
      );
    } else if (st.state === "configured") {
      const start = props.start;
      if (start && s.launcher === "on") {
        actions.push(
          <Button
            key="start"
            variant="primary"
            busy={start.busy}
            onClick={start.start}
            disabled={!start.ready}
          >
            {t("start", { tool })}
          </Button>,
        );
      }
      actions.push(
        <Button
          key="test"
          variant={start && s.launcher === "on" ? "quiet" : "primary"}
          busy={test.busy}
          onClick={() => void test.run()}
          disabled={!s.core}
        >
          {sendTestWord()}
        </Button>,
      );
      if (disconnect) actions.push(disconnect);
      if (notMine && !s.canDisconnect) lines.push(<p key="not-mine">{t("notMine", { tool })}</p>);
      if (test.outcome) lines.push(<TestLine key="test" outcome={test.outcome} tool={tool} />);
    } else if (s.left) {
      lines.push(<p key="left">{settingsLeftLine(tool)}</p>);
      actions.push(connectButton(props.connectLabel ?? t("connect", { tool })), disconnect);
    } else if (st.state === "needs-update") {
      const address = st.base_url && originOf(st.base_url) !== originOf(s.core) ? st.base_url : undefined;
      if (address) lines.push(<p key="update">{t("elsewhere", { tool, address: shown.text(address) })}</p>);
      actions.push(connectButton(props.connectLabel ?? t("update", { tool })));
      if (disconnect) actions.push(disconnect);
    } else {
      actions.push(connectButton(props.connectLabel ?? t("connect", { tool })));
    }
    if (s.stale) {
      lines.push(
        <Notice key="stale" tone="danger">
          {t("stale", { tool, reason: sentence(shown.text(s.failed ?? "")) })}
        </Notice>,
      );
      actions = [tryAgain];
    } else if (st.state === "not-configured" || st.state === "needs-update") {
      for (const h of held) {
        lines.push(
          <p key={h} class="tool-held">
            {h}
          </p>,
        );
      }
    }
  }
  if (props.lines) lines.push(props.lines);
  if (s.confirming) lines.push(<p key="waiting">{t("waiting")}</p>);
  if (s.error) {
    lines.push(
      <Notice key="error" tone="danger">
        {shown.text(s.error)}
      </Notice>,
    );
  }
  if (s.kept && !s.working) lines.push(<p key="kept">{t("keyKept", { tool })}</p>);
  if (s.done && !s.working) {
    lines.push(
      <Notice key="done" tone="ok">
        {t(DONE[s.done], { tool })}
      </Notice>,
    );
  }
  return (
    <ToolHead
      tool={s.scan}
      name={tool}
      version={props.facts[0]}
      state={state}
      path={path}
      lines={lines.length > 0 ? lines : undefined}
      linesTone={s.left ? "warn" : undefined}
      actions={actions.length > 0 ? actions : undefined}
    />
  );
}

export function Section(props: {
  title: string;
  about?: ComponentChildren;
  aside?: ComponentChildren;
  children: ComponentChildren;
}) {
  return (
    <section class="tool-section" aria-label={props.title}>
      <header class="tool-section-head">
        <h2 class="tool-section-title">
          {props.title}
          {props.about && <Info label={props.title}>{props.about}</Info>}
        </h2>
        {props.aside && <div class="tool-section-aside">{props.aside}</div>}
      </header>
      {props.children}
    </section>
  );
}

export function LeftLine(props: { line: string; note: string }) {
  return (
    <p class="muted">
      {props.line} <Info label={t("leftAsIs")}>{props.note}</Info>
    </p>
  );
}

export function SaveButton(props: {
  s: ToolSetup;
  dirty: boolean;
  form: () => Record<string, unknown>;
  held?: string[];
}) {
  const { s } = props;
  if (s.settings?.state !== "configured" || !props.dirty) return null;
  const held = s.stale ? [] : [...s.blocked, ...(props.held ?? [])];
  return (
    <span class="tool-save">
      {held.map((h) => (
        <small key={h} class="tool-held">
          {h}
        </small>
      ))}
      <Button
        variant="primary"
        busy={s.working === "connect"}
        onClick={() => s.connect(props.form())}
        disabled={!s.writable || !s.core || held.length > 0}
      >
        {t("save")}
      </Button>
    </span>
  );
}

export function NumberInput(props: {
  id?: string;
  label: string;
  value: number | null;
  onInput: (v: number | null) => void;
  min?: number;
  max?: number;
  step?: number;
  disabled?: boolean;
  blank?: boolean;
}) {
  return (
    <input
      id={props.id}
      class="tool-number"
      type="number"
      aria-label={props.label}
      min={props.min}
      max={props.max}
      step={props.step ?? 1}
      disabled={props.disabled}
      value={props.value === null ? "" : String(props.value)}
      onInput={(e) => {
        const v = e.currentTarget.value.trim();
        props.onInput(v === "" && props.blank ? null : Number(v));
      }}
    />
  );
}

export const servedNames = (s: ToolSetup): Set<string> | undefined =>
  s.served.data?.models ? new Set(s.served.data.models.map((m) => m.id)) : undefined;

export const chatGroups = (s: ToolSetup): ModelGroup[] => chatModelGroups(s.served.data?.models);

export function ModelList(props: { id: string; s: ToolSetup; more?: readonly string[] }) {
  const names = [...chatGroups(props.s).flatMap((g) => g.models), ...(props.more ?? [])];
  return (
    <datalist id={props.id}>
      {[...new Set(names)].map((m) => (
        <option key={m} value={m} />
      ))}
    </datalist>
  );
}

const OTHER_MODEL = "\0other";

export function ModelInput(props: {
  id?: string;
  label: string;
  value: string;
  onInput: (v: string) => void;
  list?: string;
  served: Set<string> | undefined;
  choices?: readonly string[];
  groups?: readonly ModelGroup[];
  known?: readonly string[];
  empty?: string;
  placeholder?: string;
}) {
  const shown = useShown();
  const inputRef = useRef<HTMLInputElement>(null);
  const [custom, setCustom] = useState(false);
  const model = props.value.trim();
  const grouped = (props.groups ?? []).length > 1 ? props.groups : undefined;
  const base =
    props.choices ?? props.groups?.flatMap((g) => g.models) ?? (props.served ? [...props.served] : []);
  const known = props.known ?? [];
  const allChoices = [...new Set([...known, ...base])];
  const isChoice = model === "" ? props.empty !== undefined : allChoices.includes(model);
  const hasChoices = allChoices.length > 0;
  const showInput = !hasChoices || custom || !isChoice;

  useEffect(() => {
    if (custom) {
      inputRef.current?.focus();
      inputRef.current?.select?.();
    }
  }, [custom]);

  return (
    <span class="tool-model">
      {hasChoices && (
        <select
          id={showInput ? undefined : props.id}
          data-slot="select-trigger"
          class="mono"
          aria-label={showInput ? t("chooseModel", { label: props.label }) : props.label}
          value={showInput ? OTHER_MODEL : model}
          onChange={(e) => {
            const v = e.currentTarget.value;
            if (v === OTHER_MODEL) {
              setCustom(true);
            } else {
              setCustom(false);
              props.onInput(v);
            }
          }}
        >
          {props.empty !== undefined && <option value="">{props.empty}</option>}
          {grouped ? (
            <>
              {known.map((m) => (
                <option key={m} value={m}>
                  {shown.text(m)}
                </option>
              ))}
              {grouped.map((g) => (
                <optgroup key={g.extension} label={providerName(g.extension)}>
                  {g.models
                    .filter((m) => !known.includes(m))
                    .map((m) => (
                      <option key={m} value={m}>
                        {shown.text(m)}
                      </option>
                    ))}
                </optgroup>
              ))}
            </>
          ) : (
            allChoices.map((m) => (
              <option key={m} value={m}>
                {shown.text(m)}
              </option>
            ))
          )}
          <option value={OTHER_MODEL}>{t("otherModel")}</option>
        </select>
      )}
      {showInput && (
        <input
          ref={inputRef}
          id={props.id}
          data-slot="input"
          type="text"
          class="mono"
          aria-label={props.label}
          autocomplete="off"
          spellcheck={false}
          placeholder={props.placeholder}
          value={props.value}
          onInput={(e) => props.onInput(e.currentTarget.value)}
        />
      )}
      {!props.known?.includes(model) && <Unserved model={model} served={props.served} />}
    </span>
  );
}

export function DefaultModel(props: {
  s: ToolSetup;
  name: string;
  note: string;
  value: string;
  onInput: (v: string) => void;
  valid: boolean;
}) {
  const { s } = props;
  const shown = useShown();
  return (
    <SettingRow name={props.name} description={props.note}>
      <span class="tool-inline">
        <ModelInput
          label={props.name}
          value={props.value}
          onInput={props.onInput}
          groups={chatGroups(s)}
          served={props.valid ? servedNames(s) : undefined}
        />
        <Button busy={s.served.loading} disabled={s.served.loading} onClick={s.served.reload}>
          {t("refreshSuggestions")}
        </Button>
      </span>
      {s.served.error && (
        <small class="tool-unserved">
          {t("suggestionsFailed", { reason: sentence(shown.text(s.served.error)) })}
        </small>
      )}
    </SettingRow>
  );
}

export function Unserved(props: { model: string; served: Set<string> | undefined }) {
  const shown = useShown();
  const model = props.model.trim();
  if (!props.served || model === "" || props.served.has(model)) return null;
  const key = props.served.size > 0 ? "unserved" : "unservedNone";
  return <small class="tool-unserved">{t(key, { model: shown.text(model) })}</small>;
}

export function useStart(o: {
  s: ToolSetup;
  client: string;
  folder: boolean;
  recipe?: Record<string, unknown>;
}) {
  const { s } = o;
  const sel = s.env?.selection ?? null;
  const [cwd, setCwd] = useState("");
  const [override, setOverride] = useState("");
  const [terminal, setTerminal] = useState("automatic");
  const on = s.launcher === "on";
  const state = useLoad("launcher", () =>
    nativeReply<{ history: Record<string, string[]> }>("launcher_state"),
  );
  const terminals = useLoad("terminals", () =>
    nativeReply<{ terminals: { id: string; label: string }[] }>("launcher_terminals"),
  );
  useDeviceChanged(terminals.reload);
  const action = useAction(state.reload);
  const recent = state.data?.history[historyKey(o.client, sel)] ?? [];
  const shownTerminal = keptTerminal(terminal, terminals.data?.terminals);
  const distro = sel?.wsl.distro;
  const go = (recipe: Record<string, unknown>, launch: Record<string, unknown>) =>
    action.run(async () => {
      const r = await s.call<Record<string, unknown>>("recipe", recipe);
      if (!r.body) return r;
      return nativeReply("launcher_launch", {
        launch: { ...r.body, ...launch },
        ...(s.env ? { environment: sel } : {}),
      });
    });
  const program = override.trim() ? { override: override.trim() } : {};
  const start = () =>
    go(
      o.recipe ?? {},
      o.folder ? { cwd: cwd.trim(), ...(sel ? {} : { terminal: shownTerminal }), ...program } : program,
    );
  const ready =
    on &&
    !action.busy &&
    !s.env?.pending &&
    plainPath(override, distro) &&
    (!o.folder || (cwd.trim() !== "" && plainPath(cwd, distro)));
  return {
    on,
    cwd,
    setCwd,
    override,
    setOverride,
    terminal: shownTerminal,
    setTerminal,
    terminals,
    recent,
    folder: o.folder,
    distro,
    wsl: !!sel,
    go,
    start,
    ready,
    busy: action.busy,
    error: action.error,
  };
}

export type Start = ReturnType<typeof useStart>;

export function StartSection(props: {
  s: ToolSetup;
  start: Start;
  folderNote?: string;
  children?: ComponentChildren;
  extra?: ComponentChildren;
}) {
  const { s, start } = props;
  const shown = useShown();
  const tool = s.name;
  const ids = { folder: useId(), terminal: useId() };
  if (!start.on) {
    return (
      <Section title={t("startTitle")}>
        <div class="tool-say">
          <p>{t("needLauncher", { tool })}</p>
          <LinkButton href="#/device">{t("openAddons")}</LinkButton>
        </div>
      </Section>
    );
  }
  const waits = start.folder && folderWait(start.cwd) !== undefined;
  return (
    <Section title={t("startTitle")}>
      {start.folder && (
        <SettingRow name={t("folder")} description={props.folderNote}>
          <span class="tool-inline">
            <PathText
              id={ids.folder}
              label={t("folder")}
              value={start.cwd}
              onInput={start.setCwd}
              distro={start.distro}
              bare
            />
            {start.recent.length > 0 && (
              <select
                class="tool-recent"
                aria-label={t("recent")}
                value=""
                onChange={(e) => {
                  if (e.currentTarget.value) start.setCwd(e.currentTarget.value);
                }}
              >
                <option value="">{t("recentPick")}</option>
                {start.recent.map((r) => (
                  <option key={r} value={r}>
                    {shown.path(r)}
                  </option>
                ))}
              </select>
            )}
          </span>
        </SettingRow>
      )}
      {start.folder && (
        <SettingRow name={t("terminal")}>
          {start.wsl ? (
            <span>{t("windowsConsole")}</span>
          ) : (
            start.terminals.data && (
              <select
                id={ids.terminal}
                aria-label={t("terminal")}
                value={start.terminal}
                onChange={(e) => start.setTerminal(e.currentTarget.value)}
              >
                {start.terminals.data.terminals.map((x) => (
                  <option key={x.id} value={x.id}>
                    {x.label}
                  </option>
                ))}
              </select>
            )
          )}
        </SettingRow>
      )}
      <div class="tool-say">
        <Button busy={start.busy} onClick={start.start} disabled={!start.ready}>
          {t("start", { tool })}
        </Button>
        {waits && <p class="muted">{t("needFolder")}</p>}
      </div>
      {props.children}
      {!start.wsl && start.terminals.error && (
        <Notice tone="warn">{shown.text(launcherProblem(start.terminals.error))}</Notice>
      )}
      {start.error && !cancelled(start.error) && (
        <Notice tone="danger">{shown.text(launcherProblem(start.error))}</Notice>
      )}
      {props.extra}
    </Section>
  );
}

function BreakAtSlashes(props: { path: string }) {
  const parts = props.path.split(/(?<=[\\/])/);
  return (
    <>
      {parts.map((p, i) => (
        <span key={`${i}:${p}`}>
          {p}
          {i < parts.length - 1 && <wbr />}
        </span>
      ))}
    </>
  );
}

export interface FileOption<V extends string> {
  value: V;
  label: string;
  note?: string;
}

export function FileChoice<V extends string>(props: {
  s: ToolSetup;
  value: V;
  options: FileOption<V>[];
  onChange: (v: V) => void;
  children?: ComponentChildren;
}) {
  const { s } = props;
  const shown = useShown();
  return (
    <div class="tool-files">
      <Choices
        label={t("whichFile")}
        value={props.value}
        choices={props.options.map((o) => ({ ...o, note: o.note && shown.path(o.note) }))}
        onChange={props.onChange}
        disabled={s.locked}
      />
      {props.children}
      <div>
        <Button onClick={s.load} disabled={s.busy || !s.canRead}>
          {t("readFile")}
        </Button>
      </div>
    </div>
  );
}

export const fileDefault = () => t("fileDefault");

export function FileKeyBackups(props: {
  s: ToolSetup;
  start?: Start;
  program?: string;
  files: ComponentChildren;
}) {
  const { s, start } = props;
  const shown = useShown();
  const tool = s.name;
  const refused = s.settings?.state === "refused";
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (refused) setOpen(true);
  }, [refused]);
  const ids = { program: useId() };
  const key = s.key;
  const masked = (k: Secret) => (k.client_key?.masked ? ` · ${shown.text(k.client_key.masked)}` : "");
  return (
    <details class="tool-more" open={open} onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>{t("more")}</summary>
      {props.files}
      {start && (
        <SettingRow name={t("program")} description={t("programNote", { program: props.program ?? "" })}>
          <PathText
            id={ids.program}
            label={t("program")}
            value={start.override}
            onInput={start.setOverride}
            distro={start.distro}
            placeholder={props.program}
            bare
          />
        </SettingRow>
      )}
      <SettingRow name={t("key")} description={t("keyNote", { tool })}>
        <span class="tool-key">
          <span class="tool-key-is">
            {key
              ? `${keyMadeFor(key, tool) ? t("keyMade", { tool }) : t("keyEntered")}${masked(key)}`
              : s.secrets.phase === "loading"
                ? ""
                : t("keyNone")}
          </span>
          {(s.keys.length > 1 || (s.keys.length === 1 && !key)) && (
            <Choices
              label={t("keyPick")}
              value={key?.id}
              choices={s.keys.map((k) => ({
                value: k.id,
                label: shown.text(k.label),
                note: k.client_key?.masked ? shown.text(k.client_key.masked) : undefined,
              }))}
              onChange={s.setChosen}
            />
          )}
          <Button busy={s.working === "key"} onClick={s.enterKey} disabled={!!s.working || !s.core}>
            {t("useExisting")}
          </Button>
        </span>
        {s.secrets.error && <Notice tone="danger">{shown.text(s.secrets.error)}</Notice>}
      </SettingRow>
      {s.preview && s.settings && !refused && (
        <SettingRow name={t("changes")}>
          <dl class="tool-facts">
            <dt>{t("writesTo")}</dt>
            <dd class="mono">
              {s.preview.targets.map((x) => (
                <span key={x.target}>
                  <BreakAtSlashes path={shown.path(x.target)} />
                </span>
              ))}
            </dd>
            <dt>{t("addressNow")}</dt>
            <dd class="mono">{s.settings.base_url ? shown.text(s.settings.base_url) : t("nothing")}</dd>
            <dt>{t("addressAfter")}</dt>
            <dd class="mono">{s.core ? shown.text(s.core) : t("nothing")}</dd>
            <dt>{t("keyInFile")}</dt>
            <dd>{s.settings.key_set ? t("yes") : t("no")}</dd>
          </dl>
        </SettingRow>
      )}
      <SettingRow name={t("restoreBackup")} description={t("restoreNote")}>
        <Button busy={s.working === "restore"} onClick={s.restore} disabled={!s.writable}>
          {t("restoreBackup")}
        </Button>
      </SettingRow>
      {s.preview && (
        <div class="tool-backups">
          <h3>{t("backups")}</h3>
          <Backups
            pkg={s.pkg}
            pins={async () => s.preview?.targets}
            disabled={!s.writable}
            onBusy={s.setOutside}
            onChange={s.load}
            environment={s.env?.selection}
          />
        </div>
      )}
    </details>
  );
}

export function Text(props: {
  label: string;
  hint?: string;
  value: string;
  onInput: (v: string) => void;
  list?: string;
  area?: boolean;
  disabled?: boolean;
}) {
  const id = useId();
  const input = (e: { currentTarget: { value: string } }) => props.onInput(e.currentTarget.value);
  return (
    <label class="field" data-part="field" for={id}>
      <span class="label">
        {props.label}
        {props.hint && <Info label={props.label}>{props.hint}</Info>}
      </span>
      {props.area ? (
        <textarea
          id={id}
          rows={4}
          spellcheck={false}
          value={props.value}
          onInput={input}
          disabled={props.disabled}
        />
      ) : (
        <input
          id={id}
          type="text"
          autocomplete="off"
          spellcheck={false}
          list={props.list}
          value={props.value}
          onInput={input}
          disabled={props.disabled}
        />
      )}
    </label>
  );
}

export function usePreview<P>(key: string) {
  const [held, setHeld] = useState<{ key: string; preview: P }>();
  const latest = useRef(key);
  latest.current = key;
  useEffect(() => setHeld((h) => (h && h.key !== key ? undefined : h)), [key]);
  const isCurrent = (readKey: string) => readKey === latest.current;
  const hold = (readKey: string, preview: P) => setHeld({ key: readKey, preview });
  const readFor = async (readKey: string, call: () => Promise<Reply<P>>): Promise<Reply<P>> => {
    const r = await call();
    if (!isCurrent(readKey)) return { status: 200 };
    if (r.body) hold(readKey, r.body);
    return r;
  };
  return { preview: held?.key === key ? held.preview : undefined, hold, readFor, isCurrent };
}
