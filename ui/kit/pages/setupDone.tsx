import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";
import type { Account, QuotaLimit, SetupClient } from "../api";
import { Button } from "../base";
import { Icon, type IconName } from "../icons";
import { accountHref, providerName, requestHref, timeTaken, useNaming } from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { useCoreEvents, useKit } from "../ui";
import {
  CheckedLimits,
  checkSubscriptionQuota,
  checksSubscriptionQuota,
  quotaCheckText,
} from "./accountQuotaCheck";
import { finishedEvent } from "./requestsLive";
import type { SetupOptions } from "./setup";
import { isSkippable, stepDone, stepsFor } from "./setup.helpers";
import { proofState } from "./setupPicture";
import {
  afterRequest,
  needsOwnRequest,
  type Proof,
  type ProofSum,
  proofKey,
  proofOfTest,
} from "./setupProof";
import { type SetupNav, StepScreen, testCost, useSetupState } from "./setupStep";
import { StartWithComputerRow } from "./startWithComputer";
import { testFix } from "./toolFix";
import { toolHref } from "./toolMark";

const t = strings("setupDone", {
  works: "pluxy is working",
  checking: "Checking that it works…",
  almost: "Almost there",
  tryIt: "Try it now or finish setup",
  ready: "pluxy is ready",
  leadWorks: "A real message went through pluxy and came back.",
  leadChecking: "Sending one short message through pluxy.",
  leadWaiting: "To finish without a test, choose Go to Overview.",
  leadNoAccount: "Add an AI account, so pluxy has something to answer with.",
  leadNoTool: "Your account answers. Connect a coding tool to put it to work.",
  left: "Overview reminds you of what is left.",
  waiting: "Open {tool} and send it a message, such as “hi”.",
  waitingModel: "Open {tool} and send it a message using {model}.",
  reopen: "If a tool was already open, close it and open it again so it starts using pluxy.",
  sending: "Sending a short message as {tool}…",
  answered: "{account} answered in {time}, using {model}.",
  toolAnswered: "pluxy tested the settings for {tool}. {account} answered in {time}, using {model}.",
  asked: "{tool} sent its first message. {account} answered in {time}, using {model}.",
  failed: "No answer for {tool}. {message}",
  noReason: "pluxy did not say why.",
  offline: "The panel lost contact with pluxy. Check that pluxy is running, then try again.",
  testNow: "Send a test for me",
  again: "Try again",
  recheck: "Check again",
  see: "See the request",
  settings: "Open {tool}",
  accountSending: "Sending a short message to {account}…",
  accountChecking: "Asking {account} for its limits…",
  accountAnswered: "{account} answered.",
  accountFailed: "{account} did not answer: {word}. {message}",
  noModels: "{account} lists no models, so there is nothing to test it with.",
  signInAgain: "Sign in again",
  openAccount: "Open account",
  home: "Go to Overview",
});

export type AccountProof =
  | { phase: "sending" }
  | { phase: "passed"; ms: number; model: string }
  | { phase: "limits"; limits: QuotaLimit[] }
  | { phase: "failed"; status?: number; code?: string; word: string; message: string }
  | { phase: "no-models" };

function Line(props: {
  state: "waiting" | "sending" | "passed" | "failed";
  part: string;
  children: ComponentChildren;
  action?: ComponentChildren;
}) {
  const icon: Record<typeof props.state, IconName> = {
    waiting: "clock",
    sending: "refresh",
    passed: "check",
    failed: "alert",
  };
  return (
    <div class="proof-line" data-part={props.part} data-state={props.state} role="status">
      <span class="proof-line-icon" aria-hidden="true">
        <Icon name={icon[props.state]} size={14} />
      </span>
      <div class="proof-line-text">{props.children}</div>
      {props.action && <div class="proof-line-action">{props.action}</div>}
    </div>
  );
}

function useProofs(clients: SetupClient[]) {
  const s = useSetupState();
  const { api, unauthorized } = useKit();
  const test = async (client: SetupClient) => {
    const key = proofKey(client);
    const pending: Proof = { phase: "sending" };
    s.setProof(key, () => pending);
    const r = await api.testClient(client.id);
    if (r.status === 401) return unauthorized();
    const result = r.body?.result;
    const changed =
      result &&
      ((client.key_id && result.key_id && client.key_id !== result.key_id) ||
        (client.model && result.model && client.model !== result.model));
    if (changed) void s.tools.scan();
    s.setProof(key, (now) => {
      if (now !== pending) return now;
      if (changed) return { phase: "waiting" };
      return result
        ? proofOfTest(result)
        : { phase: "failed", status: r.status, message: r.error?.message ?? "" };
    });
  };
  useCoreEvents(["request.finished"], (signal) => {
    const e = signal.kind === "event" ? finishedEvent(signal.event) : undefined;
    if (!e?.key_id) return;
    const keyed = clients.filter((c) => c.key_id === e.key_id);
    const exact = keyed.filter((c) => c.model === e.model);
    const matches = exact.length ? exact : keyed.filter((c) => !c.model);
    const client = matches.length === 1 && matches[0];
    if (client) s.setProof(proofKey(client), (now) => afterRequest(now, e, client.model));
  });
  const queue = useRef<string[]>([]);
  const ids = clients.map(proofKey);
  useLayoutEffect(() => {
    queue.current = s.takeToolCheck().map(proofKey);
  }, []);
  useLayoutEffect(() => {
    if (!queue.current.length) return;
    queue.current = queue.current.filter((id) => ids.includes(id));
    if (ids.some((id) => s.proofs[id]?.phase === "sending")) return;
    for (const client of clients) {
      const key = proofKey(client);
      if (s.proofs[key] || !queue.current.includes(key)) continue;
      if (needsOwnRequest(client, s.accounts, s.models)) {
        s.setProof(key, () => ({ phase: "waiting" }));
      } else {
        void test(client);
        return;
      }
    }
    queue.current = [];
  }, [JSON.stringify(ids), s.proofs]);
  return test;
}

function ToolProof(props: { client: SetupClient; proof?: Proof; onTest: () => void }) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const p = usePrivacy();
  const tool = props.client.name;
  const proof = props.proof ?? { phase: "waiting" };
  const busy = s.connected.some((c) => s.proofs[proofKey(c)]?.phase === "sending");
  if (proof.phase === "waiting")
    return (
      <Line
        part="setup-proof"
        state="waiting"
        action={
          <Button size="small" disabled={busy} onClick={props.onTest}>
            {t("testNow")}
          </Button>
        }
      >
        <p>
          {props.client.model
            ? t("waitingModel", { tool, model: props.client.model })
            : t("waiting", { tool })}
        </p>
      </Line>
    );
  if (proof.phase === "sending")
    return (
      <Line part="setup-proof" state="sending">
        <p>{t("sending", { tool })}</p>
      </Line>
    );
  if (proof.phase === "failed") {
    const message = (p.text(proof.message, s.accounts.flatMap(accountIdentities)) ?? "")
      .trim()
      .replace(/[.\s]+$/, "");
    const fix = testFix({ status: proof.status ?? 0, model: proof.model ?? "", error: proof.message }, tool);
    return (
      <Line
        part="setup-proof"
        state="failed"
        action={
          <>
            <a href={toolHref(props.client.id)}>{t("settings", { tool })}</a>
            <Button size="small" disabled={busy} onClick={props.onTest}>
              {t("again")}
            </Button>
          </>
        }
      >
        <p>
          {proof.status === 0
            ? t("offline")
            : t("failed", { tool, message: message ? `${message}.` : t("noReason") })}
        </p>
        {fix && <p class="setup-quiet">{fix}</p>}
      </Line>
    );
  }
  const account = proof.account
    ? naming.byId(proof.account, proof.accountName)
    : providerName(proof.provider);
  return (
    <Line
      part="setup-proof"
      state="passed"
      action={
        <>
          {proof.request && <a href={requestHref(proof.request)}>{t("see")}</a>}
          <Button size="small" disabled={busy} onClick={props.onTest}>
            {t("recheck")}
          </Button>
        </>
      }
    >
      <p>
        {t(proof.own ? "asked" : "toolAnswered", {
          tool,
          account,
          time: timeTaken(proof.ms),
          model: proof.model ?? "",
        })}
      </p>
    </Line>
  );
}

function useAccountProof(account: Account | undefined) {
  const s = useSetupState();
  const { api, unauthorized } = useKit();
  const run = async () => {
    if (!account) return;
    const setProof = (proof: AccountProof) => s.setAccountProof(account.id, proof);
    setProof({ phase: "sending" });
    if (checksSubscriptionQuota(account)) {
      const check = await checkSubscriptionQuota(api, account.id);
      if (check.kind === "unauthorized") return unauthorized();
      setProof(
        check.kind === "quota-checked"
          ? { phase: "limits", limits: check.limits }
          : {
              phase: "failed",
              status: check.status,
              code: check.code,
              word:
                check.code === "permission"
                  ? quotaCheckText("denied")
                  : failureWord(check.code, check.status),
              message: check.message,
            },
      );
      return;
    }
    const r = await api.testAccount(account.id);
    if (r.status === 401) return unauthorized();
    if (r.status === 422) return setProof({ phase: "no-models" });
    const result = r.body?.result;
    if (result?.ok)
      return setProof({
        phase: "passed",
        ms: result.latency_ms,
        model: result.served_model || result.model,
      });
    const error = result?.error ?? r.error;
    const status = result ? (result.error?.status ?? undefined) : r.status;
    setProof({
      phase: "failed",
      status,
      code: error?.code,
      word: failureWord(error?.code, status),
      message: error?.message ?? "",
    });
  };
  return run;
}

function AccountLine(props: { account: Account; onTest: () => void }) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const p = usePrivacy();
  const account = naming.of(props.account);
  const proof = s.accountProofs.get(props.account.id);
  if (!proof) {
    const quota = checksSubscriptionQuota(props.account);
    return (
      <Line
        part="setup-proof"
        state="waiting"
        action={
          <Button size="small" onClick={props.onTest}>
            {quota ? quotaCheckText("check") : t("testNow")}
          </Button>
        }
      >
        <p>{account}</p>
      </Line>
    );
  }
  const again = (
    <Button size="small" onClick={props.onTest}>
      {t("again")}
    </Button>
  );
  if (proof.phase === "sending")
    return (
      <Line part="setup-proof" state="sending">
        <p>{t(checksSubscriptionQuota(props.account) ? "accountChecking" : "accountSending", { account })}</p>
      </Line>
    );
  const open = <a href={accountHref(props.account.id)}>{t("openAccount")}</a>;
  if (proof.phase === "no-models")
    return (
      <Line
        part="setup-proof"
        state="failed"
        action={
          <>
            {open}
            {again}
          </>
        }
      >
        <p>{t("noModels", { account })}</p>
      </Line>
    );
  if (proof.phase === "failed") {
    const signIn = (proof.code === "auth" || proof.code === "permission") && props.account.source === "login";
    return (
      <Line
        part="setup-proof"
        state="failed"
        action={
          <>
            {signIn ? <a href={accountHref(props.account.id, "sign-in")}>{t("signInAgain")}</a> : open}
            {again}
          </>
        }
      >
        <p>
          {proof.status === 0
            ? t("offline")
            : t("accountFailed", {
                account,
                word: proof.word,
                message: p.text(proof.message, accountIdentities(props.account)) ?? "",
              })}
        </p>
      </Line>
    );
  }
  return (
    <Line part="setup-proof" state="passed">
      <p>
        {proof.phase === "limits"
          ? t("accountAnswered", { account })
          : t("answered", { account, time: timeTaken(proof.ms), model: proof.model })}
      </p>
      {proof.phase === "limits" && proof.limits.length > 0 && <CheckedLimits limits={proof.limits} />}
    </Line>
  );
}

export function DoneStep(props: { nav: SetupNav; options?: SetupOptions }) {
  const s = useSetupState();
  const facts = {
    setup: s.setup,
    accounts: s.accounts,
    running: s.running,
    used: s.used,
    tools: s.connected,
  };
  const { tools, single, sum } = proofState(s);
  const test = useProofs(tools);
  const testSingle = useAccountProof(single);
  const title: Record<ProofSum, string> = {
    none: t("almost"),
    sending: t("checking"),
    waiting: t("tryIt"),
    failed: t("almost"),
    passed: tools.length > 0 ? t("works") : t("ready"),
  };
  const lead: Record<ProofSum, string | undefined> = {
    none: t("leadNoAccount"),
    sending: t("leadChecking"),
    waiting: t("leadWaiting"),
    failed: undefined,
    passed: tools.length > 0 ? t("leadWorks") : t("leadNoTool"),
  };
  const left = stepsFor(s.setup).some((step) => isSkippable(step) && !stepDone(step, facts));
  const keep = props.options?.keepRunning?.();
  return (
    <StepScreen
      step="done"
      title={title[sum]}
      lead={lead[sum]}
      nav={props.nav}
      hero={
        sum === "passed"
          ? { icon: "check", tone: "ok" }
          : sum === "failed" || sum === "none"
            ? { icon: "alert", tone: "warn" }
            : undefined
      }
      primary={
        <Button size="small" variant="primary" busy={s.finishing} onClick={() => props.nav.finish()}>
          {t("home")}
        </Button>
      }
    >
      {(tools.length > 0 || (single && !checksSubscriptionQuota(single) && sum !== "passed")) && (
        <p class="setup-quiet">{testCost()}</p>
      )}
      {tools.length > 0 && (
        <div class="proof-lines">
          {tools.map((client) => (
            <ToolProof
              key={client.id}
              client={client}
              proof={s.proofs[proofKey(client)]}
              onTest={() => void test(client)}
            />
          ))}
        </div>
      )}
      {tools.length > 0 && sum !== "sending" && <p class="setup-quiet">{t("reopen")}</p>}
      {single && (
        <div class="proof-lines">
          <AccountLine account={single} onTest={() => void testSingle()} />
        </div>
      )}
      {keep ?? (
        <StartWithComputerRow
          setup
          wrap={(row) => (
            <section class="setup-start" data-part="setup-start">
              {row}
            </section>
          )}
        />
      )}
      {left && <p class="setup-quiet">{t("left")}</p>}
    </StepScreen>
  );
}
