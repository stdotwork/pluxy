import { type ComponentChildren, Fragment } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { type ClientPaste, type ClientTest, problem, type SetupClient } from "../api";
import { Button, Select, SkeletonRows, StateChip, type Tone } from "../base";
import { Icon, type IconName } from "../icons";
import { requestHref, StaleNotice, StatePane, toolState, tryAgainWord } from "../parts";
import { usePrivacy } from "../privacy";
import { usePageRefresh, useRefreshSource } from "../refresh";
import { shownPath } from "../save";
import { rich, strings } from "../strings";
import { Notice, PageHead, useComputer, useCoreEvents, useKit } from "../ui";
import { AgentToolsSection, choiceFor, useAgentToolsChoice } from "./agentTools";
import { onThisMachine } from "./setup.helpers";
import { pageTitle } from "./titles";
import { noLinkedAccounts, refusedTest, testFix } from "./toolFix";
import { ToolMark } from "./toolMark";
import { ToolPageActivity } from "./toolRowParts";
import {
  ConnectButtons,
  modelOptions,
  NoteLine,
  type RowNote,
  Steps,
  scannedAt,
  useMadeKeys,
  useToolPaste,
  useToolsState,
} from "./tools";
import { hasPasteText, isUnchecked, settingsLeft } from "./tools.helpers";
import { ToolUpdateCard } from "./toolUpdate";

const t = strings("tool", {
  loading: "Looking for coding tools…",
  failed: "Could not read the coding tools.",
  notFound: "No tool called {id}.",
  notFoundUnnamed: "This tool is not in pluxy.",
  back: "Back to Tools",
  noAccount: "pluxy has no accounts yet, so a coding tool you set up here will get errors.",
  addAccount: "Add an account",
  onThisComputer: "On this computer",
  onPluxyComputer: "On the computer pluxy runs on",
  placeThis: "this computer",
  placePluxy: "the computer pluxy runs on",
  stateConnected: "Connected",
  stateNotConnected: "Not connected",
  stateNeedsUpdate: "Points elsewhere",
  stateRefused: "Can't change",
  stateNotInstalled: "Not installed",
  stateUnchecked: "Not checked",
  stateChecking: "Checking…",
  checkSettings: "Check settings",
  connectDetails: "Connection error details",
  configuredOutside:
    "{tool} already sends its requests to pluxy. Change the model or disconnect where you set it up.",
  needsUpdate: "{tool}'s settings point at another address, not at this pluxy.",
  settingsLeft: "Connecting did not finish, and pluxy's settings are still in {tool}'s file.",
  setUpAgain: "Set it up again",
  refused: "pluxy won't change {path}.",
  refusedDefault:
    "pluxy found something in it that it does not change, such as a link or another user's file.",
  refusedFix: "Fix the file, then press Look again.",
  lookAgain: "Look again",
  notInstalled: "{tool} is not installed on {where}. Install it, then come back to connect it.",
  unchecked: "pluxy can't see how {tool} is set up.",
  sendTest: "Send a test request",
  changesHeading: "What Connect changes",
  changedHeading: "What pluxy changed",
  currentHeading: "Current settings",
  changesReading: "Reading settings…",
  factAddress: "Address",
  factFile: "Settings file",
  factModel: "Model",
  factModelNone: "The one {tool} picks",
  modelLabel: "Model {tool} starts with",
  testOkTitle: "Test request answered",
  testSeconds: "{seconds} s",
  testModel: "Model",
  testThrough: "Through",
  testReply: "Reply",
  seeInRequests: "See it in Requests",
  testFailedTitle: "The test request failed",
  testAnswered: "pluxy answered {status}",
  testStatus: "HTTP {status}",
  testMissing: "pluxy sent back no result. Try again.",
  byHandHeading: "Set it up by hand",
  byHandInstead: "Set it up by hand instead",
  byHandSub: "Make a key and paste the settings yourself",
  appOnly: "{tool} is set up from the desktop app on {where}.",
});

export interface ToolPageOptions {
  isRemote?: boolean;
  localPage?: (client: SetupClient) => ComponentChildren | undefined;
}

export function toolAddress(hash: string): string | undefined {
  const path = hash.replace(/^#\/?/, "").split("?")[0] ?? "";
  const [first, raw = ""] = path.split("/");
  if (first !== "tools" || !raw) return undefined;
  let id = raw;
  try {
    id = decodeURIComponent(raw);
  } catch {}
  if (!id || id === "other") return undefined;
  return id;
}

function useAddress(): string {
  const [id, setId] = useState(() => toolAddress(location.hash) ?? "");
  useEffect(() => {
    const read = () => {
      const next = toolAddress(location.hash);
      if (next !== undefined) setId(next);
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);
  return id;
}

export function toolStateChip(state: string): { word: string; tone: Tone } {
  switch (state) {
    case "configured":
      return { word: t("stateConnected"), tone: "good" };
    case "not-configured":
      return { word: t("stateNotConnected"), tone: "muted" };
    case "needs-update":
      return { word: t("stateNeedsUpdate"), tone: "warn" };
    case "refused":
      return { word: t("stateRefused"), tone: "bad" };
    case "not_installed":
      return { word: t("stateNotInstalled"), tone: "muted" };
    case "checking":
      return { word: t("stateChecking"), tone: "muted" };
    default:
      return { word: t("stateUnchecked"), tone: "muted" };
  }
}

type TestOutcome = { kind: "result"; result: ClientTest } | { kind: "error"; message: string; code?: string };

export function useToolTest(id: string, body?: () => { key_id?: string; model?: string } | undefined) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<TestOutcome>();
  const generation = useRef(0);
  const clear = () => {
    generation.current++;
    setOutcome(undefined);
    setBusy(false);
  };
  const run = async () => {
    if (busy) return;
    const current = generation.current;
    setBusy(true);
    setOutcome(undefined);
    const reply = await api.testClient(id, body?.());
    if (current !== generation.current) return;
    setBusy(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why !== undefined) {
      setOutcome({ kind: "error", message: p.text(why), code: reply.error?.code });
      return;
    }
    if (!reply.body?.result) {
      setOutcome({ kind: "error", message: t("testMissing") });
      return;
    }
    setOutcome({ kind: "result", result: reply.body.result });
  };
  return { busy, outcome, run, clear };
}

export const sendTestWord = () => t("sendTest");

export const settingsLeftLine = (tool: string) => t("settingsLeft", { tool });

function TestCard(props: {
  outcome: TestOutcome;
  tone: "good" | "bad";
  title: string;
  status?: ComponentChildren;
  link?: ComponentChildren;
  children: ComponentChildren;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => ref.current?.focus(), [props.outcome]);
  return (
    <div
      ref={ref}
      tabIndex={-1}
      role="status"
      class="tool-test-line"
      data-part="tool-test-line"
      data-tone={props.tone}
    >
      <div class="tool-test-head">
        <span class="tool-test-icon" aria-hidden="true">
          <Icon name={props.tone === "good" ? "checkCircle" : "xCircle"} size={16} />
        </span>
        <span class="tool-test-title">{props.title}</span>
        {props.status}
        {props.link}
      </div>
      <div class="tool-test-body">{props.children}</div>
    </div>
  );
}

export function TestLine(props: { outcome: TestOutcome; tool: string; model?: string; canSwitch?: boolean }) {
  const p = usePrivacy();
  const computer = useComputer();
  if (props.outcome.kind === "error") {
    return (
      <TestCard outcome={props.outcome} tone="bad" title={t("testFailedTitle")}>
        <p class="tool-test-reason">
          {refusedTest(
            props.outcome.code,
            props.tool,
            props.model,
            computer?.linked ? computer.where : undefined,
            props.canSwitch,
          ) ?? props.outcome.message}
        </p>
      </TestCard>
    );
  }
  const r = props.outcome.result;
  if (r.ok) {
    const model = r.served_model ?? r.model;
    const seconds = (r.latency_ms / 1000).toFixed(1);
    const account = r.account_name ?? r.account;
    const through = account ? p.id(account) : r.provider;
    return (
      <TestCard
        outcome={props.outcome}
        tone="good"
        title={t("testOkTitle")}
        link={
          <a class="tool-test-link" href={requestHref(r.request_id)}>
            <span>{t("seeInRequests")}</span>
            <Icon name="arrowUpRight" size={14} />
          </a>
        }
      >
        <p class="tool-test-figure">{t("testSeconds", { seconds })}</p>
        <dl class="tool-test-facts">
          <div>
            <dt>{t("testModel")}</dt>
            <dd class="mono">{model}</dd>
          </div>
          {through && (
            <div>
              <dt>{t("testThrough")}</dt>
              <dd>{through}</dd>
            </div>
          )}
          {r.reply && (
            <div>
              <dt>{t("testReply")}</dt>
              <dd class="tool-test-reply" title={p.text(r.reply)}>{`“${p.text(r.reply)}”`}</dd>
            </div>
          )}
        </dl>
      </TestCard>
    );
  }
  const reason = r.error ? p.text(r.error).replace(/[.\s]+$/, "") : t("testAnswered", { status: r.status });
  const fix = testFix(r, props.tool);
  return (
    <TestCard
      outcome={props.outcome}
      tone="bad"
      title={t("testFailedTitle")}
      status={
        r.error && r.status ? (
          <span class="tool-test-status">{t("testStatus", { status: r.status })}</span>
        ) : undefined
      }
    >
      <p class="tool-test-reason">{reason.endsWith("…") ? reason : `${reason}.`}</p>
      {fix && (
        <p class="tool-test-fix">
          <Icon name="info" size={14} />
          <span>{fix}</span>
        </p>
      )}
    </TestCard>
  );
}

function Fact(props: { label: string; children?: ComponentChildren }) {
  return (
    <div class="tool-fact">
      <dt class="tool-fact-label">
        <span>{props.label}</span>
      </dt>
      <dd class="tool-fact-value">{props.children}</dd>
    </div>
  );
}

function ChangesSection(props: {
  client: SetupClient;
  tool: string;
  model?: string;
  onModel: (model: string) => void;
  onPaste: (data: ClientPaste) => void;
}) {
  const p = usePrivacy();
  const byPluxy = props.client.connected_by_pluxy === true;
  const paste = useToolPaste(props.client.id, props.model);
  useCoreEvents(["config.changed", "account.changed", "link.changed"], paste.reload);
  useEffect(() => {
    if (paste.data) props.onPaste(paste.data);
  }, [paste.data]);
  const outside = !byPluxy && props.client.state === "configured";
  const heading = outside ? t("currentHeading") : byPluxy ? t("changedHeading") : t("changesHeading");
  const data = paste.data;
  const path = shownPath(props.client.config || data?.files[0]?.path || "", p.on);
  const activeModel = outside ? props.client.model : (props.model ?? data?.model);
  const models = data?.models ?? [];
  const options = modelOptions(models, data?.model_groups, activeModel);
  const tool = props.tool;
  return (
    <section class="tool-section tool-card" aria-labelledby="tool-changes">
      <header class="tool-card-head">
        <h2 id="tool-changes">{heading}</h2>
      </header>
      {paste.phase === "loading" && !data ? (
        <div class="tool-card-body">
          <SkeletonRows rows={4} label={t("changesReading")} />
        </div>
      ) : !data ? (
        <div class="tool-card-body tool-steps-failed">
          <Notice tone="danger">{p.text(paste.error ?? "")}</Notice>
          <Button onClick={paste.reload}>{tryAgainWord()}</Button>
        </div>
      ) : (
        <dl class="tool-facts">
          <Fact label={t("factAddress")}>
            <span class="mono tool-fact-code">{data.base_url}</span>
          </Fact>
          <Fact label={t("factFile")}>
            <span class="mono tool-fact-code" title={path}>
              {path}
            </span>
          </Fact>
          {activeModel ? (
            <Fact label={t("factModel")}>
              {!outside && options.length > 1 ? (
                <Select
                  label={t("modelLabel", { tool })}
                  value={activeModel}
                  options={options}
                  onChange={props.onModel}
                />
              ) : (
                <span class="mono tool-fact-code">{activeModel}</span>
              )}
            </Fact>
          ) : (
            <Fact label={t("factModel")}>{t("factModelNone", { tool })}</Fact>
          )}
        </dl>
      )}
    </section>
  );
}

const CALLOUT_ICON: Record<Tone, IconName> = {
  good: "checkCircle",
  warn: "alert",
  bad: "xCircle",
  info: "info",
  muted: "info",
};

function Callout(props: {
  tone: Tone;
  icon?: IconName;
  children: ComponentChildren;
  actions?: ComponentChildren;
}) {
  return (
    <section class="tool-callout" data-part="tool-callout" data-tone={props.tone}>
      <span class="tool-callout-icon" aria-hidden="true">
        <Icon name={props.icon ?? CALLOUT_ICON[props.tone]} size={16} />
      </span>
      <div class="tool-callout-text">{props.children}</div>
      {props.actions && <div class="tool-callout-actions">{props.actions}</div>}
    </section>
  );
}

function ToolCallout(props: {
  client: SetupClient;
  tool: string;
  state: string;
  tone: Tone;
  path: string;
  where: string;
  canConnect: boolean;
  hasSteps: boolean;
  refusedReason?: string;
  connectError?: string;
  scanBusy: boolean;
  onScan: () => void;
  onScrollSteps: () => void;
  connectActions?: ComponentChildren;
}) {
  const { client, tool, state, tone, path, where } = props;
  if (state === "checking") return null;
  if (settingsLeft(client)) {
    return (
      <Callout tone="warn" actions={props.canConnect && props.connectActions}>
        <p class="tool-callout-sentence" role="alert">
          {settingsLeftLine(tool)}
        </p>
        {props.connectError && (
          <details class="tool-callout-reason">
            <summary>{t("connectDetails")}</summary>
            <p>{props.connectError}</p>
          </details>
        )}
      </Callout>
    );
  }
  if (state === "not-configured") return null;
  if (state === "configured" && client.connected_by_pluxy) return null;
  if (state === "configured") {
    return (
      <Callout tone="info">
        <p class="tool-callout-sentence">{t("configuredOutside", { tool })}</p>
      </Callout>
    );
  }
  if (state === "needs-update") {
    return (
      <Callout
        tone={tone}
        actions={
          props.canConnect ? (
            props.connectActions
          ) : props.hasSteps ? (
            <Button variant="primary" onClick={props.onScrollSteps}>
              {t("setUpAgain")}
            </Button>
          ) : undefined
        }
      >
        <p class="tool-callout-sentence">{t("needsUpdate", { tool })}</p>
      </Callout>
    );
  }
  if (state === "refused") {
    return (
      <Callout
        tone={tone}
        actions={
          <Button icon="refresh" busy={props.scanBusy} onClick={props.onScan}>
            {t("lookAgain")}
          </Button>
        }
      >
        <p class="tool-callout-sentence">{rich(t("refused"), { path: <span class="mono">{path}</span> })}</p>
        <p class="tool-callout-reason">{props.refusedReason ?? t("refusedDefault")}</p>
        <p class="tool-callout-reason">{t("refusedFix")}</p>
      </Callout>
    );
  }
  if (state === "not_installed") {
    return (
      <Callout tone={tone} icon="download">
        <p class="tool-callout-sentence">{t("notInstalled", { tool, where })}</p>
      </Callout>
    );
  }
  return (
    <Callout tone={tone} icon="circleDashed">
      <p class="tool-callout-sentence">{t("unchecked", { tool })}</p>
    </Callout>
  );
}

function ToolView(props: { id: string; options?: ToolPageOptions }) {
  const { host } = useKit();
  const p = usePrivacy();
  const computer = useComputer();
  const state = useToolsState();
  const made = useMadeKeys();
  const [pickedModel, setPickedModel] = useState<string>();
  const [paste, setPaste] = useState<ClientPaste>();
  const [configuredModel, setConfiguredModel] = useState<string>();
  const [note, setNote] = useState<RowNote>();
  const [agentNote, setAgentNote] = useState<RowNote & { state?: "on" | "off" }>();
  const [lastConnectReason, setLastConnectReason] = useState<string>();
  const test = useToolTest(props.id);
  const agentChoice = useAgentToolsChoice();
  const stepsRef = useRef<HTMLElement>(null);
  const feedbackRef = useRef<HTMLDivElement>(null);
  usePageRefresh();
  const answered = useRefreshSource(
    "setup",
    async () => (await state.rescan()) !== undefined,
    scannedAt(state.setup.data),
  );
  useEffect(() => {
    if (!state.scanBusy) answered(state.scanError === undefined && state.setup.phase === "ready");
  }, [state.scanBusy, state.scanError, state.setup.phase, answered]);

  const setup = state.setup;
  const data = setup.data;
  const client = props.id ? data?.found.clients.find((c) => c.id === props.id) : undefined;

  const feedback = agentNote?.state && agentNote.state !== client?.agent_tools ? undefined : agentNote;
  useEffect(() => {
    if (feedback) feedbackRef.current?.scrollIntoView?.({ block: "nearest" });
  }, [feedback]);

  if (!client) {
    if (setup.phase === "loading" || (data?.scanning && !data.scanned_at)) {
      return (
        <>
          <PageHead title={pageTitle("tool")} />
          <StatePane kind="loading" title={t("loading")} />
        </>
      );
    }
    if (!data) {
      return (
        <>
          <PageHead title={pageTitle("tool")} />
          <StatePane
            kind="failed"
            title={t("failed")}
            details={p.text(setup.error)}
            primary={{ label: tryAgainWord(), onClick: setup.reload }}
          />
        </>
      );
    }
    return (
      <>
        <PageHead title={pageTitle("tool")} />
        <StatePane
          kind="empty"
          title={props.id ? t("notFound", { id: props.id }) : t("notFoundUnnamed")}
          primary={{ label: t("back"), href: "#/tools" }}
        />
      </>
    );
  }

  const local = props.options?.localPage?.(client);
  if (local !== undefined && local !== null) return <Fragment>{local}</Fragment>;

  const name = client.name;
  const status = state.checking ? "checking" : toolState(client, isUnchecked(client) && client.installed);
  const remote = props.options?.isRemote === true || !onThisMachine(host.address);
  const where = computer?.where ?? (remote ? t("placePluxy") : t("placeThis"));
  const path = client.config ? shownPath(client.config, p.on) : "";
  const lookedAt = scannedAt(data);
  const stale = lookedAt !== undefined && (setup.phase === "failed" || Boolean(state.scanError));
  const noAccount = state.accounts.phase === "ready" && state.accounts.data?.accounts.length === 0;
  const byPluxy = client.connected_by_pluxy === true;
  const refusal = test.outcome?.kind === "error" ? test.outcome.code : undefined;
  const repair =
    byPluxy &&
    (status === "configured" || status === "needs-update") &&
    (refusal === "needs_connect" || refusal === "unserved");
  const chip = repair ? { tone: "warn" as const, word: t("checkSettings") } : toolStateChip(status);
  const canCoreConnect = Boolean(client.can_connect || byPluxy);
  const canConnect = Boolean(
    byPluxy || (client.can_connect && client.installed && client.state !== "configured"),
  );
  const showSettings = canConnect || !state.checking;
  const hasSteps = hasPasteText(client);
  const appOnly = !hasSteps && !canCoreConnect;
  const chosenModel = pickedModel ?? paste?.model;
  const connectInCallout = !repair && (status === "needs-update" || settingsLeft(client)) && canConnect;
  const partialError =
    settingsLeft(client) && note?.tone === "danger" && note.verb === "connect" ? note.reason : undefined;

  const onConnectDone = (next: RowNote) => {
    setNote(next);
    setAgentNote(undefined);
    if (next.tone !== "danger") test.clear();
    if (next.tone === "danger" && next.reason) setLastConnectReason(next.reason);
    else if (next.tone === "ok") setLastConnectReason(undefined);
    if (next.tone === "ok" && next.verb === "connect") setPickedModel(undefined);
  };

  const onConnectChanged = () => {
    setup.reload();
  };

  const reconnect =
    (repair && refusal === "needs_connect") ||
    (byPluxy && pickedModel !== undefined && pickedModel !== configuredModel);
  const testButton = (disabled: boolean) =>
    status === "configured" && (
      <Button
        variant={byPluxy ? "secondary" : "primary"}
        icon="zap"
        busy={test.busy}
        disabled={disabled}
        onClick={() => {
          if (note?.tone === "ok") setNote(undefined);
          void test.run();
        }}
      >
        {t("sendTest")}
      </Button>
    );
  const connectButtons = (
    <ConnectButtons
      client={client}
      model={chosenModel}
      agentTools={canConnect ? choiceFor(client, agentChoice) : undefined}
      changed={reconnect}
      primary={!byPluxy || connectInCallout || reconnect}
      dangerDisconnect
      testButton={testButton}
      onDone={onConnectDone}
      onChanged={onConnectChanged}
    />
  );

  const scrollToSteps = () => {
    stepsRef.current?.scrollIntoView?.({ behavior: "smooth" });
  };

  const showActions = !appOnly && ((canConnect && !connectInCallout) || status === "configured");

  return (
    <article
      class="tool-page"
      data-part="tool-page"
      data-tool={client.id}
      data-state={status}
      data-stale={stale ? "" : undefined}
    >
      <PageHead title={name} />
      {noAccount && (
        <Notice tone="warn">
          {computer?.linked ? noLinkedAccounts(computer.where) : t("noAccount")}{" "}
          <a href="#/add-account">{t("addAccount")}</a>
        </Notice>
      )}
      {stale && (
        <StaleNotice
          of={[{ what: "setup" }]}
          at={lookedAt}
          error={p.text(state.scanError ?? setup.error)}
          onRetry={state.scan}
        />
      )}
      <header class="tool-hero" data-part="tool-hero">
        <ToolMark id={client.id} name={name} size="large" />
        <div class="tool-hero-text">
          <div class="tool-hero-top">
            <h2 class="tool-hero-name">{name}</h2>
            {client.version && <span class="tool-hero-version muted mono">{client.version}</span>}
          </div>
          <p class="tool-hero-where">
            <StateChip tone={chip.tone}>{chip.word}</StateChip>
            <span class="tool-hero-place">
              <Icon name={remote ? "server" : "computer"} size={14} />
              <span>{computer?.label ?? (remote ? t("onPluxyComputer") : t("onThisComputer"))}</span>
            </span>
          </p>
        </div>
        {showActions && (
          <div class="tool-actions" data-part="tool-actions">
            {canConnect && !connectInCallout ? connectButtons : testButton(false)}
          </div>
        )}
      </header>
      {!repair && (
        <ToolCallout
          client={client}
          tool={name}
          state={status}
          tone={chip.tone}
          path={path}
          where={where}
          canConnect={canConnect}
          hasSteps={hasSteps}
          refusedReason={lastConnectReason}
          connectError={partialError}
          scanBusy={state.scanBusy}
          onScan={() => void state.scan()}
          onScrollSteps={scrollToSteps}
          connectActions={connectInCallout ? connectButtons : undefined}
        />
      )}
      {note && !partialError && <NoteLine note={note} />}
      {client.update && (
        <ToolUpdateCard key={client.id} client={client} onNote={setNote} onChanged={onConnectChanged} />
      )}
      {test.outcome && (
        <TestLine
          outcome={test.outcome}
          tool={name}
          model={client.model}
          canSwitch={byPluxy && paste?.models?.some((m) => m !== client.model)}
        />
      )}
      {status === "configured" && client.key_id && <ToolPageActivity key={client.key_id} client={client} />}
      {canCoreConnect && showSettings && (
        <ChangesSection
          client={client}
          tool={name}
          model={pickedModel}
          onModel={setPickedModel}
          onPaste={(data) => {
            setPaste(data);
            if (!pickedModel || !data.models?.includes(pickedModel)) {
              setPickedModel(undefined);
              setConfiguredModel(data.model);
            }
          }}
        />
      )}
      {showSettings && (
        <AgentToolsSection
          client={client}
          connected={status === "configured"}
          choice={canConnect ? agentChoice : undefined}
          onDone={(note, state) => setAgentNote({ ...note, state })}
          onChanged={onConnectChanged}
        >
          {feedback && (
            <div class="tool-note" ref={feedbackRef}>
              <Notice tone={feedback.tone}>{feedback.text}</Notice>
            </div>
          )}
        </AgentToolsSection>
      )}
      {hasSteps &&
        (canCoreConnect ? (
          <details class="tool-by-hand tool-card" data-part="tool-by-hand">
            <summary>
              <span class="tool-fact-icon" aria-hidden="true">
                <Icon name="terminal" size={15} />
              </span>
              <span class="tool-by-hand-text">
                <span class="tool-by-hand-title">{t("byHandInstead")}</span>
                <span class="tool-by-hand-sub">{t("byHandSub")}</span>
              </span>
              <span class="tool-by-hand-chevron" aria-hidden="true">
                <Icon name="chevron" size={14} />
              </span>
            </summary>
            <div class="tool-by-hand-body">
              <h2 id="tool-by-hand" class="sr-only">
                {t("byHandHeading")}
              </h2>
              <Steps client={client} made={made} model={pickedModel} onModel={setPickedModel} />
            </div>
          </details>
        ) : (
          <section ref={stepsRef} class="tool-section tool-card" aria-labelledby="tool-by-hand">
            <header class="tool-card-head">
              <h2 id="tool-by-hand">{t("byHandHeading")}</h2>
            </header>
            <div class="tool-card-body">
              <Steps client={client} made={made} model={pickedModel} onModel={setPickedModel} />
            </div>
          </section>
        ))}
      {appOnly && (
        <Callout tone="muted" icon="computer">
          <p class="tool-app-only">{t("appOnly", { tool: name, where })}</p>
        </Callout>
      )}
    </article>
  );
}

export function ToolPage(props: { options?: ToolPageOptions }) {
  const id = useAddress();
  return <ToolView key={id} id={id} options={props.options} />;
}
