import { useContext, useMemo, useState } from "preact/hooks";
import { type Account, runningExtensions, type Status } from "../api";
import { Button, LinkButton } from "../base";
import type { Host, Reply } from "../host";
import { Icon } from "../icons";
import { tryAgainWord, useShownAfter } from "../parts";
import { RefreshContext } from "../refresh";
import { strings } from "../strings";
import { BUSY_SHOWS_AFTER_MS, type Kit, useKit, useLoad } from "../ui";
import {
  connectedTools,
  isSkippable,
  type SetupFacts,
  type SkippableStep,
  stepDone,
  stepsFor,
  usedAccounts,
} from "./setup.helpers";

const t = strings("setupLater", {
  title: "Finish setting up pluxy",
  checking: "Checking setup progress…",
  failed: "Could not check setup progress.",
  stale: "Could not refresh. Showing the last known steps.",
  left: { one: "{count} step left.", other: "{count} steps left." },
  "step.switch": "Switch from CLIProxyAPI",
  "step.accounts": "Accounts",
  "step.tools": "Coding tools",
  done: "done",
  todo: "to do",
  resume: "Continue setup",
  hide: "Hide",
});

const PREF = "setup-later";
const OLD_TESTED = " tested";

const about = (host: Host) => host.address ?? "this";

export function rememberLater(host: Host) {
  host.prefs.set(PREF, about(host));
}

export function forgetLater(host: Host) {
  host.prefs.set(PREF, null);
}

export function laterPending(host: Host): boolean {
  const raw = host.prefs.get(PREF);
  return raw === about(host) || raw === `${about(host)}${OLD_TESTED}`;
}

export function stepsLeft(facts: SetupFacts): { step: SkippableStep; done: boolean }[] {
  return stepsFor(facts.setup)
    .filter(isSkippable)
    .map((step) => ({ step, done: stepDone(step, facts) }));
}

const unreachable = (): Reply<never> => ({ status: 0 });

export async function readSetupFacts(api: Kit["api"]): Promise<Reply<SetupFacts>> {
  const [setup, accounts, status, models] = await Promise.all([
    api.setup().catch(unreachable),
    api.accounts().catch(unreachable),
    api.status().catch(unreachable),
    api.servedModels().catch(unreachable),
  ]);
  if ([setup, accounts, status, models].some((r) => r.status === 401)) return { status: 401 };
  if (!setup.body) return { ...setup, body: undefined };
  if (!accounts.body) return { ...accounts, body: undefined };
  if (!status.body) return { ...status, body: undefined };
  return {
    status: 200,
    body: {
      setup: setup.body,
      accounts: accounts.body.accounts,
      running: runningExtensions(status.body),
      used: usedAccounts(models.body?.models),
      tools: connectedTools(setup.body),
    },
  };
}

interface OverviewProgress {
  accounts?: Account[];
  status?: Status;
}

export function SetupLaterCard(props: OverviewProgress) {
  const { host } = useKit();
  const [pending, setPending] = useState(() => laterPending(host));
  if (!pending) return null;
  const hide = () => {
    forgetLater(host);
    setPending(false);
  };
  return <SetupProgress {...props} onHide={hide} />;
}

function SetupProgress(props: OverviewProgress & { onHide: () => void }) {
  const { api } = useKit();
  const hub = useContext(RefreshContext);
  const showLoading = useShownAfter(BUSY_SHOWS_AFTER_MS);
  const progress = useLoad<SetupFacts | null>("setup", async () => {
    const facts = await readSetupFacts(api);
    return facts.status === 404 ? { status: 200, body: null } : facts;
  });
  const steps = useMemo(() => {
    const facts = progress.data;
    if (!facts) return undefined;
    return stepsLeft({
      ...facts,
      accounts: props.accounts ?? facts.accounts,
      running: runningExtensions(props.status) ?? facts.running,
    });
  }, [progress.data, props.accounts, props.status]);
  if (progress.data === null || (progress.phase === "loading" && !showLoading)) return null;
  const left = steps?.filter((s) => !s.done).length;
  if (left === 0) return null;
  const failed = progress.phase === "failed";
  const retry = steps && hub?.state().offered ? hub.refresh : progress.reload;
  return (
    <section class="card setup-later-card" data-part="setup-later" aria-labelledby="setup-later-title">
      <div class="setup-later-text">
        <h2 id="setup-later-title">{t("title")}</h2>
        <p class="muted" role="status">
          {failed && steps && `${t("stale")} `}
          {left !== undefined ? t("left", { count: left }) : t(progress.loading ? "checking" : "failed")}
        </p>
      </div>
      {steps && (
        <ol class="setup-later-steps">
          {steps.map((s, i) => (
            <li key={s.step} data-state={s.done ? "done" : "todo"}>
              <span class="setup-later-mark" aria-hidden="true">
                {s.done ? <Icon name="check" size={12} /> : i + 1}
              </span>
              {t(`step.${s.step}`)}
              <span class="sr-only"> ({s.done ? t("done") : t("todo")})</span>
            </li>
          ))}
        </ol>
      )}
      <div class="actions setup-later-actions">
        {failed && (
          <Button size="small" busy={progress.loading} onClick={retry}>
            {tryAgainWord()}
          </Button>
        )}
        <LinkButton size="small" href="#/setup">
          {t("resume")}
        </LinkButton>
        <Button size="small" variant="ghost" onClick={props.onHide}>
          {t("hide")}
        </Button>
      </div>
    </section>
  );
}
