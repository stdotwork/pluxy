import { useState } from "preact/hooks";
import { problem, type QuotaLimit } from "../api";
import { Icon } from "../icons";
import { accountHref, ProviderMark, providerName, timeTaken, useNaming } from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { Button, Notice, Switch, useKit } from "../ui";
import {
  CheckedLimits,
  checkSubscriptionQuota,
  checksSubscriptionQuota,
  quotaCheckText,
} from "./accountQuotaCheck";
import {
  canServe,
  defaultTestAccount,
  joinNames,
  runningKinds,
  type StepId,
  stepDone,
  stepsFor,
} from "./setup.helpers";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";

const t = strings("setupDone", {
  ready: "pluxy is ready",
  notReady: "Almost there",
  leadReady: "Your coding tools can use your accounts through pluxy now.",
  leadNotReady:
    "pluxy cannot take requests until it has a working account. You can finish now and add one from Home.",
  accounts: "Accounts",
  tools: "Coding tools",
  pool: { one: "{count} account", other: "{count} accounts, pooled" },
  noAccounts: "No working account yet",
  noTools: "No tool connected yet. Any tool can still use pluxy: the Tools page shows how.",
  toolsUse: {
    one: "{tools} uses pluxy. Start it again if it is open, so it reads the new settings; its requests then show on Home.",
    other:
      "{tools} use pluxy. Start them again if they are open, so they read the new settings; their requests then show on Home.",
  },
  left: "Not done yet: {steps}. Home shows a reminder on this device until you finish them or hide it.",
  "step.switch": "the switch from CLIProxyAPI",
  "step.install": "installing a kind of AI account",
  "step.accounts": "signing in to an account",
  "step.tools": "connecting a coding tool",
  test: "Send a test message",
  testAgain: "Test again",
  testAbout:
    "Sends one short message through {account}. It counts against that account's limits, and does not show in Requests.",
  quotaAbout: "Reads usage limits for {account} without sending a message.",
  quotaFailed: "Couldn't check quota for {account}. {word}. {message}",
  passed: "It works: {account} answered in {time} using {model}.",
  failed: "{account} did not answer: {word}. {message}",
  noModels: "{account} lists no models, so there is nothing to test it with.",
  signInAgain: "Sign in again",
  updates: "Check extensions for updates once a day",
  updatesAbout: "pluxy also turns off any extension withdrawn for safety.",
  updatesFailed: "Could not change this: {error}.",
  home: "Go to Home",
});

type Outcome =
  | { kind: "passed"; model: string; ms: number }
  | { kind: "quota-checked"; limits: QuotaLimit[] }
  | { kind: "failed"; code?: string; word: string; message: string }
  | { kind: "no-models" };

function TryIt() {
  const s = useSetupState();
  const { api, unauthorized } = useKit();
  const naming = useNaming(s.accounts);
  const p = usePrivacy();
  const [outcome, setOutcome] = useState<Outcome>();
  const account = defaultTestAccount(s.accounts, s.running, s.added);
  if (!account) return null;
  const name = naming.of(account);
  const quotaCheck = checksSubscriptionQuota(account);
  const send = async () => {
    setOutcome(undefined);
    if (quotaCheck) {
      const check = await checkSubscriptionQuota(api, account.id);
      if (check.kind === "unauthorized") return unauthorized();
      if (check.kind === "quota-checked") return setOutcome(check);
      return setOutcome({
        kind: "failed",
        code: check.code,
        word: check.code === "permission" ? quotaCheckText("denied") : failureWord(check.code, check.status),
        message: check.message.replace(/\.$/, ""),
      });
    }
    const r = await api.testAccount(account.id);
    if (r.status === 401) return unauthorized();
    if (r.status === 422) return setOutcome({ kind: "no-models" });
    const result = r.body?.result;
    if (result?.ok) {
      return setOutcome({
        kind: "passed",
        model: result.served_model || result.model,
        ms: result.latency_ms,
      });
    }
    const error = result?.error ?? r.error;
    const status = result ? (result.error?.status ?? undefined) : r.status;
    setOutcome({
      kind: "failed",
      code: error?.code,
      word: failureWord(error?.code, status),
      message: (error?.message ?? "").replace(/\.$/, ""),
    });
  };
  const signIn =
    outcome?.kind === "failed" &&
    (outcome.code === "auth" || (!quotaCheck && outcome.code === "permission")) &&
    account.source === "login";
  return (
    <section class="setup-try" data-part="setup-test" data-state={outcome?.kind ?? "idle"}>
      <div class="setup-try-line">
        <p class="setup-quiet">{t(quotaCheck ? "quotaAbout" : "testAbout", { account: name })}</p>
        <Button onClick={send}>
          {quotaCheck ? quotaCheckText("check") : outcome ? t("testAgain") : t("test")}
        </Button>
      </div>
      {outcome?.kind === "quota-checked" && outcome.limits.length === 0 && (
        <Notice tone="warn">{quotaCheckText("empty")}</Notice>
      )}
      {outcome?.kind === "quota-checked" && outcome.limits.length > 0 && (
        <div class="setup-quota-checked" role="status">
          <p class="setup-passed">
            <Icon name="check" size={14} />
            {quotaCheckText("checked")}
          </p>
          <CheckedLimits limits={outcome.limits} />
        </div>
      )}
      {outcome?.kind === "passed" && (
        <p class="setup-passed" role="status">
          <Icon name="check" size={14} />
          {t("passed", { account: name, time: timeTaken(outcome.ms), model: outcome.model })}
        </p>
      )}
      {outcome?.kind === "failed" && (
        <Notice tone="danger">
          {t(quotaCheck ? "quotaFailed" : "failed", {
            account: name,
            word: outcome.word,
            message: p.text(outcome.message, accountIdentities(account)) ?? "",
          })}
          {signIn && (
            <>
              {" "}
              <a href={accountHref(account.id, "sign-in")}>{t("signInAgain")}</a>
            </>
          )}
        </Notice>
      )}
      {outcome?.kind === "no-models" && <Notice tone="warn">{t("noModels", { account: name })}</Notice>}
    </section>
  );
}

function Updates() {
  const s = useSetupState();
  const { api, unauthorized } = useKit();
  const [on, setOn] = useState(s.setup.update_check ?? false);
  const [error, setError] = useState<string>();
  const change = async (next: boolean) => {
    setOn(next);
    setError(undefined);
    const r = await api.setUpdateCheck(next);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) {
      setOn(!next);
      setError(t("updatesFailed", { error: why.replace(/\.$/, "") }));
    }
  };
  return (
    <section class="setup-option">
      <Switch label={t("updates")} hint={t("updatesAbout")} checked={on} onChange={change} />
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}

export function DoneStep(props: { nav: SetupNav }) {
  const s = useSetupState();
  const facts = {
    setup: s.setup,
    accounts: s.accounts,
    running: s.running,
    results: s.results,
    packages: s.packages,
    tools: s.connected,
  };
  const serving = runningKinds(s.setup, s.results, s.packages)
    .map((kind) => ({
      kind,
      count: s.accounts.filter((a) => a.extension === kind.id && canServe(a, s.running)).length,
    }))
    .filter(({ count }) => count > 0);
  const working = s.accounts.some((a) => canServe(a, s.running));
  const left = stepsFor(s.setup).filter(
    (step): step is Exclude<StepId, "found" | "done"> =>
      step !== "found" && step !== "done" && !stepDone(step, facts),
  );
  const tools = s.connected.map((c) => c.name);
  return (
    <StepScreen
      step="done"
      title={working ? t("ready") : t("notReady")}
      lead={working ? t("leadReady") : t("leadNotReady")}
      nav={props.nav}
      primary={
        <Button variant="primary" busy={s.finishing} onClick={() => props.nav.finish()}>
          {t("home")}
        </Button>
      }
    >
      <section class="setup-summary" aria-label={t("accounts")}>
        <h3>{t("accounts")}</h3>
        {serving.length === 0 ? (
          <p class="setup-quiet">{t("noAccounts")}</p>
        ) : (
          <ul class="setup-summary-list">
            {serving.map(({ kind, count }) => (
              <li key={kind.id}>
                <ProviderMark extension={kind.id} size="small" />
                <span>{kind.title ?? providerName(kind.id)}</span>
                <span class="setup-quiet">{t("pool", { count })}</span>
              </li>
            ))}
          </ul>
        )}
      </section>
      <section class="setup-summary" aria-label={t("tools")}>
        <h3>{t("tools")}</h3>
        <p class={tools.length > 0 ? undefined : "setup-quiet"}>
          {tools.length > 0 ? t("toolsUse", { count: tools.length, tools: joinNames(tools) }) : t("noTools")}
        </p>
      </section>
      {working && <TryIt />}
      <Updates />
      {left.length > 0 && (
        <p class="setup-quiet">{t("left", { steps: joinNames(left.map((step) => t(`step.${step}`))) })}</p>
      )}
    </StepScreen>
  );
}
