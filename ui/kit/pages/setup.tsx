import type { ComponentChildren } from "preact";
import { useContext, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { problem, runningExtensions, type SetupClient } from "../api";
import { Button } from "../base";
import { Focus, FocusedContext } from "../focus";
import { Icon } from "../icons";
import { ProviderMark, providerName, StatePane, tryAgainWord } from "../parts";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { Notice, useKit, useLoad } from "../ui";
import {
  type Choices,
  canServe,
  connectedTools,
  isSkippable,
  onThisMachine,
  type Results,
  resumeStep,
  runningKinds,
  type SetupFacts,
  type StepId,
  stepDone,
  stepSkipped,
  stepsFor,
} from "./setup.helpers";
import { AccountsStep } from "./setupAccounts";
import { DoneStep } from "./setupDone";
import { FoundStep } from "./setupFound";
import { InstallStep } from "./setupInstall";
import { forgetLater, rememberLater } from "./setupLater";
import { type SetupNav, type SetupState, SetupStateContext } from "./setupStep";
import { SwitchStep } from "./setupSwitch";
import { ToolsStep } from "./setupTools";
import { ToolMark, type ToolsOptions, useToolsState } from "./tools";

const t = strings("setup", {
  title: "Set up pluxy",
  titleLater: "Setup",
  loading: "Checking what pluxy already has…",
  failed: "Could not read setup.",
  steps: "Setup steps",
  "rail.found": "Found",
  "rail.switch": "CLIProxyAPI",
  "rail.install": "Install",
  "rail.accounts": "Accounts",
  "rail.tools": "Tools",
  "rail.done": "Done",
  stepOf: "Step {n} of {count}",
  done: "done",
  skipped: "skipped",
  finishLater: "Finish later",
  trail: "So far",
  "trail.here": "This computer",
  "trail.there": "The computer pluxy runs on",
  "trail.connected": "connected",
  "trail.accounts": { one: "{count} working account", other: "{count} working accounts" },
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
  before?: string[];
}

const STEP_VIEWS: Record<StepId, (props: { nav: SetupNav; options?: SetupOptions }) => ComponentChildren> = {
  found: FoundStep,
  switch: SwitchStep,
  install: InstallStep,
  accounts: AccountsStep,
  tools: ToolsStep,
  done: DoneStep,
};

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
      <p class="setup-rail-count">
        {t("stepOf", { n, count })}
        <span class="setup-rail-now" aria-hidden="true">
          {t(`rail.${props.at}`)}
        </span>
      </p>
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

function hostOf(address?: string): string | undefined {
  if (!address) return undefined;
  try {
    return new URL(address).host;
  } catch {
    return undefined;
  }
}

function Trail(props: { state: SetupState; address?: string }) {
  const { setup, remote, accounts, running } = props.state;
  const tools = setup.found.clients.filter((c) => c.installed);
  const kinds = runningKinds(setup, props.state.results, props.state.packages);
  const where = remote ? (hostOf(props.address) ?? t("trail.there")) : t("trail.here");
  return (
    <ul class="setup-trail" data-part="setup-trail" aria-label={t("trail")}>
      <li class="setup-trail-item" data-kind="machine">
        <Icon name={remote ? "server" : "computer"} size={14} />
        <span>{where}</span>
      </li>
      {tools.map((client) => {
        const on = client.state === "configured";
        return (
          <li key={client.id} class="setup-trail-item" data-kind="tool" data-on={on ? "" : undefined}>
            <ToolMark id={client.id} name={client.name} />
            <span>{client.name}</span>
            {on && (
              <span class="setup-trail-tick" title={t("trail.connected")}>
                <Icon name="check" size={10} />
                <span class="sr-only"> ({t("trail.connected")})</span>
              </span>
            )}
          </li>
        );
      })}
      {kinds.map((kind) => {
        const count = accounts.filter((a) => a.extension === kind.id && canServe(a, running)).length;
        return (
          <li
            key={kind.id}
            class="setup-trail-item"
            data-kind="provider"
            data-on={count > 0 ? "" : undefined}
          >
            <ProviderMark extension={kind.id} size="small" />
            <span>{kind.title ?? providerName(kind.id)}</span>
            {count > 0 && (
              <span class="setup-trail-count">
                <span aria-hidden="true">{count}</span>
                <span class="sr-only"> ({t("trail.accounts", { count })})</span>
              </span>
            )}
          </li>
        );
      })}
    </ul>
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
  const tools = useToolsState({ lookAgain: true });
  const { setup: loaded, accounts } = tools;
  const packages = useLoad(api.packages);
  const status = useLoad(api.status);
  const setup = loaded.data;
  const accountList = accounts.data?.accounts;
  const running = useMemo(() => runningExtensions(status.data), [status.data]);
  const [choices, setChoices] = useState<Choices>({});
  const [results, setResults] = useState<Results>({});
  const [added, setAdded] = useState<string>();
  const [at, setAt] = useState<StepId>();
  const [moved, setMoved] = useState(false);
  const [finishing, setFinishing] = useState(false);
  const [switchBusy, setSwitchBusy] = useState(false);
  const [problemText, setProblemText] = useState<string>();
  const remote = options?.isRemote ?? !onThisMachine(host.address);

  useEffect(() => {
    const again = () => {
      if (document.visibilityState !== "visible") return;
      accounts.reload();
      status.reload();
      packages.reload();
      void tools.scan();
    };
    window.addEventListener("focus", again);
    document.addEventListener("visibilitychange", again);
    return () => {
      window.removeEventListener("focus", again);
      document.removeEventListener("visibilitychange", again);
    };
  }, [accounts.reload, status.reload, packages.reload, tools.scan]);

  const firstRun = setup?.first_run;
  useEffect(() => {
    if (firstRun !== undefined) kit.setupFirstRun?.(firstRun);
  }, [firstRun]);

  const connected = connectedTools(setup, options?.extraTools);
  const facts: SetupFacts | undefined =
    setup && accountList
      ? {
          setup,
          accounts: accountList,
          running,
          results,
          packages: packages.data?.packages,
          tools: connected,
        }
      : undefined;
  const ready =
    facts && (status.data || status.phase === "failed") && (packages.data || packages.phase === "failed");
  const started = useRef(false);
  useEffect(() => {
    if (started.current || !ready || !facts) return;
    started.current = true;
    setAt(resumeStep(facts));
  }, [ready]);

  const reload = () => {
    loaded.reload();
    accounts.reload();
    packages.reload();
    status.reload();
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
    const open =
      facts && stepsFor(facts.setup).some((s) => s !== "found" && s !== "done" && !stepDone(s, facts));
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
  const current: StepId = steps.includes(at) ? at : "found";
  const index = steps.indexOf(current);
  const go = (step: StepId) => {
    setProblemText(undefined);
    setMoved(true);
    setAt(step);
  };
  const nav: SetupNav = {
    moved,
    next: () => go(steps[index + 1] ?? current),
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

  const state: SetupState = {
    setup,
    accounts: accountList,
    packages: packages.data?.packages,
    running,
    remote,
    tools,
    connected,
    choices,
    setChoices: (update) => setChoices(update),
    results,
    setResults: (r) => {
      setResults(r);
      reload();
      extensionsChanged();
    },
    added,
    setAdded: (id) => {
      setAdded(id);
      accounts.reload();
      loaded.reload();
    },
    reload,
    finishing,
    switchBusy,
    setSwitchBusy,
    later:
      setup.first_run && current !== "done" ? (
        <Button size="small" variant="ghost" disabled={finishing || switchBusy} onClick={() => finish()}>
          {t("finishLater")}
        </Button>
      ) : undefined,
  };
  const trailed = current === "install" || current === "accounts" || current === "tools";

  const View = STEP_VIEWS[current];
  const rail = (
    <div class="focus-above setup-top">
      <h1 class="sr-only" data-part="page-title" tabIndex={-1}>
        {setup.first_run ? t("title") : t("titleLater")}
      </h1>
      <Rail
        steps={steps}
        at={current}
        facts={facts}
        before={options?.before ?? []}
        disabled={switchBusy}
        onGo={go}
      />
    </div>
  );
  return (
    <SetupStateContext.Provider value={state}>
      <Frame focused={focused} rail={rail}>
        {trailed && <Trail state={state} address={host.address} />}
        <div class="setup-turn" key={current}>
          {problemText && <Notice tone="danger">{problemText}</Notice>}
          <View nav={nav} options={options} />
        </div>
      </Frame>
    </SetupStateContext.Provider>
  );
}

export const setupPage = (options?: SetupOptions): PageDef => ({
  id: "setup",
  title: t("titleLater"),
  render: () => <SetupPage options={options} />,
});
