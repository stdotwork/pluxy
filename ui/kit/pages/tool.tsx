import { type ComponentChildren, Fragment } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { type ClientTest, problem, type SetupClient } from "../api";
import { Button, Select, type SelectOption, SkeletonRows, StateChip, type Tone } from "../base";
import { Icon, type IconName } from "../icons";
import { providerName, StaleNotice, StatePane, toolState, tryAgainWord } from "../parts";
import { requestHref } from "../parts/requestRow";
import { usePrivacy } from "../privacy";
import { shownPath } from "../save";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { Notice, PageHead, useKit, useLoad } from "../ui";
import { AgentToolsSection, choiceFor, useAgentToolsChoice } from "./agentTools";
import { onThisMachine } from "./setup.helpers";
import { ConnectButtons, NoteLine, type RowNote, Steps, ToolMark, useMadeKeys, useToolsState } from "./tools";
import { hasPasteText, isUnchecked } from "./tools.helpers";

const t = strings("tool", {
  title: "Tool",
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
  configuredOutside:
    "{tool} already sends its requests to pluxy. It was set up outside this page, so pluxy has no copy to put back; Disconnect is not offered.",
  needsUpdate: "{tool}'s settings point at another address, not at this pluxy.",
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
  changesReading: "Reading settings…",
  factAddress: "Address",
  factFile: "Settings file",
  factFileSub: "pluxy writes the address and a key here",
  factKey: "Key",
  factKeyNew: "A new key, “{tool}”",
  factKeyNewSub: "Its requests show under that name",
  factKeyOwn: "Its own key",
  factKeyOwnSub: "Its requests show under its name",
  factModel: "Model",
  factModelSub: "{tool} starts with it",
  factModelNone: "The one {tool} picks",
  factModelNoneSub: "pluxy serves no models yet",
  modelLabel: "Model {tool} starts with",
  factRestart: "Takes effect",
  factRestartValue: "Next time you start {tool}",
  factBackup: "Backup",
  factBackupValue: "A copy of the file as it was",
  factBackupSub: "Disconnect puts it back",
  testOkTitle: "Test request answered",
  testSeconds: "{seconds} s",
  testModel: "Model",
  testThrough: "Through",
  testReply: "Reply",
  seeInRequests: "See it in Requests",
  testFailedTitle: "The test request failed",
  testAnswered: "pluxy answered {status}",
  testStatus: "HTTP {status}",
  testFixAuth: "{tool}'s key is not one pluxy accepts. Connect it again to give it a new one.",
  testFixModel: "No account serves {model}. Pick another model and connect again.",
  testFixModelShort: "Pick another model and connect again.",
  testFixBusy: "Every account that serves {model} is busy or out of quota right now. Try again later.",
  testMissing: "pluxy sent back no result. Try again.",
  byHandHeading: "Set it up by hand",
  byHandInstead: "Set it up by hand instead",
  byHandSub: "Make a key and paste the settings yourself",
  appOnly: "{tool} is set up from the desktop app on {where}.",
});

export interface ToolPageOptions {
  localPage?: (id: string) => ComponentChildren | undefined;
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

function useSeenAt(data: unknown): number {
  const seen = useRef({ data, at: Date.now() });
  if (seen.current.data !== data) seen.current = { data, at: Date.now() };
  return seen.current.at;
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
    default:
      return { word: t("stateUnchecked"), tone: "muted" };
  }
}

type TestOutcome = { kind: "result"; result: ClientTest } | { kind: "error"; message: string };

function fixSentence(result: ClientTest, tool: string): string | undefined {
  if (result.status === 401 || result.status === 403) return t("testFixAuth", { tool });
  if (result.status === 404) {
    return result.error?.includes(result.model)
      ? t("testFixModelShort")
      : t("testFixModel", { model: result.model });
  }
  if (result.status === 429 || result.status === 503) return t("testFixBusy", { model: result.model });
  return undefined;
}

export function useToolTest(id: string, body?: () => { key_id?: string; model?: string } | undefined) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<TestOutcome>();
  const run = async () => {
    if (busy) return;
    setBusy(true);
    setOutcome(undefined);
    const reply = await api.testClient(id, body?.());
    setBusy(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why !== undefined) {
      setOutcome({ kind: "error", message: p.text(why) });
      return;
    }
    if (!reply.body?.result) {
      setOutcome({ kind: "error", message: t("testMissing") });
      return;
    }
    setOutcome({ kind: "result", result: reply.body.result });
  };
  return { busy, outcome, run, clear: () => setOutcome(undefined) };
}

export const sendTestWord = () => t("sendTest");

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

export function TestLine(props: { outcome: TestOutcome; tool: string }) {
  const p = usePrivacy();
  if (props.outcome.kind === "error") {
    return (
      <TestCard outcome={props.outcome} tone="bad" title={t("testFailedTitle")}>
        <p class="tool-test-reason">{props.outcome.message}</p>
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
  const fix = fixSentence(r, props.tool);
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

function Fact(props: { icon: IconName; label: string; sub?: string; children?: ComponentChildren }) {
  return (
    <div class="tool-fact">
      <span class="tool-fact-icon" aria-hidden="true">
        <Icon name={props.icon} size={15} />
      </span>
      <dt class="tool-fact-label">
        <span>{props.label}</span>
        {props.sub && <span class="tool-fact-sub">{props.sub}</span>}
      </dt>
      <dd class="tool-fact-value">{props.children}</dd>
    </div>
  );
}

function modelChoices(
  models: readonly string[],
  groups: readonly { extension: string; models: readonly string[] }[],
  selected: string,
): SelectOption<string>[] {
  const grouped =
    groups.length > 1
      ? groups.flatMap((g) => g.models.map((m) => ({ value: m, label: m, hint: providerName(g.extension) })))
      : models.map((m) => ({ value: m, label: m }));
  const known = grouped.some((o) => o.value === selected);
  return known ? grouped : [{ value: selected, label: selected }, ...grouped];
}

function ChangesSection(props: {
  client: SetupClient;
  tool: string;
  model?: string;
  onModel: (model: string) => void;
  onPasteModel: (model?: string) => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const byPluxy = props.client.connected_by_pluxy === true;
  const paste = useLoad(() => api.clientPaste(props.client.id, undefined, props.model));
  const askedFor = useRef(props.model);
  useEffect(() => {
    if (askedFor.current === props.model) return;
    askedFor.current = props.model;
    paste.reload();
  }, [props.model, paste.reload]);
  useEffect(() => {
    props.onPasteModel(paste.data?.model);
  }, [paste.data?.model]);
  const heading = byPluxy ? t("changedHeading") : t("changesHeading");
  const data = paste.data;
  const path = shownPath(props.client.config || data?.files[0]?.path || "", p.on);
  const activeModel = props.model ?? data?.model;
  const models = data?.models ?? [];
  const groups = data?.model_groups ?? [];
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
          <Fact icon="link" label={t("factAddress")}>
            <span class="mono tool-fact-code">{data.base_url}</span>
          </Fact>
          <Fact icon="file" label={t("factFile")} sub={t("factFileSub")}>
            <span class="mono tool-fact-code" title={path}>
              {path}
            </span>
          </Fact>
          <Fact icon="key" label={t("factKey")} sub={byPluxy ? t("factKeyOwnSub") : t("factKeyNewSub")}>
            {byPluxy ? t("factKeyOwn") : t("factKeyNew", { tool })}
          </Fact>
          {activeModel ? (
            <Fact icon="sparkles" label={t("factModel")} sub={t("factModelSub", { tool })}>
              {models.length > 1 ? (
                <Select
                  label={t("modelLabel", { tool })}
                  value={activeModel}
                  options={modelChoices(models, groups, activeModel)}
                  onChange={props.onModel}
                />
              ) : (
                <span class="mono tool-fact-code">{activeModel}</span>
              )}
            </Fact>
          ) : (
            <Fact icon="sparkles" label={t("factModel")} sub={t("factModelNoneSub")}>
              {t("factModelNone", { tool })}
            </Fact>
          )}
          <Fact icon="refresh" label={t("factRestart")}>
            {t("factRestartValue", { tool })}
          </Fact>
          <Fact icon="history" label={t("factBackup")} sub={t("factBackupSub")}>
            {t("factBackupValue")}
          </Fact>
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
  scanBusy: boolean;
  onScan: () => void;
  onScrollSteps: () => void;
  connectActions?: ComponentChildren;
}) {
  const { client, tool, state, tone, path, where } = props;
  if (state === "not-configured" || (state === "configured" && client.connected_by_pluxy)) return null;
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

function ToolView(props: { id: string }) {
  const { host } = useKit();
  const p = usePrivacy();
  const state = useToolsState();
  const made = useMadeKeys();
  const [pickedModel, setPickedModel] = useState<string>();
  const [pasteModel, setPasteModel] = useState<string>();
  const [configuredModel, setConfiguredModel] = useState<string>();
  const [note, setNote] = useState<RowNote>();
  const [agentNote, setAgentNote] = useState<RowNote>();
  const [lastConnectReason, setLastConnectReason] = useState<string>();
  const test = useToolTest(props.id);
  const agentChoice = useAgentToolsChoice();
  const stepsRef = useRef<HTMLElement>(null);
  const seen = useSeenAt(state.setup.data);

  const setup = state.setup;
  const data = setup.data;
  const client = props.id ? data?.found.clients.find((c) => c.id === props.id) : undefined;

  if (!client) {
    if (setup.phase === "loading" || (data?.scanning && !data.scanned_at)) {
      return (
        <>
          <PageHead title={t("title")} />
          <StatePane kind="loading" title={t("loading")} />
        </>
      );
    }
    if (!data) {
      return (
        <>
          <PageHead title={t("title")} />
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
        <PageHead title={t("title")} />
        <StatePane
          kind="empty"
          title={props.id ? t("notFound", { id: props.id }) : t("notFoundUnnamed")}
          primary={{ label: t("back"), href: "#/tools" }}
        />
      </>
    );
  }

  const name = client.name;
  const status = toolState(client, isUnchecked(client) && client.installed);
  const chip = toolStateChip(status);
  const remote = !onThisMachine(host.address);
  const where = remote ? t("placePluxy") : t("placeThis");
  const path = client.config ? shownPath(client.config, p.on) : "";
  const stale = Boolean(data?.scanned_at) && (setup.phase === "failed" || Boolean(state.scanError));
  const noAccount = state.accounts.phase === "ready" && state.accounts.data?.accounts.length === 0;
  const byPluxy = client.connected_by_pluxy === true;
  const canCoreConnect = Boolean(client.can_connect || byPluxy);
  const canConnect = Boolean(
    byPluxy || (client.can_connect && client.installed && client.state !== "configured"),
  );
  const hasSteps = hasPasteText(client);
  const appOnly = !hasSteps && !canCoreConnect;
  const chosenModel = pickedModel ?? pasteModel;
  const connectInCallout = status === "needs-update" && canConnect;

  const onConnectDone = (next: RowNote) => {
    setNote(next);
    if (next.tone === "danger" && next.reason) setLastConnectReason(next.reason);
    else if (next.tone === "ok") setLastConnectReason(undefined);
    if (next.tone === "ok" && next.verb === "connect") setPickedModel(undefined);
  };

  const onConnectChanged = () => {
    setup.reload();
  };

  const modelChanged = byPluxy && pickedModel !== undefined && pickedModel !== configuredModel;
  const connectButtons = (
    <ConnectButtons
      client={client}
      model={chosenModel}
      agentTools={canConnect ? choiceFor(client, agentChoice) : undefined}
      changed={modelChanged}
      primary={!byPluxy || status === "needs-update" || modelChanged}
      dangerDisconnect
      onDone={onConnectDone}
      onChanged={onConnectChanged}
    />
  );

  const scrollToSteps = () => {
    stepsRef.current?.scrollIntoView?.({ behavior: "smooth" });
  };

  const showActions = !appOnly && ((canConnect && !connectInCallout) || status === "configured");
  const testButton = status === "configured" && (
    <Button
      variant={byPluxy ? "secondary" : "primary"}
      icon="zap"
      busy={test.busy}
      onClick={() => void test.run()}
    >
      {t("sendTest")}
    </Button>
  );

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
          {t("noAccount")} <a href="#/add-account">{t("addAccount")}</a>
        </Notice>
      )}
      {stale && <StaleNotice at={seen} error={p.text(state.scanError ?? setup.error)} onRetry={state.scan} />}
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
              <span>{remote ? t("onPluxyComputer") : t("onThisComputer")}</span>
            </span>
            {path && (
              <span class="tool-hero-path" title={path}>
                <Icon name="file" size={14} />
                <span class="mono">{path}</span>
              </span>
            )}
          </p>
        </div>
        {showActions && (
          <div class="tool-actions" data-part="tool-actions">
            {testButton}
            {canConnect && !connectInCallout && connectButtons}
          </div>
        )}
      </header>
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
        scanBusy={state.scanBusy}
        onScan={() => void state.scan()}
        onScrollSteps={scrollToSteps}
        connectActions={connectInCallout ? connectButtons : undefined}
      />
      {note && <NoteLine note={note} />}
      {test.outcome && <TestLine outcome={test.outcome} tool={name} />}
      {canCoreConnect && (
        <ChangesSection
          client={client}
          tool={name}
          model={pickedModel}
          onModel={setPickedModel}
          onPasteModel={(m) => {
            setPasteModel(m);
            if (pickedModel === undefined) setConfiguredModel(m);
          }}
        />
      )}
      <AgentToolsSection
        client={client}
        choice={canConnect ? agentChoice : undefined}
        onDone={setAgentNote}
        onChanged={onConnectChanged}
      >
        {agentNote && <NoteLine note={agentNote} />}
      </AgentToolsSection>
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
  const local = id ? props.options?.localPage?.(id) : undefined;
  if (local !== undefined) return <Fragment key={id}>{local}</Fragment>;
  return <ToolView key={id} id={id} />;
}

export const toolPage = (options?: ToolPageOptions): PageDef => ({
  id: "tool",
  under: "tools",
  title: t("title"),
  addresses: ["tools/"],
  render: () => <ToolPage options={options} />,
});
