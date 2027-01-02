import { type ComponentChildren, type RefObject, toChildArray } from "preact";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import {
  type Account,
  type ClientConnection,
  type ClientKey,
  type KeyLimits,
  problem,
  type Setup,
  type SetupClient,
  type UsageEvent,
  type UsageSummary,
} from "../api";
import { Button, LinkButton, Select, type SelectOption, StateChip } from "../base";
import { Slot } from "../extensions/slot";
import { answerWithin, type Reply, type Tagged } from "../host";
import { Icon } from "../icons";
import {
  ConnectionCard,
  Phases,
  providerName,
  requestHref,
  type Speaks,
  StaleNotice,
  StatePane,
  timeTaken,
  toolState,
  tryAgainWord,
  useNow,
  useShownAfter,
} from "../parts";
import { type Privacy, usePrivacy } from "../privacy";
import { REFRESH_WAIT_MS, usePageRefresh, useRefreshSource } from "../refresh";
import { shownPath } from "../save";
import { stateText, stateTone } from "../states";
import { rich, strings } from "../strings";
import {
  BUSY_SHOWS_AFTER_MS,
  type Loaded,
  Notice,
  PageHead,
  useAction,
  useComputer,
  useCopy,
  useCoreEvents,
  useKit,
  useLoad,
  usePoll,
} from "../ui";
import { agentToolsProblemText, choiceFor, useAgentToolsChoice } from "./agentTools";
import { READ_MS } from "./home.helpers";
import {
  draftOfKey,
  KeyLimitFields,
  keyAccountsText,
  keyEndText,
  type LimitDraft,
  limitsOf,
  limitsReady,
  NO_LIMITS,
} from "./keyLimits";
import { OutsideTools } from "./outsideTools";
import { sendOnVersion } from "./settingsWrite.rules";
import { onThisMachine } from "./setup.helpers";
import { pageTitle } from "./titles";
import { ACTIVITY_QUERY, activityOf, type ToolActivity, useToolRequests } from "./toolActivity";
import { homeAccess, noLinkedAccounts, refusedTest, testFix } from "./toolFix";
import { ToolMark, toolHref } from "./toolMark";
import { LastAnswer, startsWithText, ToolActivityChart } from "./toolRowParts";
import {
  groupTools,
  hasPasteText,
  isUnchecked,
  listsAppTools,
  MODEL_PLACEHOLDER,
  requestsByKey,
  settingsLeft,
  type ToolGroups,
  toolKeyName,
  toolsAddress,
  withKey,
} from "./tools.helpers";
import { useToolUpdate } from "./toolUpdate";

const t = strings("tools", {
  fromExtensions: "From extensions",
  otherTools: "Not found ({count})",
  looking: "Looking for coding tools…",
  older:
    "This pluxy cannot look for coding tools. For the address and a key to put in your tool's settings, open {link}.",
  readLate: "pluxy did not answer in time.",
  lookLate: "pluxy is still looking at them.",
  scopeHere: "This computer",
  scopeThere: "The computer pluxy runs on",
  manual: "Manual setup",
  manualHint: "Choose the API in your tool, then copy the base URL and use a key below.",
  guide: "Setup guide",
  manage: "Manage keys",
  outside: "Managed outside pluxy",
  review: "Review settings",
  incomplete: "Setup didn’t finish. Some settings are still in the file.",
  testProblem: "Connected · Test failed",
  accounts: "Check accounts",
  chooseModel: "Choose another model",
  unavailable: "Unavailable here",
  connectedCount: "{count} of {total} connected",
  none: "No coding tools found. After you install one, press Refresh.",
  appTools: "Claude Desktop, Grok Build and Hermes Agent are set up from the desktop app.",
  localPages: "Set up a tool on this computer:",
  noAccount: "pluxy has no accounts yet, so a coding tool you set up here will get errors.",
  addAccount: "Add an account",
  setUp: "Set up",
  details: "Details",
  agentOn: "Agent tools on",
  agentOff: "Agent tools off",
  connect: "Connect",
  connectAgain: "Connect again",
  connecting: "Connecting…",
  disconnecting: "Disconnecting…",
  disconnect: "Disconnect",
  removeSettings: "Remove pluxy's settings",
  connected: "Connected. Start {tool} again so it reads the new settings.",
  replaced: "Its {what} model was {from}, which pluxy does not serve, so it is now {to}.",
  test: "Test",
  testName: "Test {tool}",
  worked: "pluxy tested the settings for {tool}. {account} answered in {time}, using {model}.",
  testFailed: "No answer for {tool}. {reason}",
  seeRequest: "See the request",
  undo: "Undo",
  fixFile:
    "pluxy could not read or change {path}. Look for a mistake in it, such as a missing comma or quote, then choose Connect again.",
  willChange: "Connect changes {path}",
  putsBack:
    "Connect updates the settings file and adds agent tools where available. Open a tool to choose first. Undo or Disconnect puts the file back.",
  disconnectedRestored: "Disconnected. {path} is back as it was.",
  disconnectedMerged: "Disconnected. pluxy took its settings out of {path} and kept the changes made since.",
  disconnectedRemoved: "Disconnected. pluxy removed {path}, which it had made.",
  disconnected: "Disconnected.",
  connectFailed: "Could not connect {tool}. {reason}",
  disconnectFailed: "Could not disconnect {tool}. {reason}",
  fromApp: "In the desktop app",
  needsAddOn: "Needs its add-on",
  anotherTool: "Another tool",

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
  otherKeysWhy: "Use a separate key for each program to track its requests.",
  noOtherKeys: "None. The connected tools have their own keys.",
  toolKeys: "Keys of connected tools ({count})",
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
  limits: "End and accounts…",
  extend: "Give it more time…",
  limitFailed: "Could not change the key. {reason}",
  show: "Show key",
  hide: "Hide key",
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
  checking: boolean;
  accounts: Loaded<{ accounts: Account[] }>;
  scan(): Promise<void>;
  rescan(): Promise<Setup | undefined>;
}

export function useToolsState(): ToolsState {
  const { api, unauthorized } = useKit();
  const status = useRef(0);
  const setup = useLoad("setup", async () => {
    const reply = await api.setup();
    status.current = reply.status;
    return reply;
  });
  const accounts = useLoad("accounts", api.accounts);
  const [scanError, setScanError] = useState<string>();
  const [scanBusy, setScanBusy] = useState(false);
  const [checking, setChecking] = useState(true);
  const starting = useRef<Promise<boolean>>(undefined);
  const start = (): Promise<boolean> => {
    starting.current ??= ask().finally(() => {
      starting.current = undefined;
    });
    return starting.current;
  };
  const ask = async (): Promise<boolean> => {
    setScanBusy(true);
    setScanError(undefined);
    const reply = await answerWithin(api.scanSetup(), READ_MS, t("readLate"));
    setScanBusy(false);
    if (reply.status === 401) {
      unauthorized();
      return false;
    }
    const why = problem(reply);
    setScanError(why);
    setup.reload();
    scanned.current = found();
    return why === undefined;
  };
  const scan = async () => {
    await start();
  };
  const waiting = useRef<((found: Setup | undefined) => void)[]>([]);
  const scanned = useRef<Promise<Setup | undefined>>(undefined);
  const found = () => new Promise<Setup | undefined>((resolve) => waiting.current.push(resolve));
  const rescan = async () => ((await start()) ? scanned.current : undefined);
  const asked = useRef(false);
  const data = setup.data;
  const running = data?.scanning === true;
  const [late, setLate] = useState(false);
  const looking = checking || running;
  useEffect(() => {
    if (!looking) return;
    const timer = setTimeout(() => setLate(true), REFRESH_WAIT_MS);
    return () => {
      clearTimeout(timer);
      setLate(false);
    };
  }, [looking]);
  useEffect(() => {
    if (!data || asked.current) return;
    asked.current = true;
    void (data.scanning ? found() : rescan()).then(() => setChecking(false));
  }, [data]);
  usePoll(() => !setup.loading && setup.reload(), 1000, running);
  useCoreEvents(["config.changed", "core.started", "client.changed"], () => setup.reload());
  useEffect(() => {
    const again = () => {
      if (document.visibilityState !== "visible") return;
      if (asked.current) void scan();
      else setup.reload();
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
    scanError: scanError ?? (late && data?.scanned_at ? t("lookLate") : undefined),
    scanBusy,
    checking: checking && !late,
    accounts,
    scan,
    rescan,
  };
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
  groups?: readonly { extension: string; models: readonly string[] }[] | null,
  selected = "",
): SelectOption<string>[] {
  const listed =
    groups && groups.length > 1
      ? groups.flatMap((g) => g.models.map((m) => ({ value: m, label: m, hint: providerName(g.extension) })))
      : models.map((m) => ({ value: m, label: m }));
  const known = !selected || listed.some((o) => o.value === selected);
  return known
    ? listed
    : [{ value: selected, label: selected, hint: t("unavailable"), disabled: true }, ...listed];
}

export function useToolPaste(id: string, model?: string) {
  const { api } = useKit();
  const paste = useLoad("clientPaste", async () => {
    const result = await api.clientPaste(id, undefined, model);
    return model && result.status === 422 && result.error?.code === "refused" ? api.clientPaste(id) : result;
  });
  const askedFor = useRef(model);
  useEffect(() => {
    if (askedFor.current === model) return;
    askedFor.current = model;
    paste.reload();
  }, [model, paste.reload]);
  return paste;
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
  const paste = useToolPaste(props.client.id, model);
  const keys = useLoad("keys", api.clientKeys);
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
                  <span>
                    {rich(t("step2"), { path: <span class="mono">{shownPath(file.path, p.on)}</span> })}
                  </span>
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
              <a href="#/models">{t("models")}</a>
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

export function ToolRowItem(props: {
  client: SetupClient;
  unchecked?: boolean;
  checking?: boolean;
  changing?: "connect" | "disconnect";
  action?: ComponentChildren;
  children?: ComponentChildren;
  extra?: ComponentChildren;
  extraInline?: boolean;
  link?: boolean;
  says?: string;
  agentStatus?: string;
  testFailed?: boolean;
  below?: ComponentChildren;
  activity?: ComponentChildren;
}) {
  const statusId = useId();
  const c = props.client;
  const state = props.checking || props.changing ? "checking" : toolState(c, props.unchecked);
  const progress = props.changing && t(props.changing === "connect" ? "connecting" : "disconnecting");
  const failed = props.testFailed && state === "configured";
  const more = toChildArray(props.children).length > 0;
  const content = (
    <>
      <ToolMark id={c.id} name={c.name} />
      <div class="tools-row-main">
        <div class="tools-row-top">
          <span class="tool-name">{c.name}</span>
          {c.version && <span class="tool-version num">{c.version}</span>}
          {props.link !== false && <Icon name="chevron" size={14} />}
        </div>
        <div id={statusId} class="tools-row-status" data-state={state}>
          <span
            class="tools-status-dot"
            data-tone={failed ? "danger" : stateTone(state, "tool")}
            aria-hidden="true"
          />
          <span role={progress ? "status" : undefined}>
            {progress ?? (failed ? t("testProblem") : stateText(state, "tool"))}
          </span>
          {props.says && <span class="tools-row-says">{props.says}</span>}
          {props.agentStatus && <span class="tools-row-agent">{props.agentStatus}</span>}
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
      data-open={more ? "" : undefined}
      data-extra={props.extra ? (inline ? "inline" : "below") : undefined}
      data-active={props.activity ? "" : undefined}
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
        {props.below && <div class="tools-row-below">{props.below}</div>}
        {props.activity}
        {props.extra && inline && <span class="tools-row-extra">{props.extra}</span>}
        <span class="tool-action">{props.action}</span>
      </div>
      {props.extra && !inline && <div class="tools-row-extra">{props.extra}</div>}
      {more && <div class="tool-more">{props.children}</div>}
    </div>
  );
}

export interface RowNote {
  tone: "ok" | "warn" | "danger";
  text: string;
  reason?: string;
  verb?: "connect" | "disconnect";
  model?: string;
  request?: string;
  reconnect?: boolean;
  modelHref?: string;
  failedTest?: "unserved" | "other";
}

function connectedText(tool: string, reply?: ClientConnection): string {
  const replaced = (reply?.replaced ?? []).map((c) =>
    t("replaced", { what: c.what, from: c.from, to: c.to }),
  );
  return [t("connected", { tool }), ...replaced].join(" ");
}

function disconnectedText(reply?: ClientConnection): string {
  const file = reply?.files[0];
  const path = file?.path ?? reply?.client.config ?? "";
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

function connectionNote(
  p: Privacy,
  tool: string,
  verb: "connect" | "disconnect",
  reply?: ClientConnection,
): RowNote {
  const text = verb === "connect" ? connectedText(tool, reply) : disconnectedText(reply);
  const why = reply?.agent_tools_problem;
  return why
    ? { tone: "warn", text: `${text} ${agentToolsProblemText(p.text(why), verb)}` }
    : { tone: "ok", text };
}

export const removeSettingsWord = () => t("removeSettings");

export function ConnectButtons(props: {
  client: SetupClient;
  model?: string;
  agentTools?: boolean;
  changed?: boolean;
  primary?: boolean;
  single?: boolean;
  dangerDisconnect?: boolean;
  testButton?: (disabled: boolean) => ComponentChildren;
  pending?: boolean;
  onStart?: (verb: "connect" | "disconnect") => void;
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
    props.onDone({
      ...connectionNote(p, tool, verb.current, reply.current),
      verb: verb.current,
      model: props.client.model,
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
  const run = (which: "connect" | "disconnect") =>
    action.run(async () => {
      verb.current = which;
      setRunning(which);
      props.onStart?.(which);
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
  if (props.pending) return null;
  const busy = (which: "connect" | "disconnect") => action.busy && running === which;
  const showConnect = !byPluxy || props.client.state !== "configured" || props.changed === true;
  const showDisconnect = byPluxy && (!props.single || !showConnect);
  const connectLabel =
    byPluxy || (props.single && props.client.state === "needs-update") ? t("connectAgain") : t("connect");
  return (
    <>
      {props.testButton?.(action.busy)}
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
          {settingsLeft(props.client) ? t("removeSettings") : t("disconnect")}
        </Button>
      )}
    </>
  );
}

export const ROW_NOTE_MS = 15_000;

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

export function NoteLine(props: { note: RowNote; onUndo?: () => void; onReconnect?: () => void }) {
  const computer = useComputer();
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => ref.current?.focus(), [props.note]);
  useLayoutEffect(() => {
    const note = ref.current;
    return () => {
      if (note?.contains(document.activeElement))
        note.closest(".tools-coding .tool-row")?.querySelector<HTMLElement>(".tools-row-link")?.focus();
    };
  }, []);
  return (
    <div ref={ref} tabIndex={-1} class="tool-note" data-part="tool-note">
      <Notice tone={props.note.tone}>
        {props.note.text}
        {props.note.request && (
          <>
            {" "}
            <a href={requestHref(props.note.request)}>{t("seeRequest")}</a>
          </>
        )}
        {props.note.failedTest === "unserved" && (
          <>
            {" "}
            {computer?.linked && homeAccess(computer.where)} <a href="#/accounts">{t("accounts")}</a>
            {props.note.modelHref && (
              <>
                {" "}
                <a href={props.note.modelHref}>{t("chooseModel")}</a>
              </>
            )}
          </>
        )}
        {props.onReconnect && props.note.reconnect && (
          <>
            {" "}
            <button type="button" class="setup-link" onClick={props.onReconnect}>
              {t("connectAgain")}
            </button>
          </>
        )}
        {props.onUndo && props.note.verb && props.note.tone !== "danger" && (
          <>
            {" "}
            <button type="button" class="setup-link" onClick={props.onUndo}>
              {t("undo")}
            </button>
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

function ManualSetup(props: { address?: string }) {
  const [speaks, setSpeaks] = useState<Speaks>("openai");
  const guide = speaks === "openai" ? "#/tools/other" : `#/tools/other?api=${speaks}`;
  return (
    <section class="tools-another" data-part="tools-another" aria-labelledby="tools-manual">
      <header class="tools-card-head">
        <div class="tools-card-title">
          <h2 id="tools-manual" tabIndex={-1} class="tools-heading">
            {t("manual")}
          </h2>
          <p class="tools-card-why">{t("manualHint")}</p>
        </div>
        <LinkButton href={guide} size="small" icon="terminal">
          {t("guide")}
        </LinkButton>
      </header>
      <ConnectionCard heading={false} address={props.address} speaks={speaks} onSpeaks={setSpeaks} />
    </section>
  );
}

function jumpTo(id: string) {
  const heading = document.getElementById(id);
  heading?.focus({ preventScroll: true });
  heading?.scrollIntoView({ block: "start" });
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
    primaryConnect?: boolean;
    usage?: UsageSummary;
    onUsed?: () => void;
    shortcuts?: ComponentChildren;
  },
) {
  const { host } = useKit();
  const computer = useComputer();
  const { state } = props;
  const setup = state.setup;
  const { noteOf, setRowNote } = useRowNote();
  const remote = props.remote ?? !onThisMachine(host.address);
  const requests = useToolRequests(setup.data?.found.clients ?? [], () => props.onUsed?.());
  const rows = {
    noAccount: state.accounts.data?.accounts.length === 0,
    usage: props.usage,
    requests,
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
      {computer?.linked ? noLinkedAccounts(computer.where) : t("noAccount")}{" "}
      {props.onAddAccount ? (
        <Button size="small" onClick={props.onAddAccount}>
          {t("addAccount")}
        </Button>
      ) : (
        <a href="#/add-account">{t("addAccount")}</a>
      )}
    </Notice>
  );
  const data = setup.data;
  const stale = Boolean(data?.scanned_at) && (setup.phase === "failed" || Boolean(state.scanError));
  const groups = data?.scanned_at ? groupTools(data.found.clients, props.extraTools) : undefined;

  const total = groups ? groups.connected.length + groups.installed.length : 0;
  const offered = data?.found.clients.some((c) => c.installed && c.can_connect && c.state !== "configured");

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
        {stale && (
          <div class="tools-stale-wrap">
            <StaleNotice
              of={[{ what: "setup" }]}
              at={Date.parse(data.scanned_at)}
              error={state.scanError ?? setup.error}
              onRetry={state.scan}
            />
          </div>
        )}
        <div class="tools-fade" data-stale={stale ? "" : undefined}>
          <ToolRows
            {...rows}
            groups={groups}
            checking={state.checking}
            appTools={!props.extraTools && !listsAppTools(groups)}
          />
        </div>
      </>
    );
  };
  return (
    <div class="tools-list-wrap">
      {noAccount && <div class="tools-account">{account}</div>}
      <section class="tools-coding" aria-labelledby="tools-coding">
        <header class="tools-section-head" data-part="tools-scope">
          <h2 id="tools-coding" class="tools-heading">
            {computer?.label ?? (remote ? t("scopeThere") : t("scopeHere"))}
          </h2>
          {!state.checking && !stale && groups && total > 1 && (
            <span class="tools-count">{t("connectedCount", { count: groups.connected.length, total })}</span>
          )}
          {props.shortcuts}
        </header>
        {offered && <p class="tools-lead">{t("putsBack")}</p>}
        <div class="tools-list">{body()}</div>
      </section>
    </div>
  );
}

function ToolListRow(props: {
  noAccount: boolean;
  client: SetupClient;
  custom?: ComponentChildren;
  connect: boolean;
  own: boolean;
  fallback: string;
  checking?: boolean;
  primary: boolean;
  agentTools?: boolean;
  note?: RowNote;
  onNote: (note?: RowNote) => void;
  onChanged: () => void;
  activity?: ToolActivity;
  events?: readonly UsageEvent[];
}) {
  const { client } = props;
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [testing, setTesting] = useState(false);
  const [changing, setChanging] = useState(false);
  const tool = client.name;
  const connected = client.state === "configured";
  const testable = connected && !props.own && client.installed;
  const test = async () => {
    setTesting(true);
    props.onNote(undefined);
    const reply = await api.testClient(client.id);
    setTesting(false);
    if (reply.status === 401) return unauthorized();
    const r = reply.body?.result;
    if (r?.ok) {
      const account = r.account_name ?? r.account;
      return props.onNote({
        tone: "ok",
        text: t("worked", {
          tool,
          account: account ? p.id(account) : providerName(r.provider),
          time: timeTaken(r.latency_ms),
          model: r.served_model ?? r.model,
        }),
        request: r.request_id,
      });
    }
    const refused = refusedTest(reply.error?.code, tool, client.model);
    if (refused) {
      const unserved = reply.error?.code === "unserved";
      return props.onNote({
        tone: "danger",
        text: refused,
        failedTest: unserved ? "unserved" : "other",
        modelHref: unserved && props.connect && !props.noAccount ? toolHref(client.id) : undefined,
        reconnect: !unserved && props.connect,
      });
    }
    const why = p.text(r?.error ?? problem(reply) ?? "").replace(/[.\s]+$/, "");
    const fix = r && testFix(r, tool);
    props.onNote({
      tone: "danger",
      failedTest: "other",
      text: [t("testFailed", { tool, reason: why ? `${why}.` : "" }).trim(), fix].filter(Boolean).join(" "),
      request: r?.request_id,
    });
  };
  const change = async (verb: "connect" | "disconnect", model?: string) => {
    if (changing) return;
    setChanging(true);
    const reply =
      verb === "disconnect"
        ? await api.disconnectClient(client.id)
        : await api.connectClient(client.id, { label: tool, model, agentTools: props.agentTools });
    setChanging(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    props.onNote(
      why !== undefined ? { tone: "danger", text: p.text(why) } : connectionNote(p, tool, verb, reply.body),
    );
    props.onChanged();
  };
  const undo = () =>
    props.note?.verb === "connect" ? change("disconnect") : change("connect", props.note?.model);
  const action =
    props.custom !== undefined ? (
      props.custom
    ) : props.connect ? (
      <ConnectButtons
        client={client}
        primary={props.primary}
        single
        agentTools={props.agentTools}
        onDone={props.onNote}
        onChanged={props.onChanged}
      />
    ) : !client.installed ? null : connected || hasPasteText(client) ? (
      <LinkButton size="small" href={toolHref(client.id)}>
        {t(connected ? "details" : "setUp")}
      </LinkButton>
    ) : (
      <span class="muted tools-action-note">{props.fallback}</span>
    );
  const update = useToolUpdate({
    client,
    place: "row",
    onNote: props.onNote,
    onChanged: props.onChanged,
  });
  const path = client.config && shownPath(client.config, p.on);
  const review =
    client.installed &&
    !props.checking &&
    !props.custom &&
    (client.state === "needs-update" ||
      settingsLeft(client) ||
      client.state === "refused" ||
      (props.note?.failedTest !== undefined && !props.note.modelHref));
  const offers = props.connect && !connected && client.connected_by_pluxy !== true && path;
  const outside = connected && !props.own && !props.custom && !client.connected_by_pluxy;
  const reason = settingsLeft(client)
    ? t("incomplete")
    : client.state === "refused" && path
      ? t("fixFile", { path })
      : !connected && path;
  return (
    <ToolRowItem
      client={client}
      unchecked={isUnchecked(client) && client.installed}
      checking={props.checking}
      testFailed={props.note?.failedTest !== undefined}
      says={connected && !props.checking && client.model ? startsWithText(client.model) : undefined}
      agentStatus={
        connected && !props.checking && (client.agent_tools === "on" || client.agent_tools === "off")
          ? t(client.agent_tools === "on" ? "agentOn" : "agentOff")
          : undefined
      }
      below={
        review ? (
          <p class="tool-last">
            {reason}
            <a class="tools-review" href={toolHref(client.id)}>
              {t("review")}
            </a>
          </p>
        ) : connected && !props.checking && (outside || client.key_id) ? (
          <>
            {outside && <p class="tool-last">{t("outside")}</p>}
            {client.key_id && <LastAnswer tool={tool} events={props.events} />}
          </>
        ) : offers ? (
          <p class="tool-last">{t("willChange", { path })}</p>
        ) : undefined
      }
      activity={
        connected && client.key_id ? (
          <ToolActivityChart tool={tool} keyId={client.key_id} activity={props.activity} />
        ) : undefined
      }
      action={
        <>
          {testable && (
            <Button
              size="small"
              icon="zap"
              busy={testing}
              label={t("testName", { tool })}
              onClick={() => void test()}
            >
              {t("test")}
            </Button>
          )}
          {action}
        </>
      }
    >
      {update}
      {props.note && (
        <NoteLine
          note={props.note}
          onUndo={props.own ? undefined : () => void undo()}
          onReconnect={() => void change("connect")}
        />
      )}
    </ToolRowItem>
  );
}

function ToolRows(props: {
  noAccount: boolean;
  groups: ToolGroups;
  toolAction?: ToolsOptions["toolAction"];
  toolConnectable?: ToolsOptions["toolConnectable"];
  extraTools?: SetupClient[];
  localPages?: ToolsOptions["localPages"];
  notes?: ToolNotes;
  noteOf: (id: string) => RowNote | undefined;
  setRowNote: (id: string, note?: RowNote) => void;
  onConnected: () => void;
  checking?: boolean;
  appTools?: boolean;
  primaryConnect: boolean;
  usage?: UsageSummary;
  requests?: ReadonlyMap<string, UsageEvent[]>;
}) {
  const { groups } = props;
  const choice = useAgentToolsChoice();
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
    return { custom, hasCustom, connect };
  };
  const row = (client: SetupClient) => {
    const { custom, hasCustom, connect } = rowParts(client);
    const own = props.extraTools?.includes(client) === true;
    return (
      <ToolListRow
        noAccount={props.noAccount}
        key={client.id}
        client={client}
        custom={hasCustom ? custom : undefined}
        connect={connect}
        own={own}
        fallback={props.extraTools ? t("needsAddOn") : t("fromApp")}
        checking={props.checking && !own}
        primary={client.id === firstConnectId}
        agentTools={choiceFor(client, choice)}
        note={props.noteOf(client.id)}
        onNote={(note) => props.setRowNote(client.id, note)}
        onChanged={props.onConnected}
        activity={activityOf(props.usage, client.key_id, Date.now())}
        events={client.key_id ? props.requests?.get(client.key_id) : undefined}
      />
    );
  };
  const foot =
    (props.localPages && props.localPages.length > 0) || props.appTools || notes?.below ? (
      <div class="tools-card-foot">
        {props.localPages && props.localPages.length > 0 ? (
          <p class="muted">
            {t("localPages")}{" "}
            {props.localPages.map((page, i) => (
              <span key={page.page}>
                {i > 0 && ", "}
                <a href={`#/${page.page}`}>{page.name}</a>
              </span>
            ))}
          </p>
        ) : (
          props.appTools && <p class="muted">{t("appTools")}</p>
        )}
        {notes?.below}
      </div>
    ) : null;
  return (
    <>
      {notes?.above && <div class="tools-card-note">{notes.above}</div>}
      {shown.length === 0 && <p class="tools-none">{t(props.checking ? "looking" : "none")}</p>}
      {shown.length > 0 && <div class="tool-rows">{shown.map(row)}</div>}
      {groups.other.length > 0 && (
        <details class="tools-other">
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

export function FreshKey(props: { value: string; name?: string; onClose: () => void; focus?: boolean }) {
  const p = usePrivacy();
  const { state, copy } = useCopy(props.value);
  const notice = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const now = document.activeElement;
    if (props.focus || !now || now === document.body) notice.current?.focus();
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
  const accounts = useLoad("accounts", api.accounts);
  const now = useNow();
  const [limits, setLimits] = useState<LimitDraft>(NO_LIMITS);
  const [name, setName] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);
  const submit = async (e: Event) => {
    e.preventDefault();
    const set = limitsOf(limits, Date.now());
    if (busy || !set) return;
    setBusy(true);
    setError(undefined);
    const asked = {
      ...(set.ends_at && { ends_at: set.ends_at }),
      ...(set.accounts && { accounts: set.accounts }),
    };
    const reply = await api.addClientKey(name.trim(), Object.keys(asked).length > 0 ? asked : undefined);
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
      <KeyLimitFields
        draft={limits}
        change={setLimits}
        accounts={accounts.data?.accounts ?? []}
        now={now}
        busy={busy}
      />
      <div class="actions">
        <Button size="small" variant="primary" type="submit" busy={busy} disabled={!limitsReady(limits, now)}>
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

function KeyLimitWords(props: { item: ClientKey }) {
  const now = useNow();
  const { item } = props;
  const end = keyEndText(item, now);
  const accounts = keyAccountsText(item);
  if (!end && !accounts) return null;
  return (
    <span class="tool-key-limits" data-ended={item.ended ? "" : undefined}>
      {end && (item.ended ? <StateChip tone="warn">{end}</StateChip> : <span>{end}</span>)}
      {accounts && <span>{accounts}</span>}
    </span>
  );
}

function KeyLimitForm(props: {
  item: ClientKey;
  save: (limits: KeyLimits) => Promise<string | undefined>;
  close: () => void;
}) {
  const { api } = useKit();
  const accounts = useLoad("accounts", api.accounts);
  const now = useNow();
  const [draft, setDraft] = useState<LimitDraft>(() => draftOfKey(props.item));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const submit = async (e: Event) => {
    e.preventDefault();
    const limits = limitsOf(draft, Date.now());
    if (busy || !limits) return;
    setBusy(true);
    setError(await props.save(limits));
    setBusy(false);
  };
  return (
    <form class="tools-new tool-key-limit-form" onSubmit={submit}>
      <KeyLimitFields
        draft={draft}
        change={setDraft}
        accounts={accounts.data?.accounts ?? []}
        now={now}
        endsAt={props.item.ended_at ?? props.item.ends_at}
        busy={busy}
      />
      <div class="actions">
        <Button size="small" variant="primary" type="submit" busy={busy} disabled={!limitsReady(draft, now)}>
          {t("save")}
        </Button>
        <Button size="small" onClick={props.close}>
          {t("cancel")}
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </form>
  );
}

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
        <KeyLimitWords item={props.item} />
      </span>
      <KeyUse used={props.used} top={props.top} />
      <div class="tool-key-actions">
        <StateChip tone="info">{t("fromHome")}</StateChip>
      </div>
    </li>
  );
}

const sameKey = (a: ClientKey, b: ClientKey) =>
  (a.label ?? "") === (b.label ?? "") &&
  a.ends_at === b.ends_at &&
  JSON.stringify(a.accounts) === JSON.stringify(b.accounts);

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
  shown: boolean;
  onHide: () => void;
  onShown: (key: MadeKey) => void;
  collapses?: RefObject<number>;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const key = props.item;
  const name = toolKeyName(key, props.owners, p.id);
  const [menuOpen, setMenuOpen] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [limiting, setLimiting] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [draft, setDraft] = useState("");
  const [renameError, setRenameError] = useState<string>();
  const [deleteError, setDeleteError] = useState<string>();
  const [lastKey, setLastKey] = useState(false);
  const [showError, setShowError] = useState<string>();
  const menuList = useRef<HTMLDivElement>(null);
  const showRef = useRef<HTMLButtonElement>(null);
  const wasShown = useRef(false);
  const keyLabelId = useId();
  useLayoutEffect(() => {
    if (wasShown.current && !props.shown) showRef.current?.focus();
    wasShown.current = props.shown;
  }, [props.shown]);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const renameItemRef = useRef<HTMLButtonElement>(null);
  const limitItemRef = useRef<HTMLButtonElement>(null);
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
    [renameItemRef.current, limitItemRef.current, deleteItemRef.current].filter(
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
    if (!renaming && !limiting && !confirming && returnFocus.current) {
      returnFocus.current = false;
      triggerRef.current?.focus();
    }
  }, [renaming, limiting, confirming]);

  const guarded = <R,>(send: (ifMatch: string | undefined) => Promise<Reply<R>>, goneIsFine = false) =>
    sendOnVersion({
      etag: props.etag,
      send,
      reread: async () => {
        const r = await api.clientKeys();
        if (!r.body) return undefined;
        const now = r.body.keys.find((k) => k.id === key.id);
        const unchanged = now === undefined ? goneIsFine : sameKey(now, key);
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

  const limit = async (limits: KeyLimits): Promise<string | undefined> => {
    const sent = await guarded((ifMatch) => api.limitClientKey(key.id, limits, ifMatch));
    if (sent.kind === "changed") {
      props.onStale();
      return t("keyChanged");
    }
    if (sent.reply.status === 401) {
      unauthorized();
      return undefined;
    }
    const why = problem(sent.reply);
    if (why) return t("limitFailed", { reason: p.text(why) });
    returnFocus.current = true;
    setLimiting(false);
    props.onRenamed();
    return undefined;
  };

  const show = async () => {
    setMenuOpen(false);
    setShowError(undefined);
    const before = props.collapses?.current;
    const reply = await api.revealClientKey(key.id);
    if (reply.status === 401) return unauthorized();
    if (before !== props.collapses?.current) return;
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
      <span class="tool-key-name" id={keyLabelId}>
        <span class="tool-key-label">{name.text}</span>
        {name.named && <span class="mono muted tool-key-masked">{key.masked}</span>}
        <KeyLimitWords item={key} />
      </span>
      <KeyUse used={props.used} top={props.top} />
      <div class="tool-key-actions">
        {!renaming && !limiting && !confirming && (
          <>
            <Button
              size="small"
              variant="ghost"
              buttonRef={showRef}
              describedBy={keyLabelId}
              onClick={props.shown ? props.onHide : show}
            >
              {t(props.shown ? "hide" : "show")}
            </Button>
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
          </>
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
              ref={limitItemRef}
              type="button"
              role="menuitem"
              class="tool-key-menu-item"
              onClick={() => {
                setMenuOpen(false);
                setConfirming(false);
                setLimiting(true);
              }}
            >
              {t(key.ended ? "extend" : "limits")}
            </button>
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
      {limiting && (
        <KeyLimitForm
          item={key}
          save={limit}
          close={() => {
            returnFocus.current = true;
            setLimiting(false);
          }}
        />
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
      {deleteError && <Notice tone="danger">{p.text(deleteError)}</Notice>}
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
  ofTools: ReadonlySet<string>;
  onChanged: () => void;
}) {
  const [noRename, setNoRename] = useState(false);
  const collapses = useRef(0);
  const addRef = useRef<HTMLButtonElement>(null);
  const lastAdding = useRef(false);
  useLayoutEffect(() => {
    if (lastAdding.current && !props.adding) addRef.current?.focus();
    lastAdding.current = props.adding;
  }, [props.adding]);
  const p = usePrivacy();
  const list = props.keys.data?.keys;
  const top = props.week ? Math.max(0, ...props.week.values()) : undefined;
  const newKey = (
    <Button
      size="small"
      buttonRef={addRef}
      onClick={() => props.setAdding(true)}
      disabled={props.adding}
      icon="plus"
    >
      {t("newKey")}
    </Button>
  );
  return (
    <section class="tools-section" aria-labelledby="tools-keys">
      <header class="tools-card-head">
        <div class="tools-card-title">
          <h2 id="tools-keys" tabIndex={-1} class="tools-heading">
            {t("keys")}
          </h2>
          <p class="tools-card-why">{t("otherKeysWhy")}</p>
        </div>
        {list && newKey}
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
              focus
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
            <StatePane kind="empty" title={t("noKeys")} />
          </div>
        }
      >
        {(data) => {
          const row = (item: ClientKey) =>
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
                  addRef.current?.focus();
                  props.made.close(id);
                  props.onChanged();
                }}
                onStale={props.onChanged}
                shown={props.made.list.some((made) => made.id === item.id)}
                onHide={() => props.made.close(item.id)}
                onShown={props.made.add}
                collapses={props.ofTools.has(item.id) ? collapses : undefined}
              />
            );
          const ofTools = data.keys.filter((k) => props.ofTools.has(k.id));
          const others = data.keys.filter((k) => !props.ofTools.has(k.id));
          return (
            <>
              {others.length > 0 ? (
                <ul class="tool-keys">{others.map(row)}</ul>
              ) : (
                <p class="tools-none">{t("noOtherKeys")}</p>
              )}
              {ofTools.length > 0 && (
                <details
                  class="tools-other"
                  data-part="tool-keys-connected"
                  onToggle={(event) => {
                    if (event.currentTarget.open) return;
                    collapses.current++;
                    for (const key of props.made.list) {
                      if (props.ofTools.has(key.id)) props.made.close(key.id);
                    }
                  }}
                >
                  <summary>
                    <span class="tools-other-mark" aria-hidden="true">
                      <Icon name="chevron" size={14} />
                    </span>
                    <span class="tools-other-text">{t("toolKeys", { count: ofTools.length })}</span>
                  </summary>
                  <ul class="tool-keys">{ofTools.map(row)}</ul>
                </details>
              )}
            </>
          );
        }}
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

export const scannedAt = (setup: Setup | undefined): number | undefined =>
  setup?.scanned_at ? Date.parse(setup.scanned_at) : undefined;

export function ToolsPage(props: { options?: ToolsOptions }) {
  const { api, host } = useKit();
  const options = props.options;
  const state = useToolsState();
  const keys = useLoad("keys", api.clientKeys);
  const usage = useLoad("usage", () => api.usage(ACTIVITY_QUERY));
  const made = useMadeKeys();
  const owners = useOwners(options?.keyOwners, keys.data);
  const [addingKey, setAddingKey] = useState(false);
  const remote = options?.isRemote === true || !onThisMachine(host.address);
  usePageRefresh();
  const answered = useRefreshSource(
    "setup",
    async () => {
      const found = await state.rescan();
      options?.onRefresh?.();
      return found !== undefined;
    },
    scannedAt(state.setup.data),
  );
  useEffect(() => {
    if (!state.scanBusy) answered(state.scanError === undefined && state.setup.phase === "ready");
  }, [state.scanBusy, state.scanError, state.setup.phase, answered]);
  const changed = () => {
    keys.reload();
    usage.reload();
  };
  const address = toolsAddress(host.address, state.setup.data);
  const clients = state.setup.data?.scanned_at
    ? groupTools(state.setup.data.found.clients, options?.extraTools)
    : undefined;
  const toolKeys = new Set(clients?.connected.flatMap((c) => (c.key_id ? [c.key_id] : [])));
  return (
    <>
      <PageHead title={pageTitle("tools")} />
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
          usage={usage.data}
          onUsed={usage.reload}
          shortcuts={
            <div class="tools-shortcuts">
              <Button size="small" variant="ghost" icon="link" onClick={() => jumpTo("tools-manual")}>
                {t("manual")}
              </Button>
              <Button size="small" variant="ghost" icon="key" onClick={() => jumpTo("tools-keys")}>
                {t("manage")}
              </Button>
            </div>
          }
        />
        <div class="tools-manual card">
          <ManualSetup address={address} />
          <KeysSection
            keys={keys}
            week={usage.data ? requestsByKey(usage.data.keys) : undefined}
            made={made}
            owners={owners}
            adding={addingKey}
            setAdding={setAddingKey}
            ofTools={toolKeys}
            onChanged={changed}
          />
        </div>
        <OutsideTools />
        <Slot slot="tools.connection" title={t("fromExtensions")} layout="stack" />
      </div>
    </>
  );
}
