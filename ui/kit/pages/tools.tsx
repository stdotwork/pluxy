import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import {
  type Account,
  type ClientConnection,
  type ClientKey,
  problem,
  type Setup,
  type SetupClient,
} from "../api";
import { Button, LinkButton, Select, type SelectOption, StateChip } from "../base";
import { Slot } from "../extensions/slot";
import type { Reply, Tagged } from "../host";
import { Icon } from "../icons";
import {
  baseUrlFor,
  Phases,
  ProviderMark,
  providerName,
  RefreshButton,
  StaleNotice,
  StatePane,
  toolState,
  tryAgainWord,
  useShownAfter,
} from "../parts";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { stateText, stateTone } from "../states";
import { rich, strings } from "../strings";
import {
  BUSY_SHOWS_AFTER_MS,
  type Loaded,
  Notice,
  PageHead,
  Time,
  useAction,
  useCopy,
  useCoreEvents,
  useKit,
  useLoad,
  usePoll,
} from "../ui";
import {
  AgentToolsAbout,
  AgentToolsLine,
  agentToolsProblemText,
  choiceFor,
  showsAgentTools,
  useAgentToolsChoice,
} from "./agentTools";
import { OutsideTools } from "./outsideTools";
import { sendOnVersion } from "./settingsWrite.rules";
import { onThisMachine } from "./setup.helpers";
import {
  groupTools,
  hasPasteText,
  isUnchecked,
  listsAppTools,
  MODEL_PLACEHOLDER,
  requestsByKey,
  type ToolGroups,
  toolKeyName,
  toolMarkKind,
  toolsAddress,
  withKey,
} from "./tools.helpers";

const t = strings("tools", {
  fromExtensions: "From extensions",
  title: "Tools",
  codingTools: "Coding tools",
  otherTools: "Not found ({count})",
  looking: "Looking for coding tools…",
  older:
    "This pluxy cannot look for coding tools. For the address and a key to put in your tool's settings, open {link}.",
  scopeHere: "This computer",
  scopeThere: "The computer pluxy runs on",
  scopeHereSub: "Connect changes the settings files of the tools on this computer.",
  statInstalled: "installed",
  statConnected: "connected",
  statChecked: "checked",
  baseUrl: "Base URL",
  openaiNote: "OpenAI-compatible",
  key: "Key",
  keyFor: "Key · {name}",
  copyThing: "Copy {thing}",
  elsewhere: "Detected on the computer pluxy runs on.",
  none: "No coding tools found. After you install one, press Refresh.",
  appTools: "Claude Desktop, Grok Build and Hermes Agent are set up from the desktop app.",
  localPages: "Set up a tool on this computer:",
  noAccount: "pluxy has no accounts yet, so a coding tool you set up here will get errors.",
  addAccount: "Add an account",
  setUp: "Set up",
  connect: "Connect",
  connectAgain: "Connect again",
  disconnect: "Disconnect",
  connected: "Connected. Start {tool} again so it reads the new settings.",
  replaced: "Its {what} model was {from}, which pluxy does not serve, so it is now {to}.",
  testIt: "Test it",
  disconnectedRestored: "Disconnected. {path} is back as it was.",
  disconnectedMerged: "Disconnected. pluxy took its settings out of {path} and kept the changes made since.",
  disconnectedRemoved: "Disconnected. pluxy removed {path}, which it had made.",
  disconnected: "Disconnected.",
  connectFailed: "Could not connect {tool}. {reason}",
  disconnectFailed: "Could not disconnect {tool}. {reason}",
  fromApp: "In the desktop app",
  needsAddOn: "Needs its add-on",
  anotherTool: "Another tool",
  anotherToolStatus: "Any program that speaks the OpenAI, Claude or Gemini API",

  stepsLoading: "Loading the steps…",
  stepsLabel: "Steps to set up {tool}",
  step1: "Make a key for {tool}.",
  makeKey: "Make key",
  step1Done: "Done. The key is in the text below.",
  step1Again: "pluxy already has a key named {name}. Use it in the text below, or make a new one.",
  useKey: "Use {name}",
  useFailed: "Could not read the key. {reason}",
  makeAnother: "Make another key",
  step2: "Put this in {path}:",
  keepFile: "If the file already has settings, add these lines to them instead of replacing the file.",
  makeFirst: "Make the key first, or replace {placeholder} with a key you have.",
  model: "Replace {placeholder} with a model your accounts serve:",
  models: "Models your tools can ask for",
  modelLabel: "Model {tool} starts with",
  modelWhy:
    "{tool} asks for a model of its own unless it is told which one, and your accounts may not serve that one. Pick a model your accounts serve.",
  noModels: "pluxy serves no models yet, so the text below has {placeholder} where a model goes.",
  step3: "Start {tool} again so it reads the new settings.",
  copy: "Copy",
  copied: "Copied",
  copyFailed: "Could not copy. Select the text and copy it yourself.",

  keys: "Keys",
  keysCount: "Keys ({count})",
  keysHint: "Every tool sends one of these keys with its requests.",
  newKey: "New key",
  name: "Name",
  namePlaceholder: "e.g. Script on my laptop",
  cancel: "Cancel",
  makeFailed: "Could not make the key. {reason}",
  fresh: "Copy this key into your tool's settings.",
  close: "Close",
  loadingKeys: "Loading keys…",
  keysFailed: "Could not read the keys.",
  noKeys: "No keys. Until there is one, any program that reaches pluxy can use it.",
  requests: { one: "{count} request this week", other: "{count} requests this week" },
  unused: "Not used this week",
  fromHome: "From your home",
  keyActions: "Actions for {name}",
  rename: "Rename",
  show: "Show key",
  showFailed: "Could not show the key. {reason}",
  save: "Save",
  delete: "Delete",
  confirmDelete: "Yes, delete",
  askNamed: "{name} stops working until it gets a new key.",
  askUnnamed: "Any tool using this key stops working.",
  lastKey: "Add another key before deleting this one.",
  deleteFailed: "Could not delete the key. {reason}",
  noRename: "This pluxy cannot rename keys.",
  renameFailed: "Could not rename the key. {reason}",
  keyChanged:
    "This key was changed somewhere else since the list was read, so nothing was done. The list now shows it as it is.",
  once: "To see a key again, open its … menu and choose Show key.",
});

export interface ToolsOptions {
  toolAction?: (client: SetupClient, primary?: boolean) => ComponentChildren;
  toolConnectable?: (client: SetupClient) => boolean;
  extraTools?: SetupClient[];
  keyOwners?: () => Promise<Map<string, string>>;
  isRemote?: boolean;
  localPages?: { name: string; page: string }[];
  onRefresh?: () => void;
  notes?: ToolNotes;
}

export type ToolNotes = (clients: SetupClient[]) => { above?: ComponentChildren; below?: ComponentChildren };

export function ToolMark(props: { id: string; name?: string; size?: "medium" | "large" }) {
  const mark = toolMarkKind(props.id, props.name);
  const size = props.size ?? "medium";
  if (mark.kind === "provider") {
    return (
      <span class="tool-mark-tile" data-tool-mark={props.id} data-size={size} aria-hidden="true">
        <ProviderMark extension={mark.extension} size="medium" />
      </span>
    );
  }
  if (mark.kind === "opencode") {
    return (
      <span class="tool-mark-tile" data-tool-mark="opencode" data-size={size} aria-hidden="true">
        <svg viewBox="0 0 24 24" focusable="false" aria-hidden="true">
          <rect
            x="5"
            y="4"
            width="14"
            height="16"
            rx="2.5"
            fill="none"
            stroke="currentColor"
            stroke-width="3"
          />
          <rect x="9.5" y="9" width="5" height="6" rx="0.75" fill="currentColor" opacity="0.28" />
        </svg>
      </span>
    );
  }
  if (mark.kind === "pi") {
    return (
      <span class="tool-mark-tile" data-tool-mark={props.id} data-size={size} aria-hidden="true">
        <svg viewBox="0 0 24 24" focusable="false" aria-hidden="true">
          <path
            d="M5 7h14M9.5 7v10.5M14.5 7v8.5c0 1.2.8 2 2 2"
            fill="none"
            stroke="currentColor"
            stroke-width="2.4"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
      </span>
    );
  }
  return (
    <span
      class="tool-mark-tile tool-mark-initial"
      data-tool-mark={props.id}
      data-size={size}
      data-series={mark.series}
      aria-hidden="true"
    >
      {mark.letter}
    </span>
  );
}

function EllipsisIcon() {
  return (
    <svg viewBox="0 0 16 16" width={15} height={15} fill="currentColor" aria-hidden="true" focusable="false">
      <circle cx="3.25" cy="8" r="1.25" />
      <circle cx="8" cy="8" r="1.25" />
      <circle cx="12.75" cy="8" r="1.25" />
    </svg>
  );
}

export interface MadeKey {
  id: string;
  value: string;
  label?: string;
  tool?: string;
}

export interface MadeKeys {
  list: MadeKey[];
  add(key: MadeKey): void;
  close(id: string): void;
}

export function useMadeKeys(): MadeKeys {
  const [list, setList] = useState<MadeKey[]>([]);
  return {
    list,
    add: (key) => setList((keys) => [...keys.filter((k) => k.id !== key.id), key]),
    close: (id) => setList((keys) => keys.filter((k) => k.id !== id)),
  };
}

export interface ToolsState {
  setup: Loaded<Setup>;
  older: boolean;
  scanError?: string;
  scanBusy: boolean;
  accounts: Loaded<{ accounts: Account[] }>;
  scan(): Promise<void>;
  rescan(): Promise<Setup | undefined>;
}

export function useToolsState(opts: { lookAgain?: boolean } = {}): ToolsState {
  const { api, unauthorized } = useKit();
  const status = useRef(0);
  const setup = useLoad(async () => {
    const reply = await api.setup();
    status.current = reply.status;
    return reply;
  });
  const accounts = useLoad(api.accounts);
  const [scanError, setScanError] = useState<string>();
  const [scanBusy, setScanBusy] = useState(false);
  const scanning = useRef(false);
  const start = async (): Promise<boolean> => {
    if (scanning.current) return false;
    scanning.current = true;
    setScanBusy(true);
    setScanError(undefined);
    const reply = await api.scanSetup();
    scanning.current = false;
    setScanBusy(false);
    if (reply.status === 401) {
      unauthorized();
      return false;
    }
    const why = problem(reply);
    setScanError(why);
    setup.reload();
    return why === undefined;
  };
  const scan = async () => {
    await start();
  };
  const waiting = useRef<((found: Setup | undefined) => void)[]>([]);
  const rescan = async (): Promise<Setup | undefined> => {
    if (!(await start())) return undefined;
    return new Promise((resolve) => waiting.current.push(resolve));
  };
  const asked = useRef(false);
  const data = setup.data;
  const running = data?.scanning === true;
  useEffect(() => {
    if (!data || asked.current) return;
    if (data.scanning || (data.scanned_at && !opts.lookAgain)) {
      asked.current = data.scanning === true;
      return;
    }
    asked.current = true;
    void scan();
  }, [data]);
  usePoll(() => !setup.loading && setup.reload(), 1000, running);
  useCoreEvents(["config.changed", "core.started", "client.changed"], () => setup.reload());
  useEffect(() => {
    const again = () => {
      if (document.visibilityState === "visible") setup.reload();
    };
    window.addEventListener("focus", again);
    document.addEventListener("visibilitychange", again);
    return () => {
      window.removeEventListener("focus", again);
      document.removeEventListener("visibilitychange", again);
    };
  }, [setup.reload]);
  useEffect(() => {
    if (waiting.current.length === 0 || setup.loading) return;
    if (setup.phase !== "failed" && (!data || data.scanning)) return;
    const done = waiting.current;
    waiting.current = [];
    for (const resolve of done) resolve(setup.phase === "failed" ? undefined : data);
  }, [data, setup.loading]);
  return {
    setup,
    older: setup.phase === "failed" && status.current === 404,
    scanError,
    scanBusy,
    accounts,
    scan,
    rescan,
  };
}

function useSeenAt(data: unknown): number {
  const seen = useRef({ data, at: Date.now() });
  if (seen.current.data !== data) seen.current = { data, at: Date.now() };
  return seen.current.at;
}

function CopyButton(props: { value: string }) {
  const { state, copy } = useCopy(props.value);
  return (
    <>
      <Button size="small" onClick={copy}>
        {state === "copied" ? t("copied") : t("copy")}
      </Button>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </>
  );
}

function ToolsSkeleton() {
  const shown = useShownAfter(BUSY_SHOWS_AFTER_MS);
  if (!shown) return null;
  return (
    <div class="tools-skeleton" aria-hidden="true">
      {[0, 1, 2, 3].map((i) => (
        <div key={i} class="tools-skeleton-row">
          <i class="tools-skeleton-mark" />
          <div class="tools-skeleton-lines">
            <i class="tools-skeleton-title" />
            <i class="tools-skeleton-sub" />
          </div>
          <i class="tools-skeleton-btn" />
        </div>
      ))}
    </div>
  );
}

export function modelOptions(
  models: readonly string[],
  groups: readonly { extension: string; models: readonly string[] }[] = [],
  selected = "",
): SelectOption<string>[] {
  const listed =
    groups.length > 1
      ? groups.flatMap((g) => g.models.map((m) => ({ value: m, label: m, hint: providerName(g.extension) })))
      : models.map((m) => ({ value: m, label: m }));
  const known = !selected || listed.some((o) => o.value === selected);
  return known ? listed : [{ value: selected, label: selected }, ...listed];
}

export function Steps(props: {
  client: SetupClient;
  made: MadeKeys;
  model?: string;
  onModel: (model: string) => void;
  onKeysChanged?: () => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const tool = props.client.name;
  const modelId = useId();
  const model = props.model;
  const paste = useLoad(() => api.clientPaste(props.client.id, undefined, model));
  const askedFor = useRef(model);
  useEffect(() => {
    if (askedFor.current === model) return;
    askedFor.current = model;
    paste.reload();
  }, [model, paste.reload]);
  const keys = useLoad(api.clientKeys);
  const ownKeys = (keys.data?.keys ?? []).filter((k) => k.source !== "home");
  const earlier = ownKeys.filter((k) => k.label?.trim() === tool).length;
  const key = props.made.list.find((k) => k.tool === props.client.id);
  const [error, setError] = useState<string>();
  const done = useRef<HTMLParagraphElement>(null);
  const justMade = useRef(false);
  useEffect(() => {
    if (key && justMade.current) done.current?.focus();
  }, [key?.id]);
  const reuse = async () => {
    const existing = ownKeys.find((k) => k.label?.trim() === tool);
    if (!existing) return;
    setError(undefined);
    const reply = await api.revealClientKey(existing.id);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) return setError(t("useFailed", { reason: why }));
    if (!reply.body) return;
    justMade.current = true;
    props.made.add({
      id: reply.body.key.id,
      value: reply.body.value,
      label: reply.body.key.label ?? tool,
      tool: props.client.id,
    });
  };
  const make = async () => {
    setError(undefined);
    const reply = await api.addClientKey(tool);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) return setError(t("makeFailed", { reason: why }));
    if (!reply.body) return;
    justMade.current = true;
    props.made.add({
      id: reply.body.key.id,
      value: reply.body.value,
      label: reply.body.key.label ?? tool,
      tool: props.client.id,
    });
    props.onKeysChanged?.();
    keys.reload();
  };
  if (paste.phase === "loading") return <Notice tone="muted">{t("stepsLoading")}</Notice>;
  const data = paste.data;
  if (!data) {
    return (
      <div class="tool-steps-failed">
        <Notice tone="danger">{p.text(paste.error ?? "")}</Notice>
        <Button size="small" onClick={paste.reload}>
          {tryAgainWord()}
        </Button>
      </div>
    );
  }
  const placeholder = <span class="mono">{data.key}</span>;
  return (
    <ol class="tool-steps" data-part="tool-steps" aria-label={t("stepsLabel", { tool })}>
      <li>
        <span class="tool-step-num" aria-hidden="true">
          1
        </span>
        <div class="tool-step-body">
          {key ? (
            <p ref={done} tabIndex={-1} class="tool-step-done">
              <Icon name="check" size={14} />
              <span>{t("step1Done")}</span>
            </p>
          ) : (
            <>
              <p>{t("step1", { tool })}</p>
              {earlier > 0 && <p class="muted">{t("step1Again", { name: tool })}</p>}
              {error && <Notice tone="danger">{error}</Notice>}
              <div class="actions">
                {earlier > 0 && (
                  <Button size="small" onClick={reuse}>
                    {t("useKey", { name: tool })}
                  </Button>
                )}
                <Button size="small" onClick={make}>
                  {earlier > 0 ? t("makeAnother") : t("makeKey")}
                </Button>
              </div>
            </>
          )}
        </div>
      </li>
      <li>
        <span class="tool-step-num" aria-hidden="true">
          2
        </span>
        <div class="tool-step-body">
          {(data.models?.length ?? 0) > 0 ? (
            <div class="field tool-model" data-part="field">
              <span class="label" aria-hidden="true">
                {t("modelLabel", { tool })}
              </span>
              <Select
                label={t("modelLabel", { tool })}
                describedBy={`${modelId}-why`}
                value={data.model ?? ""}
                options={modelOptions(data.models ?? [], data.model_groups, data.model)}
                onChange={props.onModel}
              />
              <span class="muted" id={`${modelId}-why`}>
                {t("modelWhy", { tool })}
              </span>
            </div>
          ) : (
            data.models && (
              <p class="muted">
                {rich(t("noModels"), { placeholder: <span class="mono">{MODEL_PLACEHOLDER}</span> })}
              </p>
            )
          )}
          {data.files.map((file) => {
            const text = withKey(file.content, data.key, key?.value);
            return (
              <div key={file.path} class="tool-file">
                <div class="tool-file-head">
                  <span>{rich(t("step2"), { path: <span class="mono">{file.path}</span> })}</span>
                  <CopyButton value={text} />
                </div>
                {/* biome-ignore lint/a11y/noNoninteractiveTabindex: a long line scrolls sideways, and keys must reach it */}
                <pre class="tool-text" tabIndex={0}>
                  {text}
                </pre>
              </div>
            );
          })}
          <p class="muted">{t("keepFile")}</p>
          {!key && <p class="muted">{rich(t("makeFirst"), { placeholder })}</p>}
          {data.files.some((file) => file.content.includes(MODEL_PLACEHOLDER)) && (
            <p class="muted">
              {rich(t("model"), {
                placeholder: <span class="mono">{MODEL_PLACEHOLDER}</span>,
              })}{" "}
              <a href="#/settings/models">{t("models")}</a>
            </p>
          )}
          {data.note && <p class="muted">{p.text(data.note)}</p>}
        </div>
      </li>
      <li>
        <span class="tool-step-num" aria-hidden="true">
          3
        </span>
        <div class="tool-step-body">
          <p>{t("step3", { tool })}</p>
        </div>
      </li>
    </ol>
  );
}

export const toolHref = (id: string) => `#/tools/${encodeURIComponent(id)}`;

export function ToolRowItem(props: {
  client: SetupClient;
  unchecked?: boolean;
  action?: ComponentChildren;
  children?: ComponentChildren;
  extra?: ComponentChildren;
  extraInline?: boolean;
  link?: boolean;
}) {
  const statusId = useId();
  const c = props.client;
  const state = toolState(c, props.unchecked);
  const content = (
    <>
      <ToolMark id={c.id} name={c.name} />
      <div class="tools-row-main">
        <div class="tools-row-top">
          <span class="tool-name">{c.name}</span>
          {c.version && <span class="tool-version num">{c.version}</span>}
        </div>
        <div id={statusId} class="tools-row-status" data-state={state}>
          <span class="tools-status-dot" data-tone={stateTone(state, "tool")} aria-hidden="true" />
          <span>{stateText(state, "tool")}</span>
        </div>
      </div>
    </>
  );
  const inline = props.extraInline === true;
  return (
    <div
      class="tool-row"
      data-part="tool-row"
      data-state={state}
      data-open={props.children ? "" : undefined}
      data-extra={props.extra ? (inline ? "inline" : "below") : undefined}
    >
      <div class="tools-row-line">
        {props.link !== false ? (
          <a class="tools-row-link" href={toolHref(c.id)} aria-label={c.name} aria-describedby={statusId}>
            {content}
          </a>
        ) : (
          <div class="tools-row-link" data-static="">
            {content}
          </div>
        )}
        {props.extra && inline && <span class="tools-row-extra">{props.extra}</span>}
        <span class="tool-action">{props.action}</span>
      </div>
      {props.extra && !inline && <div class="tools-row-extra">{props.extra}</div>}
      {props.children && <div class="tool-more">{props.children}</div>}
    </div>
  );
}

export interface RowNote {
  tone: "ok" | "warn" | "danger";
  text: string;
  reason?: string;
  verb?: "connect" | "disconnect";
}

function connectedText(tool: string, reply?: ClientConnection): string {
  const replaced = (reply?.replaced ?? []).map((c) =>
    t("replaced", { what: c.what, from: c.from, to: c.to }),
  );
  return [t("connected", { tool }), ...replaced].join(" ");
}

function disconnectedText(reply: ClientConnection): string {
  const file = reply.files[0];
  const path = file?.path ?? reply.client.config;
  switch (file?.change) {
    case "restored":
      return t("disconnectedRestored", { path });
    case "merged":
      return t("disconnectedMerged", { path });
    case "removed":
      return t("disconnectedRemoved", { path });
  }
  return t("disconnected");
}

export function ConnectButtons(props: {
  client: SetupClient;
  model?: string;
  agentTools?: boolean;
  changed?: boolean;
  primary?: boolean;
  single?: boolean;
  dangerDisconnect?: boolean;
  onDone: (note: RowNote) => void;
  onChanged: () => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const tool = props.client.name;
  const byPluxy = props.client.connected_by_pluxy === true;
  const verb = useRef<"connect" | "disconnect">("connect");
  const reply = useRef<ClientConnection | undefined>(undefined);
  const [running, setRunning] = useState<"connect" | "disconnect">();
  const action = useAction(() => {
    const r = reply.current;
    const toolsProblem = verb.current === "connect" ? r?.agent_tools_problem : undefined;
    props.onDone({
      tone: toolsProblem ? "warn" : "ok",
      text:
        verb.current === "connect" || !r
          ? [
              connectedText(tool, r),
              ...(toolsProblem ? [agentToolsProblemText(p.text(toolsProblem))] : []),
            ].join(" ")
          : disconnectedText(r),
      verb: verb.current,
    });
    props.onChanged();
  });
  useEffect(() => {
    if (!action.error) return;
    const reason = p.text(action.error);
    props.onDone({
      tone: "danger",
      text:
        verb.current === "connect"
          ? t("connectFailed", { tool, reason })
          : t("disconnectFailed", { tool, reason }),
      reason,
      verb: verb.current,
    });
    props.onChanged();
  }, [action.error]);
  const run = (which: "connect" | "disconnect") => {
    verb.current = which;
    setRunning(which);
    return action.run(async () => {
      const r =
        which === "connect"
          ? await api.connectClient(props.client.id, {
              label: tool,
              model: props.model,
              agentTools: props.agentTools,
            })
          : await api.disconnectClient(props.client.id);
      reply.current = r.body;
      return r;
    });
  };
  const busy = (which: "connect" | "disconnect") => action.busy && running === which;
  const showConnect = !byPluxy || props.client.state !== "configured" || props.changed === true;
  const showDisconnect = byPluxy && (!props.single || !showConnect);
  const connectLabel =
    byPluxy || (props.single && props.client.state === "needs-update") ? t("connectAgain") : t("connect");
  return (
    <>
      {showConnect && (
        <Button
          size="small"
          variant={props.primary ? "primary" : undefined}
          busy={busy("connect")}
          onClick={() => run("connect")}
        >
          {connectLabel}
        </Button>
      )}
      {showDisconnect && (
        <Button
          size="small"
          variant={props.dangerDisconnect ? "danger" : undefined}
          busy={busy("disconnect")}
          onClick={() => run("disconnect")}
        >
          {t("disconnect")}
        </Button>
      )}
    </>
  );
}

export const ROW_NOTE_MS = 8_000;

export function useRowNote() {
  const [shown, setShown] = useState<{ id: string; note: RowNote }>();
  useEffect(() => {
    if (shown?.note.tone !== "ok") return;
    const timer = setTimeout(() => setShown((now) => (now === shown ? undefined : now)), ROW_NOTE_MS);
    return () => clearTimeout(timer);
  }, [shown]);
  return {
    noteOf: (id: string) => (shown?.id === id ? shown.note : undefined),
    setRowNote: (id: string, note?: RowNote) => setShown(note && { id, note }),
  };
}

export function NoteLine(props: { note: RowNote; testHref?: string }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => ref.current?.focus(), [props.note]);
  return (
    <div ref={ref} tabIndex={-1} class="tool-note" data-part="tool-note">
      <Notice tone={props.note.tone}>
        {props.note.text}
        {props.testHref && props.note.tone !== "danger" && props.note.verb === "connect" && (
          <>
            {" "}
            <a href={props.testHref}>{t("testIt")}</a>
          </>
        )}
      </Notice>
    </div>
  );
}

function isRowConnectable(
  client: SetupClient,
  toolAction?: ToolsOptions["toolAction"],
  toolConnectable?: ToolsOptions["toolConnectable"],
): boolean {
  const custom = toolAction?.(client);
  const hasCustom = custom !== undefined && custom !== null && custom !== false && custom !== "";
  if (hasCustom) return toolConnectable?.(client) ?? false;
  const byPluxy = client.connected_by_pluxy === true;
  const connect =
    byPluxy || (client.can_connect === true && client.installed && client.state !== "configured");
  return connect && (!byPluxy || client.state !== "configured");
}

function CopyField(props: { label: string; note?: string; value: string; masked?: boolean; mono?: boolean }) {
  const { state, copy } = useCopy(props.value);
  return (
    <div class="tools-field">
      <span class="tools-field-label">
        <span>{props.label}</span>
        {props.note && <span class="tools-field-note">{props.note}</span>}
      </span>
      <span class="tools-field-value">
        <code class="mono" title={props.value}>
          {props.value}
        </code>
        {!props.masked && (
          <button
            type="button"
            class="tools-field-copy"
            data-state={state}
            aria-label={t("copyThing", { thing: props.label })}
            title={state === "copied" ? t("copied") : t("copy")}
            onClick={() => void copy()}
          >
            <Icon name={state === "copied" ? "check" : "copy"} size={14} />
          </button>
        )}
      </span>
      {state === "failed" && <span class="tools-field-failed">{t("copyFailed")}</span>}
    </div>
  );
}

function AnotherToolCard(props: {
  address?: string;
  keys?: ClientKey[];
  owners?: ReadonlyMap<string, string>;
}) {
  const statusId = useId();
  const p = usePrivacy();
  const key = (props.keys ?? []).find((k) => k.source !== "home") ?? props.keys?.[0];
  const keyName = key ? toolKeyName(key, props.owners, p.id) : undefined;
  return (
    <section class="tools-another" data-part="tools-another" aria-label={t("anotherTool")}>
      <div class="tool-row" data-part="tool-row" data-tool="other">
        <div class="tools-row-line">
          <a
            class="tools-row-link tools-row-link-full"
            href="#/tools/other"
            aria-label={t("anotherTool")}
            aria-describedby={statusId}
          >
            <span class="tool-mark-tile tool-mark-other" aria-hidden="true">
              <Icon name="plus" size={16} />
            </span>
            <div class="tools-row-main">
              <div class="tools-row-top">
                <span class="tool-name">{t("anotherTool")}</span>
              </div>
              <div id={statusId} class="tools-row-status">
                <span>{t("anotherToolStatus")}</span>
              </div>
            </div>
            <span class="tools-another-go" aria-hidden="true">
              <Icon name="chevron" size={14} />
            </span>
          </a>
        </div>
      </div>
      {(props.address || key) && (
        <div class="tools-another-fields">
          {props.address && (
            <CopyField
              label={t("baseUrl")}
              note={t("openaiNote")}
              value={baseUrlFor(props.address, "openai")}
            />
          )}
          {key && keyName && (
            <CopyField
              label={keyName.named ? t("keyFor", { name: keyName.text }) : t("key")}
              value={key.masked}
              masked
            />
          )}
        </div>
      )}
    </section>
  );
}

function ToolsScope(props: { remote: boolean; installed: number; connected: number; checkedAt?: string }) {
  return (
    <section class="tools-scope" data-part="tools-scope" aria-labelledby="tools-scope-title">
      <span class="tools-scope-tile" aria-hidden="true">
        <Icon name={props.remote ? "server" : "computer"} size={18} />
      </span>
      <div class="tools-scope-text">
        <h2 id="tools-scope-title" class="tools-scope-title">
          {props.remote ? t("scopeThere") : t("scopeHere")}
        </h2>
        <p class="tools-scope-sub">{props.remote ? t("elsewhere") : t("scopeHereSub")}</p>
      </div>
      <p class="tools-stats" data-part="tools-stats">
        <span class="tools-stat">
          <span class="tools-stat-num num">{props.installed}</span> <span>{t("statInstalled")}</span>
        </span>
        <span class="tools-stat" data-tone={props.connected > 0 ? "ok" : undefined}>
          <span class="tools-stat-num num">{props.connected}</span> <span>{t("statConnected")}</span>
          {props.installed > 0 && props.installed <= 12 && (
            <span class="tools-pips" aria-hidden="true">
              {Array.from({ length: props.installed }, (_, i) => (
                <i key={i} data-on={i < props.connected ? "" : undefined} />
              ))}
            </span>
          )}
        </span>
        {props.checkedAt && (
          <span class="tools-stat tools-stat-when">
            <span>{t("statChecked")}</span> <Time value={props.checkedAt} />
          </span>
        )}
      </p>
    </section>
  );
}

export interface ToolListProps {
  toolAction?: ToolsOptions["toolAction"];
  toolConnectable?: ToolsOptions["toolConnectable"];
  extraTools?: SetupClient[];
  localPages?: ToolsOptions["localPages"];
  onRefresh?: () => void;
  notes?: ToolNotes;
  remote?: boolean;
  onAddAccount?: () => void;
}

export function ToolListView(
  props: ToolListProps & {
    state: ToolsState;
    onKeysChanged?: () => void;
    refresh?: () => unknown;
    primaryConnect?: boolean;
    address?: string;
    keys?: ClientKey[];
    owners?: ReadonlyMap<string, string>;
  },
) {
  const { host } = useKit();
  const { state } = props;
  const setup = state.setup;
  const { noteOf, setRowNote } = useRowNote();
  const remote = props.remote ?? !onThisMachine(host.address);
  const rows = {
    toolAction: props.toolAction,
    toolConnectable: props.toolConnectable,
    extraTools: props.extraTools,
    localPages: props.localPages,
    notes: props.notes,
    noteOf,
    setRowNote,
    onConnected: () => {
      setup.reload();
      props.onKeysChanged?.();
    },
    primaryConnect: props.primaryConnect !== false,
  };
  const noAccount = state.accounts.phase === "ready" && state.accounts.data?.accounts.length === 0;
  const account = (
    <Notice tone="warn">
      {t("noAccount")}{" "}
      {props.onAddAccount ? (
        <Button size="small" onClick={props.onAddAccount}>
          {t("addAccount")}
        </Button>
      ) : (
        <a href="#/add-account">{t("addAccount")}</a>
      )}
    </Notice>
  );
  const seen = useSeenAt(setup.data);
  const data = setup.data;
  const stale = Boolean(data?.scanned_at) && (setup.phase === "failed" || Boolean(state.scanError));
  const groups = data?.scanned_at ? groupTools(data.found.clients, props.extraTools) : undefined;
  const shown = groups ? [...groups.connected, ...groups.installed] : undefined;
  const scope =
    groups && shown ? (
      <ToolsScope
        remote={remote}
        installed={shown.length}
        connected={groups.connected.length}
        checkedAt={data?.scanned_at}
      />
    ) : null;

  const body = () => {
    if ((setup.phase === "failed" && !data) || (data && !data.scanned_at && state.scanError)) {
      return (
        <div class="tools-card-body">
          <Notice tone="muted">
            {rich(t("older"), { link: <a href="#/tools/other">{t("anotherTool")}</a> })}
          </Notice>
          {!state.older && (
            <div class="actions">
              <Button size="small" onClick={data ? state.scan : setup.reload}>
                {tryAgainWord()}
              </Button>
            </div>
          )}
          {props.extraTools && <ToolRows {...rows} groups={groupTools([], props.extraTools)} />}
        </div>
      );
    }
    if (!data?.scanned_at || !groups) {
      return (
        <div class="tools-card-body">
          <StatePane kind="loading" title={t("looking")} rows={0} />
          <ToolsSkeleton />
        </div>
      );
    }
    return (
      <>
        {setup.phase === "failed" && (
          <div class="tools-stale-wrap">
            <StaleNotice at={seen} error={setup.error} onRetry={setup.reload} />
          </div>
        )}
        {state.scanError && (
          <div class="tools-stale-wrap">
            <StaleNotice at={Date.parse(data.scanned_at)} error={state.scanError} onRetry={state.scan} />
          </div>
        )}
        <div class="tools-fade" data-stale={stale ? "" : undefined}>
          <ToolRows {...rows} groups={groups} appTools={!props.extraTools && !listsAppTools(groups)} />
        </div>
      </>
    );
  };
  return (
    <div class="tools-list-wrap">
      {scope}
      {noAccount && <div class="tools-account">{account}</div>}
      <section class="tools-coding" aria-labelledby="tools-coding">
        <header class="tools-section-head">
          <h2 id="tools-coding" class="tools-heading">
            {t("codingTools")}
          </h2>
          {props.refresh && <RefreshButton onClick={props.refresh} />}
        </header>
        <div class="tools-list">{body()}</div>
      </section>
      {groups && <AnotherToolCard address={props.address} keys={props.keys} owners={props.owners} />}
    </div>
  );
}

function ToolRows(props: {
  groups: ToolGroups;
  toolAction?: ToolsOptions["toolAction"];
  toolConnectable?: ToolsOptions["toolConnectable"];
  extraTools?: SetupClient[];
  localPages?: ToolsOptions["localPages"];
  notes?: ToolNotes;
  noteOf: (id: string) => RowNote | undefined;
  setRowNote: (id: string, note?: RowNote) => void;
  onConnected: () => void;
  appTools?: boolean;
  primaryConnect: boolean;
}) {
  const { groups } = props;
  const choice = useAgentToolsChoice();
  const aboutId = useId();
  const shown = [...groups.connected, ...groups.installed];
  const notes = props.notes?.([...shown, ...groups.other]);
  const firstConnectId = props.primaryConnect
    ? shown.find((c) => isRowConnectable(c, props.toolAction, props.toolConnectable))?.id
    : undefined;
  const rowParts = (client: SetupClient) => {
    const custom = props.toolAction?.(client, client.id === firstConnectId);
    const hasCustom = custom !== undefined && custom !== null && custom !== false && custom !== "";
    const byPluxy = !hasCustom && client.connected_by_pluxy === true;
    const connect =
      !hasCustom &&
      (byPluxy || (client.can_connect === true && client.installed && client.state !== "configured"));
    return { custom, hasCustom, connect, agent: client.installed && showsAgentTools(client, connect) };
  };
  const offersAgentTools = shown.some((c) => rowParts(c).agent);
  const row = (client: SetupClient) => {
    const { custom, hasCustom, connect, agent } = rowParts(client);
    const note = props.noteOf(client.id);
    const action = hasCustom ? (
      custom
    ) : connect ? (
      <ConnectButtons
        client={client}
        primary={client.id === firstConnectId}
        single
        agentTools={choiceFor(client, choice)}
        onDone={(n) => props.setRowNote(client.id, n)}
        onChanged={props.onConnected}
      />
    ) : !client.installed ? null : hasPasteText(client) ? (
      <LinkButton size="small" href={toolHref(client.id)}>
        {t("setUp")}
      </LinkButton>
    ) : (
      <span class="muted tools-action-note">{props.extraTools ? t("needsAddOn") : t("fromApp")}</span>
    );
    return (
      <ToolRowItem
        key={client.id}
        client={client}
        unchecked={isUnchecked(client) && client.installed}
        action={action}
        extraInline
        extra={
          agent && (
            <AgentToolsLine
              client={client}
              choice={connect ? choice : undefined}
              hint={false}
              describedBy={aboutId}
              onDone={(n) => props.setRowNote(client.id, n)}
              onChanged={props.onConnected}
            />
          )
        }
      >
        {note && <NoteLine note={note} testHref={toolHref(client.id)} />}
      </ToolRowItem>
    );
  };
  const foot =
    (props.localPages && props.localPages.length > 0) || props.appTools || notes?.below ? (
      <div class="tools-card-foot">
        {props.localPages && props.localPages.length > 0 ? (
          <p class="muted tools-more">
            {t("localPages")}{" "}
            {props.localPages.map((page, i) => (
              <span key={page.page}>
                {i > 0 && ", "}
                <a href={`#/${page.page}`}>{page.name}</a>
              </span>
            ))}
          </p>
        ) : (
          props.appTools && <p class="muted tools-more">{t("appTools")}</p>
        )}
        {notes?.below}
      </div>
    ) : null;
  return (
    <>
      {notes?.above && <div class="tools-card-note">{notes.above}</div>}
      {offersAgentTools && <AgentToolsAbout id={aboutId} />}
      {shown.length === 0 && <p class="tools-none">{t("none")}</p>}
      {shown.length > 0 && <div class="tool-rows">{shown.map(row)}</div>}
      {groups.other.length > 0 && (
        <details class="tools-other" open={shown.length === 0}>
          <summary>
            <span class="tools-other-mark" aria-hidden="true">
              <Icon name="chevron" size={14} />
            </span>
            <span class="tools-other-text">{t("otherTools", { count: groups.other.length })}</span>
            <span class="tools-other-marks" aria-hidden="true">
              {groups.other.slice(0, 6).map((c) => (
                <ToolMark key={c.id} id={c.id} name={c.name} />
              ))}
            </span>
          </summary>
          <div class="tool-rows">{groups.other.map(row)}</div>
        </details>
      )}
      {foot}
    </>
  );
}

export function FreshKey(props: { value: string; name?: string; onClose: () => void }) {
  const p = usePrivacy();
  const { state, copy } = useCopy(props.value);
  const notice = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const now = document.activeElement;
    if (!now || now === document.body) notice.current?.focus();
  }, []);
  return (
    <div class="tools-fresh" data-part="key-notice" ref={notice} tabIndex={-1}>
      <Notice tone="ok">
        <span class="tools-fresh-text">
          {props.name && <strong>{props.name}. </strong>}
          {t("fresh")}
        </span>
        <span class="tools-fresh-key">
          <code class="mono" data-part="key-value">
            {p.on ? p.id(props.value) : props.value}
          </code>
          <Button size="small" icon={state === "copied" ? "check" : "copy"} onClick={copy}>
            {state === "copied" ? t("copied") : t("copy")}
          </Button>
          <Button size="small" variant="ghost" icon="close" onClick={props.onClose}>
            {t("close")}
          </Button>
        </span>
      </Notice>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </div>
  );
}

function NewKeyForm(props: { onMade: (key: MadeKey) => void; onCancel: () => void }) {
  const { api, unauthorized } = useKit();
  const [name, setName] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);
  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(undefined);
    const reply = await api.addClientKey(name.trim());
    setBusy(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) return setError(t("makeFailed", { reason: why }));
    if (reply.body)
      props.onMade({ id: reply.body.key.id, value: reply.body.value, label: reply.body.key.label });
  };
  return (
    <form class="tools-new" onSubmit={submit}>
      <label class="tools-new-name">
        <span class="label">{t("name")}</span>
        <input
          ref={input}
          type="text"
          value={name}
          maxLength={64}
          placeholder={t("namePlaceholder")}
          onInput={(e) => setName(e.currentTarget.value)}
        />
      </label>
      <div class="actions">
        <Button size="small" variant="primary" type="submit" busy={busy}>
          {t("makeKey")}
        </Button>
        <Button size="small" onClick={props.onCancel}>
          {t("cancel")}
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </form>
  );
}

const weekText = (used: number | undefined) =>
  used === undefined ? undefined : used > 0 ? t("requests", { count: used }) : t("unused");

function KeyUse(props: { used?: number; top?: number }) {
  const share = props.used && props.top ? Math.max(0.04, props.used / props.top) : 0;
  return (
    <span class="tool-key-used muted num" data-used={props.used ? "" : undefined}>
      {props.used !== undefined && (
        <span class="tool-key-bar" aria-hidden="true">
          <i style={{ inlineSize: `${(share * 100).toFixed(1)}%` }} />
        </span>
      )}
      <span>{weekText(props.used)}</span>
    </span>
  );
}

function HomeKeyRow(props: {
  item: ClientKey;
  owners?: ReadonlyMap<string, string>;
  used?: number;
  top?: number;
}) {
  const p = usePrivacy();
  const name = toolKeyName(props.item, props.owners, p.id);
  return (
    <li class="tool-key" data-part="tool-key" data-source="home">
      <span class="tool-key-icon" aria-hidden="true">
        <Icon name="key" size={14} />
      </span>
      <span class="tool-key-name">
        <span class="tool-key-label">{name.text}</span>
        {name.named && <span class="mono muted tool-key-masked">{props.item.masked}</span>}
      </span>
      <KeyUse used={props.used} top={props.top} />
      <div class="tool-key-actions">
        <StateChip tone="info">{t("fromHome")}</StateChip>
      </div>
    </li>
  );
}

function KeyRow(props: {
  item: ClientKey;
  etag?: string;
  owners?: ReadonlyMap<string, string>;
  used?: number;
  top?: number;
  only: boolean;
  canRename: boolean;
  onRenamed: () => void;
  onNoRename: () => void;
  onDeleted: (id: string) => void;
  onStale: () => void;
  onShown: (key: MadeKey) => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const key = props.item;
  const name = toolKeyName(key, props.owners, p.id);
  const [menuOpen, setMenuOpen] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [draft, setDraft] = useState("");
  const [renameError, setRenameError] = useState<string>();
  const [deleteError, setDeleteError] = useState<string>();
  const [lastKey, setLastKey] = useState(false);
  const [showError, setShowError] = useState<string>();
  const menuList = useRef<HTMLDivElement>(null);
  const showItemRef = useRef<HTMLButtonElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const renameItemRef = useRef<HTMLButtonElement>(null);
  const deleteItemRef = useRef<HTMLButtonElement>(null);
  const renameInputRef = useRef<HTMLInputElement>(null);
  const cancelDeleteRef = useRef<HTMLButtonElement>(null);
  const menuTarget = useRef<"first" | "last">("first");
  const returnFocus = useRef(false);
  const questionId = useId();
  const menuId = useId();
  const lastKeyId = useId();

  const insideMenu = (target: Node | null) =>
    Boolean(triggerRef.current?.contains(target) || menuList.current?.contains(target));

  const enabledMenuItems = (): HTMLButtonElement[] =>
    [showItemRef.current, renameItemRef.current, deleteItemRef.current].filter(
      (el): el is HTMLButtonElement => Boolean(el && !el.disabled),
    );

  const focusMenuItem = (which: "first" | "last") => {
    const items = enabledMenuItems();
    if (items.length === 0) {
      menuList.current?.focus();
      return;
    }
    (which === "last" ? items[items.length - 1] : items[0])?.focus();
  };

  useLayoutEffect(() => {
    if (!menuOpen) return;
    const onPointerDown = (e: Event) => {
      if (!insideMenu(e.target as Node | null)) setMenuOpen(false);
    };
    const onFocusIn = (e: Event) => {
      if (!insideMenu(e.target as Node | null)) setMenuOpen(false);
    };
    const onFocusOut = (e: Event) => {
      if (!insideMenu((e as FocusEvent).relatedTarget as Node | null)) setMenuOpen(false);
    };
    const onKeyDown = (e: Event) => {
      if ((e as KeyboardEvent).key === "Escape") {
        setMenuOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("focusin", onFocusIn);
    document.addEventListener("focusout", onFocusOut);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("focusin", onFocusIn);
      document.removeEventListener("focusout", onFocusOut);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [menuOpen]);

  useLayoutEffect(() => {
    if (!menuOpen) return;
    focusMenuItem(menuTarget.current);
  }, [menuOpen]);

  useLayoutEffect(() => {
    if (confirming) cancelDeleteRef.current?.focus();
  }, [confirming]);

  useLayoutEffect(() => {
    if (renaming) renameInputRef.current?.focus();
  }, [renaming]);

  useLayoutEffect(() => {
    if (!renaming && !confirming && returnFocus.current) {
      returnFocus.current = false;
      triggerRef.current?.focus();
    }
  }, [renaming, confirming]);

  const guarded = <R,>(send: (ifMatch: string | undefined) => Promise<Reply<R>>, goneIsFine = false) =>
    sendOnVersion({
      etag: props.etag,
      send,
      reread: async () => {
        const r = await api.clientKeys();
        if (!r.body) return undefined;
        const now = r.body.keys.find((k) => k.id === key.id);
        const unchanged = now === undefined ? goneIsFine : (now.label ?? "") === (key.label ?? "");
        return { etag: r.body.etag, unchanged };
      },
    });

  const rename = async (e: Event) => {
    e.preventDefault();
    setRenameError(undefined);
    const sent = await guarded((ifMatch) => api.renameClientKey(key.id, draft, ifMatch));
    if (sent.kind === "changed") {
      setRenameError(t("keyChanged"));
      return props.onStale();
    }
    const reply = sent.reply;
    if (reply.status === 401) return unauthorized();
    if (reply.status === 405) {
      returnFocus.current = true;
      setRenaming(false);
      return props.onNoRename();
    }
    const why = problem(reply);
    if (why) return setRenameError(t("renameFailed", { reason: why }));
    returnFocus.current = true;
    setRenaming(false);
    props.onRenamed();
  };

  const show = async () => {
    setMenuOpen(false);
    setShowError(undefined);
    const reply = await api.revealClientKey(key.id);
    if (reply.status === 401) return unauthorized();
    if (reply.status === 404) return props.onStale();
    const why = problem(reply);
    if (why) return setShowError(t("showFailed", { reason: why }));
    if (reply.body)
      props.onShown({ id: reply.body.key.id, value: reply.body.value, label: reply.body.key.label });
  };

  const remove = async () => {
    if (deleting) return;
    setDeleteError(undefined);
    setLastKey(false);
    setDeleting(true);
    const sent = await guarded((ifMatch) => api.deleteClientKey(key.id, ifMatch), true);
    setDeleting(false);
    if (sent.kind === "changed") {
      returnFocus.current = true;
      setConfirming(false);
      setDeleteError(t("keyChanged"));
      return props.onStale();
    }
    const reply = sent.reply;
    returnFocus.current = true;
    setConfirming(false);
    if (reply.status === 401) return unauthorized();
    if (reply.status === 409) return setLastKey(true);
    if (reply.status === 404) return props.onStale();
    const why = problem(reply);
    if (why) return setDeleteError(t("deleteFailed", { reason: why }));
    props.onDeleted(key.id);
  };

  const onMenuKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      setMenuOpen(false);
      triggerRef.current?.focus();
      return;
    }
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp" && e.key !== "Home" && e.key !== "End") return;
    const items = enabledMenuItems();
    if (items.length === 0) return;
    e.preventDefault();
    if (e.key === "Home") {
      items[0]?.focus();
      return;
    }
    if (e.key === "End") {
      items[items.length - 1]?.focus();
      return;
    }
    const at = items.indexOf(document.activeElement as HTMLButtonElement);
    const next = e.key === "ArrowDown" ? (at + 1) % items.length : (at <= 0 ? items.length : at) - 1;
    items[next]?.focus();
  };

  const question = name.named ? t("askNamed", { name: name.text }) : t("askUnnamed");

  return (
    <li class="tool-key" data-part="tool-key" data-menu-open={menuOpen ? "" : undefined}>
      <span class="tool-key-icon" aria-hidden="true">
        <Icon name="key" size={14} />
      </span>
      <span class="tool-key-name">
        <span class="tool-key-label">{name.text}</span>
        {name.named && <span class="mono muted tool-key-masked">{key.masked}</span>}
      </span>
      <KeyUse used={props.used} top={props.top} />
      <div class="tool-key-actions">
        {!renaming && !confirming && (
          <button
            ref={triggerRef}
            type="button"
            class="b-button tool-key-menu-btn"
            data-part="button"
            data-slot="button"
            data-variant="ghost"
            data-size="small"
            data-icon-only=""
            aria-haspopup="menu"
            aria-expanded={menuOpen ? "true" : "false"}
            aria-controls={menuOpen ? menuId : undefined}
            aria-label={t("keyActions", { name: name.text })}
            onClick={() => {
              menuTarget.current = "first";
              setMenuOpen((o) => !o);
            }}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                e.preventDefault();
                const target = e.key === "ArrowUp" ? "last" : "first";
                menuTarget.current = target;
                if (menuOpen) focusMenuItem(target);
                else setMenuOpen(true);
                return;
              }
              if (menuOpen && e.key === "Escape") {
                e.preventDefault();
                setMenuOpen(false);
              }
            }}
          >
            <EllipsisIcon />
          </button>
        )}
      </div>
      {menuOpen && (
        <div class="tool-key-menu-wrap">
          <div
            ref={menuList}
            id={menuId}
            class="tool-key-menu"
            role="menu"
            tabIndex={-1}
            aria-label={t("keyActions", { name: name.text })}
            onKeyDown={onMenuKeyDown}
          >
            <button ref={showItemRef} type="button" role="menuitem" class="tool-key-menu-item" onClick={show}>
              {t("show")}
            </button>
            {props.canRename && (
              <button
                ref={renameItemRef}
                type="button"
                role="menuitem"
                class="tool-key-menu-item"
                onClick={() => {
                  setMenuOpen(false);
                  setConfirming(false);
                  setDraft(key.label ?? "");
                  setRenaming(true);
                }}
              >
                {t("rename")}
              </button>
            )}
            <button
              ref={deleteItemRef}
              type="button"
              role="menuitem"
              class="tool-key-menu-item"
              data-tone="danger"
              disabled={props.only}
              aria-describedby={props.only || lastKey ? lastKeyId : undefined}
              onClick={() => {
                setMenuOpen(false);
                setRenaming(false);
                setConfirming(true);
              }}
            >
              {t("delete")}
            </button>
          </div>
        </div>
      )}
      {confirming && (
        <div class="tool-key-confirm confirm">
          <span class="confirm-question" id={questionId}>
            {question}
          </span>
          <Button size="small" variant="danger" busy={deleting} describedBy={questionId} onClick={remove}>
            {t("confirmDelete")}
          </Button>
          <Button
            size="small"
            buttonRef={cancelDeleteRef}
            describedBy={questionId}
            onClick={() => {
              returnFocus.current = true;
              setConfirming(false);
            }}
          >
            {t("cancel")}
          </Button>
        </div>
      )}
      {renaming && (
        <form class="tool-key-rename" onSubmit={rename}>
          <label>
            <span class="sr-only">{t("name")}</span>
            <input
              ref={renameInputRef}
              type="text"
              value={draft}
              maxLength={64}
              placeholder={t("namePlaceholder")}
              onInput={(e) => setDraft(e.currentTarget.value)}
            />
          </label>
          <Button size="small" variant="primary" type="submit">
            {t("save")}
          </Button>
          <Button
            size="small"
            onClick={() => {
              returnFocus.current = true;
              setRenaming(false);
            }}
          >
            {t("cancel")}
          </Button>
        </form>
      )}
      {(props.only || lastKey) && (
        <p id={lastKeyId} class="tool-key-note muted">
          {t("lastKey")}
        </p>
      )}
      {renameError && <Notice tone="danger">{renameError}</Notice>}
      {deleteError && <Notice tone="danger">{deleteError}</Notice>}
      {showError && <Notice tone="danger">{showError}</Notice>}
    </li>
  );
}

function KeysSection(props: {
  keys: Loaded<Tagged<{ keys: ClientKey[] }>>;
  week?: Map<string, number>;
  made: MadeKeys;
  owners?: ReadonlyMap<string, string>;
  adding: boolean;
  setAdding: (v: boolean) => void;
  primaryAction: boolean;
  onChanged: () => void;
}) {
  const [noRename, setNoRename] = useState(false);
  const p = usePrivacy();
  const list = props.keys.data?.keys;
  const top = props.week ? Math.max(0, ...props.week.values()) : undefined;
  const newKey = (
    <Button
      size="small"
      variant={props.primaryAction && !props.adding ? "primary" : "secondary"}
      onClick={() => props.setAdding(true)}
      disabled={props.adding}
      icon="plus"
    >
      {t("newKey")}
    </Button>
  );
  return (
    <section class="tools-section card" aria-labelledby="tools-keys">
      <header class="tools-card-head">
        <div class="tools-card-title">
          <h2 id="tools-keys" class="tools-heading">
            {list ? t("keysCount", { count: list.length }) : t("keys")}
          </h2>
          <p class="tools-subtitle muted">{t("keysHint")}</p>
        </div>
        {list && list.length > 0 && newKey}
      </header>
      {noRename && (
        <div class="tools-keys-banner">
          <Notice tone="muted">{t("noRename")}</Notice>
        </div>
      )}
      {props.made.list.map((made) => {
        const item = list?.find((k) => k.id === made.id);
        const label = item?.label ?? made.label;
        return (
          <div key={made.id} class="tools-keys-banner">
            <FreshKey
              value={made.value}
              name={label ? p.id(label) : undefined}
              onClose={() => props.made.close(made.id)}
            />
          </div>
        );
      })}
      {props.adding && (
        <div class="tools-keys-banner">
          <NewKeyForm
            onCancel={() => props.setAdding(false)}
            onMade={(key) => {
              props.made.add(key);
              props.setAdding(false);
              props.onChanged();
            }}
          />
        </div>
      )}
      <Phases
        load={props.keys}
        loading={t("loadingKeys")}
        failed={{ title: t("keysFailed") }}
        isEmpty={(data) => data.keys.length === 0}
        empty={
          <div class="tools-card-body">
            <StatePane
              kind="empty"
              title={t("noKeys")}
              primary={{ label: t("newKey"), onClick: () => props.setAdding(true) }}
            />
          </div>
        }
      >
        {(data) => (
          <>
            <ul class="tool-keys">
              {data.keys.map((item) =>
                item.source === "home" ? (
                  <HomeKeyRow
                    key={item.id}
                    item={item}
                    owners={props.owners}
                    used={props.week && (props.week.get(item.id) ?? 0)}
                    top={top}
                  />
                ) : (
                  <KeyRow
                    key={item.id}
                    item={item}
                    etag={data.etag}
                    owners={props.owners}
                    used={props.week && (props.week.get(item.id) ?? 0)}
                    top={top}
                    only={data.keys.filter((k) => k.source !== "home").length === 1}
                    canRename={!noRename}
                    onRenamed={props.onChanged}
                    onNoRename={() => setNoRename(true)}
                    onDeleted={(id) => {
                      props.made.close(id);
                      props.onChanged();
                    }}
                    onStale={props.onChanged}
                    onShown={props.made.add}
                  />
                ),
              )}
            </ul>
            <p class="muted tools-once">{t("once")}</p>
          </>
        )}
      </Phases>
    </section>
  );
}

function useOwners(read: ToolsOptions["keyOwners"], stamp: unknown) {
  const [owners, setOwners] = useState<Map<string, string>>();
  const readRef = useRef(read);
  readRef.current = read;
  useEffect(() => {
    if (!readRef.current) return;
    let live = true;
    readRef.current().then(
      (found) => live && setOwners(found),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [stamp]);
  return owners;
}

export function ToolsPage(props: { options?: ToolsOptions }) {
  const { api, host } = useKit();
  const options = props.options;
  const state = useToolsState();
  const keys = useLoad(api.clientKeys);
  const usage = useLoad(() => api.usage("since=7d"));
  const made = useMadeKeys();
  const owners = useOwners(options?.keyOwners, keys.data);
  const [addingKey, setAddingKey] = useState(false);
  const remote = options?.isRemote === true || !onThisMachine(host.address);
  const refresh = async () => {
    keys.reload();
    usage.reload();
    await state.scan();
    options?.onRefresh?.();
  };
  const changed = () => {
    keys.reload();
    usage.reload();
  };
  const clients = state.setup.data?.scanned_at
    ? groupTools(state.setup.data.found.clients, options?.extraTools)
    : undefined;
  const hasConnectPrimary = Boolean(
    clients &&
      [...clients.connected, ...clients.installed].some((c) =>
        isRowConnectable(c, options?.toolAction, options?.toolConnectable),
      ),
  );
  return (
    <>
      <PageHead title={t("title")} actions={<RefreshButton onClick={refresh} />} />
      <div class="tools">
        <ToolListView
          toolAction={options?.toolAction}
          toolConnectable={options?.toolConnectable}
          extraTools={options?.extraTools}
          localPages={options?.localPages}
          notes={options?.notes}
          remote={remote}
          state={state}
          onKeysChanged={changed}
          primaryConnect={!addingKey}
          address={toolsAddress(host.address, state.setup.data)}
          keys={keys.data?.keys}
          owners={owners}
        />
        <KeysSection
          keys={keys}
          week={usage.data ? requestsByKey(usage.data.keys) : undefined}
          made={made}
          owners={owners}
          adding={addingKey}
          setAdding={setAddingKey}
          primaryAction={!hasConnectPrimary}
          onChanged={changed}
        />
        <OutsideTools />
        <Slot slot="tools.connection" title={t("fromExtensions")} layout="stack" />
      </div>
    </>
  );
}

export const toolsPage = (options?: ToolsOptions): PageDef => ({
  id: "tools",
  title: t("title"),
  render: () => <ToolsPage options={options} />,
});
