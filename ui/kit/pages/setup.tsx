import type { ComponentChildren } from "preact";
import { useContext, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { problem, runningExtensions, type SetupClient } from "../api";
import { LINK_CHANGED } from "../api/devices";
import { Focus, FocusedContext } from "../focus";
import { Icon } from "../icons";
import { StatePane, tryAgainWord } from "../parts";
import { strings } from "../strings";
import { Notice, useCoreEvents, useKit, useLoad } from "../ui";
import {
  connectedTools,
  isSkippable,
  isStep,
  onThisMachine,
  resumeStep,
  type SetupFacts,
  type StepId,
  stepDone,
  stepSkipped,
  stepsFor,
  usedAccounts,
} from "./setup.helpers";
import { AccountsStep, LinkStep } from "./setupAccounts";
import { SETUP_LINK } from "./setupChoice";
import { type AccountProof, DoneStep } from "./setupDone";
import { forgetLater, rememberLater } from "./setupLater";
import { SetupPicture } from "./setupPicture";
import { type Proofs, proofKey } from "./setupProof";
import { type SetupNav, type SetupState, SetupStateContext } from "./setupStep";
import { SwitchStep } from "./setupSwitch";
import { ToolsStep } from "./setupTools";
import { pageTitle } from "./titles";
import { type ToolsOptions, useToolsState } from "./tools";

const t = strings("setup", {
  title: "Set up pluxy",
  loading: "Checking what pluxy already has…",
  failed: "Could not read setup.",
  steps: "Setup steps",
  "rail.switch": "CLIProxyAPI",
  "rail.accounts": "Accounts",
  "rail.tools": "Tools",
  "rail.done": "Done",
  stepOf: "Step {n} of {count}",
  done: "done",
  skipped: "skipped",
  finishFailed: "Could not finish setup: {error}.",
  skipFailed: "Could not skip this step: {error}.",
});

export interface SetupOptions {
  toolAction?: ToolsOptions["toolAction"];
  toolConnectable?: ToolsOptions["toolConnectable"];
  extraTools?: SetupClient[];
  isRemote?: boolean;
  localPages?: ToolsOptions["localPages"];
  onRefresh?: () => void;
  notes?: ToolsOptions["notes"];
  onFinish?: () => void;
  keepRunning?: () => ComponentChildren;
  before?: string[];
}

const STEP_VIEWS: Record<StepId, (props: { nav: SetupNav; options?: SetupOptions }) => ComponentChildren> = {
  switch: SwitchStep,
  accounts: AccountsStep,
  tools: ToolsStep,
  done: DoneStep,
};

const STEP_IN_HISTORY = "setupStep";

const ACCOUNT_EVENTS = ["account.changed", "package.changed", "config.changed", "core.started"];

type Screen = StepId | "link";

function stepInHistory(): Screen | undefined {
  const step: unknown = history.state?.[STEP_IN_HISTORY];
  return isStep(step) || step === "link" ? step : location.hash === SETUP_LINK ? "link" : undefined;
}

function Rail(props: {
  steps: StepId[];
  at: StepId;
  facts: SetupFacts;
  before: string[];
  disabled: boolean;
  onGo: (step: StepId) => void;
}) {
  const n = props.before.length + props.steps.indexOf(props.at) + 1;
  const count = props.before.length + props.steps.length;
  return (
    <nav
      class="setup-rail"
      data-part="setup-rail"
      aria-label={t("steps")}
      style={{ "--setup-progress": String((n - 1) / Math.max(1, count - 1)) }}
    >
      <p class="sr-only">{t("stepOf", { n, count })}</p>
      <ol>
        {props.before.map((label) => (
          <li key={label} data-state="done">
            <span class="setup-rail-item">
              <span class="setup-rail-mark" aria-hidden="true">
                <Icon name="check" size={10} />
              </span>
              <span class="setup-rail-label">
                {label}
                <span class="sr-only"> ({t("done")})</span>
              </span>
            </span>
          </li>
        ))}
        {props.steps.map((step) => {
          const done = step !== "done" && stepDone(step, props.facts);
          const skipped = !done && stepSkipped(step, props.facts.setup);
          const state = step === props.at ? "now" : done ? "done" : skipped ? "skipped" : "todo";
          return (
            <li key={step} data-state={state} data-step={step}>
              <button
                type="button"
                class="setup-rail-item"
                aria-current={step === props.at ? "step" : undefined}
                disabled={props.disabled}
                onClick={() => props.onGo(step)}
              >
                <span class="setup-rail-mark" aria-hidden="true">
                  {done && step !== props.at && <Icon name="check" size={10} />}
                </span>
                <span class="setup-rail-label">
                  {t(`rail.${step}`)}
                  {done && <span class="sr-only"> ({t("done")})</span>}
                  {skipped && <span class="sr-only"> ({t("skipped")})</span>}
                </span>
              </button>
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

function Frame(props: { focused: boolean; rail: ComponentChildren; children: ComponentChildren }) {
  if (props.focused) {
    return (
      <Focus part="setup-focus" width="wide" above={props.rail}>
        {props.children}
      </Focus>
    );
  }
  return (
    <div class="focus-stage setup-flow" data-width="wide" data-part="setup-flow">
      {props.rail}
      <div class="focus-unit">
        <div class="focus-card" data-part="focus-card">
          {props.children}
        </div>
      </div>
    </div>
  );
}

export function SetupPage(props: { options?: SetupOptions }) {
  const kit = useKit();
  const { api, host, unauthorized, extensionsChanged } = kit;
  const focused = useContext(FocusedContext);
  const options = props.options;
  const tools = useToolsState();
  const { setup: loaded, accounts } = tools;
  const packages = useLoad("packages", api.packages);
  const status = useLoad("status", api.status);
  const models = useLoad("models", api.servedModels);
  const link = useLoad("link", api.linkStatus);
  useCoreEvents([LINK_CHANGED], link.reload);
  const setup = loaded.data;
  const accountList = accounts.data?.accounts;
  const running = useMemo(() => runningExtensions(status.data), [status.data]);
  const used = useMemo(() => usedAccounts(models.data?.models), [models.data]);
  const [added, setAdded] = useState<string>();
  const [at, setAt] = useState<Screen>();
  const [moved, setMoved] = useState(false);
  const [finishing, setFinishing] = useState(false);
  const [switchBusy, setSwitchBusy] = useState(false);
  const [problemText, setProblemText] = useState<string>();
  const checkTools = useRef(false);
  const requestedTools = useRef<SetupClient[]>([]);
  const [proofs, setProofs] = useState<Proofs>({});
  const [accountProofs, setAccountProofs] = useState(() => new Map<string, AccountProof>());
  const remote = options?.isRemote ?? !onThisMachine(host.address);

  const readAccounts = () => {
    accounts.reload();
    status.reload();
    packages.reload();
    models.reload();
  };
  useCoreEvents(ACCOUNT_EVENTS, readAccounts);
  useEffect(() => {
    const again = () => {
      if (document.visibilityState === "visible") readAccounts();
    };
    window.addEventListener("focus", again);
    document.addEventListener("visibilitychange", again);
    return () => {
      window.removeEventListener("focus", again);
      document.removeEventListener("visibilitychange", again);
    };
  }, [accounts.reload, status.reload, packages.reload, models.reload]);

  const firstRun = setup?.first_run;
  useEffect(() => {
    if (firstRun !== undefined) kit.setupFirstRun?.(firstRun);
  }, [firstRun]);

  const connected = connectedTools(setup, options?.extraTools);
  const facts: SetupFacts | undefined =
    setup && accountList ? { setup, accounts: accountList, running, used, tools: connected } : undefined;
  const ready = facts && [status, packages, models].every((load) => load.data || load.phase === "failed");
  const started = useRef(false);
  useEffect(() => {
    if (started.current || !ready || !facts) return;
    const saved = stepInHistory();
    let step = saved ?? resumeStep(facts);
    if (!saved && step === "accounts" && facts.accounts.length === 0) {
      if (link.phase === "loading") return;
      if (link.data?.state === "waiting" || link.data?.state === "linked") step = "link";
    }
    started.current = true;
    history.replaceState({ [STEP_IN_HISTORY]: step }, "");
    setAt(step);
  }, [ready, link.phase]);
  useEffect(() => {
    const travelled = () => {
      const step = stepInHistory();
      if (!step) return;
      if (switchBusy) {
        history.pushState({ [STEP_IN_HISTORY]: at }, "");
        return;
      }
      setProblemText(undefined);
      setMoved(true);
      setAt(step);
    };
    window.addEventListener("popstate", travelled);
    return () => window.removeEventListener("popstate", travelled);
  }, [switchBusy, at]);

  const reload = () => {
    loaded.reload();
    readAccounts();
  };

  const finish = async () => {
    if (finishing) return;
    setFinishing(true);
    setProblemText(undefined);
    const r = await api.finishSetup();
    setFinishing(false);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) return setProblemText(t("finishFailed", { error: why.replace(/\.$/, "") }));
    const open = facts && stepsFor(facts.setup).some((s) => isSkippable(s) && !stepDone(s, facts));
    if (open) rememberLater(host);
    else forgetLater(host);
    options?.onFinish?.();
    kit.setupFinished?.();
    location.hash = "#/";
    kit.setupFirstRun?.(false);
  };

  if (!setup || !accountList || !facts || !at) {
    const failed = (loaded.phase === "failed" && !setup) || (accounts.phase === "failed" && !accountList);
    const retry = () => {
      setMoved(true);
      reload();
    };
    const pane = failed ? (
      <StatePane
        kind="failed"
        title={t("failed")}
        details={loaded.error ?? accounts.error}
        primary={{ label: tryAgainWord(), onClick: retry }}
      />
    ) : (
      <StatePane kind="loading" title={t("loading")} />
    );
    return (
      <Frame focused={focused} rail={null}>
        <h1 class="sr-only" data-part="page-title" tabIndex={-1}>
          {t("title")}
        </h1>
        {pane}
      </Frame>
    );
  }

  const steps = stepsFor(setup);
  const current: StepId = at === "link" ? "accounts" : steps.includes(at) ? at : resumeStep(facts);
  const index = steps.indexOf(current);
  const go = (step: StepId) => {
    setProblemText(undefined);
    setMoved(true);
    if (at === "link" || step !== current)
      history.pushState({ [STEP_IN_HISTORY]: step }, "", at === "link" ? "#/setup" : undefined);
    setAt(step);
  };
  const nav: SetupNav = {
    moved,
    next: () => {
      checkTools.current = current === "tools";
      if (checkTools.current && !connected.some((c) => proofs[proofKey(c)]?.phase === "sending")) {
        requestedTools.current = connected;
        setProofs({});
      }
      go(steps[index + 1] ?? current);
    },
    back: index > 0 ? () => go(steps[index - 1] ?? current) : undefined,
    skip: async () => {
      if (!isSkippable(current)) return;
      setProblemText(undefined);
      const r = await api.skipSetupStep(current);
      if (r.status === 401) return unauthorized();
      const why = problem(r);
      if (why !== undefined && r.status !== 404) {
        setProblemText(t("skipFailed", { error: why.replace(/\.$/, "") }));
        return;
      }
      loaded.reload();
      go(steps[index + 1] ?? current);
    },
    go,
    finish,
  };

  const sources = [accounts, status, models];
  const state: SetupState = {
    setup,
    accounts: accountList,
    link,
    packages: packages.data?.packages,
    running,
    used,
    remote,
    tools,
    connected,
    added,
    setAdded: (id) => {
      setAdded(id);
      reload();
      extensionsChanged();
    },
    reload,
    finishing,
    switchBusy,
    setSwitchBusy,
    models: models.data?.models,
    accountRead: sources.some((r) => r.loading)
      ? "loading"
      : sources.some((r) => r.phase === "failed") || status.data?.safe_mode
        ? "failed"
        : "ready",
    proofs,
    takeToolCheck: () => {
      const requested = checkTools.current;
      checkTools.current = false;
      return requested ? requestedTools.current : [];
    },
    setProof: (tool, next) =>
      setProofs((now) => {
        const proof = next(now[tool]);
        return proof ? { ...now, [tool]: proof } : now;
      }),
    accountProofs,
    setAccountProof: (id, proof) => setAccountProofs((now) => new Map(now).set(id, proof)),
  };

  const View = at === "link" ? LinkStep : STEP_VIEWS[current];
  const rail = (
    <div class="focus-above setup-top">
      <h1 class="sr-only" data-part="page-title" tabIndex={-1}>
        {setup.first_run ? t("title") : pageTitle("setup")}
      </h1>
      <Rail
        steps={steps}
        at={current}
        facts={facts}
        before={options?.before ?? []}
        disabled={switchBusy}
        onGo={go}
      />
      {at !== "link" && current !== "switch" && <SetupPicture at={current} go={go} />}
    </div>
  );
  return (
    <SetupStateContext.Provider value={state}>
      <Frame focused={focused} rail={rail}>
        <div class="setup-turn" key={at} data-joining={at === "link" ? "" : undefined}>
          {problemText && <Notice tone="danger">{problemText}</Notice>}
          <View nav={nav} options={options} />
        </div>
      </Frame>
    </SetupStateContext.Provider>
  );
}
