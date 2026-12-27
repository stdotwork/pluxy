import { useCallback, useEffect, useState } from "preact/hooks";
import { CopyButton } from "../../ui/kit/pages/copyButton";
import { SettingRow } from "../../ui/kit/parts";
import { strings } from "../../ui/kit/strings";
import { Button, Notice, usePoll } from "../../ui/kit/ui";
import {
  type TailscaleAction,
  type TailscaleNext,
  type TailscaleProblem,
  type TailscaleStatus,
  tailscaleActionPreview,
  tailscaleActionRun,
  tailscaleProblemOf,
  tailscaleStatus,
} from "./host";

const t = strings("tailscaleSetup", {
  tailscale: "Tailscale on this computer",
  before: "What pluxy will do:",
  runs: "It runs:",
  cancel: "Cancel",
  signIn: "Sign in",
});

const RECHECK_MS = 5000;

interface Plan {
  action: TailscaleAction;
  label: string;
  id: string;
  steps: string[];
  commands: string[];
}

function useTailscaleAction(done: (status?: TailscaleStatus) => void) {
  const [plan, setPlan] = useState<Plan>();
  const [problem, setProblem] = useState<TailscaleProblem>();
  const [busy, setBusy] = useState(false);
  const run = async (action: TailscaleAction, id: string) => {
    setPlan(undefined);
    setBusy(true);
    let status: TailscaleStatus | undefined;
    try {
      status = await tailscaleActionRun(action, id);
    } catch (e) {
      setProblem(tailscaleProblemOf(e));
    } finally {
      setBusy(false);
      done(status);
    }
  };
  const start = async (next: Extract<TailscaleNext, { kind: "action" }>) => {
    setProblem(undefined);
    setPlan(undefined);
    setBusy(true);
    let preview: Awaited<ReturnType<typeof tailscaleActionPreview>>;
    try {
      preview = await tailscaleActionPreview(next.action);
    } catch (e) {
      setBusy(false);
      setProblem(tailscaleProblemOf(e));
      return;
    }
    setBusy(false);
    if (preview.problem) return setProblem(preview.problem);
    if (!preview.plan) return done();
    if (!next.consent) return run(next.action, preview.plan);
    setPlan({
      action: next.action,
      label: next.label,
      id: preview.plan,
      steps: preview.steps,
      commands: preview.commands,
    });
  };
  return {
    plan,
    problem,
    busy,
    start,
    confirm: () => plan && run(plan.action, plan.id),
    cancel: () => setPlan(undefined),
  };
}

type Actions = ReturnType<typeof useTailscaleAction>;

const nextOf = (status: TailscaleStatus): TailscaleNext | undefined =>
  status.login_url ? { kind: "link", label: t("signIn"), url: status.login_url } : status.next;

function NextControl(props: { next: TailscaleNext; actions: Actions; refresh: () => void }) {
  const { next } = props;
  switch (next.kind) {
    case "link":
      return (
        <a
          class="btn"
          data-part="button"
          data-variant="quiet"
          href={next.url}
          target="_blank"
          rel="noreferrer"
        >
          {next.label}
        </a>
      );
    case "command":
      return <CopyButton value={next.command} name={next.label} />;
    case "refresh":
      return <Button onClick={props.refresh}>{next.label}</Button>;
    case "action":
      return props.actions.plan ? null : (
        <Button busy={props.actions.busy} onClick={() => props.actions.start(next)}>
          {next.label}
        </Button>
      );
    default: {
      const _exhaustive: never = next;
      return _exhaustive;
    }
  }
}

function Command(props: { next?: TailscaleNext }) {
  return props.next?.kind === "command" ? (
    <code class="mono tailscale-command">{props.next.command}</code>
  ) : null;
}

function ProblemNotice(props: {
  problem: TailscaleProblem;
  tone: "warn" | "danger";
  actions: Actions;
  refresh: () => void;
}) {
  const { problem } = props;
  return (
    <Notice tone={props.tone}>
      <span class="tailscale-problem">
        <span>{problem.message}</span>
        <Command next={problem.next} />
        {problem.next && <NextControl next={problem.next} actions={props.actions} refresh={props.refresh} />}
      </span>
    </Notice>
  );
}

function PlanConfirm(props: { plan: Plan; actions: Actions }) {
  const { plan } = props;
  return (
    <section class="setting-piece tailscale-plan" aria-label={plan.label}>
      <p>{t("before")}</p>
      <ol>
        {plan.steps.map((s) => (
          <li key={s}>{s}</li>
        ))}
      </ol>
      {plan.commands.length > 0 && (
        <>
          <p class="tailscale-quiet">{t("runs")}</p>
          {plan.commands.map((c) => (
            <code key={c} class="mono tailscale-command">
              {c}
            </code>
          ))}
        </>
      )}
      <div class="actions">
        <Button variant="primary" onClick={props.actions.confirm}>
          {plan.label}
        </Button>
        <Button onClick={props.actions.cancel}>{t("cancel")}</Button>
      </div>
    </section>
  );
}

function useStatus() {
  const [status, setStatus] = useState<TailscaleStatus>();
  const [login, setLogin] = useState<TailscaleStatus>();
  const load = useCallback(
    () =>
      tailscaleStatus().then(
        (next) => {
          if (next.state !== "logged_out" || next.login_url) setLogin(undefined);
          setStatus(next);
        },
        () => setStatus(undefined),
      ),
    [],
  );
  usePoll(load, RECHECK_MS);
  useEffect(() => {
    load();
  }, [load]);
  return { status: login ?? status, load, setLogin };
}

export function TailscaleSetup(props: { refresh: () => void }) {
  const { status: shown, load, setLogin } = useStatus();
  const refresh = () => {
    load();
    props.refresh();
  };
  const actions = useTailscaleAction((result) => {
    if (result?.login_url) setLogin(result);
    refresh();
  });
  const next = shown && shown.state !== "running" ? nextOf(shown) : undefined;
  if (!shown || (!next && !actions.plan && !actions.problem)) return null;
  return (
    <>
      {next && (
        <SettingRow name={t("tailscale")} note={shown.message}>
          <NextControl next={next} actions={actions} refresh={refresh} />
        </SettingRow>
      )}
      {next?.kind === "command" && (
        <div class="setting-piece">
          <Command next={next} />
        </div>
      )}
      {actions.plan && <PlanConfirm plan={actions.plan} actions={actions} />}
      {actions.problem && (
        <ProblemNotice problem={actions.problem} tone="danger" actions={actions} refresh={refresh} />
      )}
    </>
  );
}
