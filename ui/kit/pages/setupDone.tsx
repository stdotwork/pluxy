import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";
import type { Account, QuotaLimit, SetupClient } from "../api";
import { Button, CopyButton } from "../base";
import { BrandMark } from "../brand";
import { Icon, type IconName } from "../icons";
import { accountHref, ProviderMark, providerName, requestHref, timeTaken, useNaming } from "../parts";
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
import { defaultTestAccount, isSkippable, stepDone, stepsFor, workingAccounts } from "./setup.helpers";
import { afterRequest, needsOwnRequest, type Proof, type ProofSum, proofOfTest, sumOf } from "./setupProof";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";
import { testFix } from "./toolFix";
import { ToolMark, toolHref } from "./tools";

const t = strings("setupDone", {
  works: "pluxy is working",
  checking: "Checking that it works…",
  almost: "Almost there",
  tryIt: "One last thing: try it",
  ready: "pluxy is ready",
  leadWorks: "A real message went through pluxy and came back.",
  leadChecking: "Sending one short message through pluxy.",
  leadWaiting: "Send your tool any message. The first answer shows here.",
  leadNoAccount: "Add an AI account, so pluxy has something to answer with.",
  leadNoTool: "Your account answers. Connect a coding tool to put it to work.",
  left: "Home reminds you of what is left.",
  map: "What sends requests through pluxy, and what answers them",
  tools: "Your tools",
  accounts: "Your accounts",
  connectTool: "Connect a tool",
  addAccount: "Add an account",
  more: "and {count} more",
  waiting: "Open {tool} and send it a message, such as “hi”.",
  reopen: "If a tool was already open, close it and open it again so it starts using pluxy.",
  sending: "Sending a short message as {tool}…",
  answered: "{account} answered in {time}, using {model}.",
  toolAnswered: "pluxy tested the settings for {tool}. {account} answered in {time}, using {model}.",
  asked: "{tool} sent its first message. {account} answered in {time}, using {model}.",
  failed: "No answer for {tool}. {message}",
  noReason: "pluxy did not say why.",
  testNow: "Send a test for me",
  again: "Try again",
  see: "See the request",
  settings: "Open {tool}",
  accountSending: "Sending a short message to {account}…",
  accountChecking: "Asking {account} for its limits…",
  accountAnswered: "{account} answered.",
  accountFailed: "{account} did not answer: {word}. {message}",
  noModels: "{account} lists no models, so there is nothing to test it with.",
  signInAgain: "Sign in again",
  startHere:
    "After a restart, you’ll need to open pluxy again. To start it automatically, copy this command into a terminal and press Enter.",
  startThere:
    "After the other computer restarts, you’ll need to start pluxy again. To start it automatically, run this command in a terminal on that computer.",
  copyCommand: "Copy {command}",
  home: "Go to Home",
});

export type AccountProof =
  | { phase: "sending" }
  | { phase: "passed"; ms: number; model: string }
  | { phase: "limits"; limits: QuotaLimit[] }
  | { phase: "failed"; code?: string; word: string; message: string }
  | { phase: "no-models" };

const SHOWN = 4;

const spread = (n: number) => (n > 1 ? "" : undefined);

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
  const live = useRef(true);
  const test = async (client: SetupClient) => {
    s.setProof(client.id, () => ({ phase: "sending" }));
    const r = await api.testClient(client.id);
    if (r.status === 401) return unauthorized();
    const result = r.body?.result;
    s.setProof(client.id, () =>
      result ? proofOfTest(result) : { phase: "failed", status: r.status, message: r.error?.message ?? "" },
    );
  };
  useCoreEvents(["request.finished"], (signal) => {
    const e = signal.kind === "event" ? finishedEvent(signal.event) : undefined;
    const client = e?.key_id ? clients.find((c) => c.key_id === e.key_id) : undefined;
    if (e && client) s.setProof(client.id, (now) => afterRequest(now, e));
  });
  const ids = clients.map((c) => c.id).join(" ");
  useEffect(() => {
    live.current = true;
    const run = async () => {
      for (const client of clients) {
        if (!live.current) return;
        if (s.proofs[client.id]) continue;
        if (needsOwnRequest(client, s.accounts, s.models))
          s.setProof(client.id, () => ({ phase: "waiting" }));
        else await test(client);
      }
    };
    void run();
    return () => {
      live.current = false;
    };
  }, [ids]);
  return test;
}

function ToolProof(props: { client: SetupClient; proof?: Proof; onTest: () => void }) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const p = usePrivacy();
  const tool = props.client.name;
  const proof = props.proof ?? { phase: "sending" };
  if (proof.phase === "waiting")
    return (
      <Line
        part="setup-proof"
        state="waiting"
        action={
          <Button size="small" onClick={props.onTest}>
            {t("testNow")}
          </Button>
        }
      >
        <p>{t("waiting", { tool })}</p>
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
            <Button size="small" onClick={props.onTest}>
              {t("again")}
            </Button>
          </>
        }
      >
        <p>{t("failed", { tool, message: message ? `${message}.` : t("noReason") })}</p>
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
      action={proof.request && <a href={requestHref(proof.request)}>{t("see")}</a>}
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
    s.setAccountProof({ phase: "sending" });
    if (checksSubscriptionQuota(account)) {
      const check = await checkSubscriptionQuota(api, account.id);
      if (check.kind === "unauthorized") return unauthorized();
      s.setAccountProof(
        check.kind === "quota-checked"
          ? { phase: "limits", limits: check.limits }
          : {
              phase: "failed",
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
    if (r.status === 422) return s.setAccountProof({ phase: "no-models" });
    const result = r.body?.result;
    if (result?.ok)
      return s.setAccountProof({
        phase: "passed",
        ms: result.latency_ms,
        model: result.served_model || result.model,
      });
    const error = result?.error ?? r.error;
    const status = result ? (result.error?.status ?? undefined) : r.status;
    s.setAccountProof({
      phase: "failed",
      code: error?.code,
      word: failureWord(error?.code, status),
      message: error?.message ?? "",
    });
  };
  useEffect(() => {
    if (account && !s.accountProof) void run();
  }, [account?.id]);
  return run;
}

function AccountLine(props: { account: Account; onTest: () => void }) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const p = usePrivacy();
  const account = naming.of(props.account);
  const proof = s.accountProof ?? { phase: "sending" };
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
  if (proof.phase === "no-models")
    return (
      <Line part="setup-proof" state="failed" action={again}>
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
            {signIn && <a href={accountHref(props.account.id, "sign-in")}>{t("signInAgain")}</a>}
            {again}
          </>
        }
      >
        <p>
          {t("accountFailed", {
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

function SetupMap(props: {
  tools: SetupClient[];
  accounts: Account[];
  sum: ProofSum;
  answeredBy: ReadonlySet<string>;
  onTools: () => void;
  onAccounts: () => void;
}) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const more = (n: number) => n > SHOWN && <li class="proof-more">{t("more", { count: n - SHOWN })}</li>;
  return (
    <section class="proof-map" data-part="setup-map" data-state={props.sum} aria-label={t("map")}>
      <ul class="proof-side" data-spread={spread(props.tools.length)} aria-label={t("tools")}>
        {props.tools.slice(0, SHOWN).map((c) => (
          <li key={c.id} class="proof-node" data-state={s.proofs[c.id]?.phase}>
            <ToolMark id={c.id} name={c.name} />
            <span class="proof-name">{c.name}</span>
          </li>
        ))}
        {more(props.tools.length)}
        {props.tools.length === 0 && (
          <li class="proof-node proof-empty">
            <button type="button" onClick={props.onTools}>
              <Icon name="plus" size={14} />
              {t("connectTool")}
            </button>
          </li>
        )}
      </ul>
      <span class="proof-wire" aria-hidden="true" />
      <span class="proof-core">
        <BrandMark />
      </span>
      <span class="proof-wire" data-end="" aria-hidden="true" />
      <ul class="proof-side" data-spread={spread(props.accounts.length)} aria-label={t("accounts")}>
        {props.accounts.slice(0, SHOWN).map((a) => (
          <li key={a.id} class="proof-node" data-state={props.answeredBy.has(a.id) ? "passed" : undefined}>
            <span class="setup-mark-tile" data-size="small" aria-hidden="true">
              <ProviderMark extension={a.extension ?? ""} size="small" />
            </span>
            <span class="proof-name">{naming.of(a)}</span>
          </li>
        ))}
        {more(props.accounts.length)}
        {props.accounts.length === 0 && (
          <li class="proof-node proof-empty">
            <button type="button" onClick={props.onAccounts}>
              <Icon name="plus" size={14} />
              {t("addAccount")}
            </button>
          </li>
        )}
      </ul>
    </section>
  );
}

function StartWithComputer() {
  const { serviceCommand, remote } = useSetupState();
  if (!serviceCommand) return null;
  return (
    <section class="setup-start" data-part="setup-start">
      <p class="setup-quiet">{t(remote ? "startThere" : "startHere")}</p>
      <div class="setup-command">
        <code class="mono">{serviceCommand}</code>
        <CopyButton value={serviceCommand} name={t("copyCommand", { command: serviceCommand })} />
      </div>
    </section>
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
  const accounts = workingAccounts(s.accounts, s.running, s.used);
  const working = accounts.length > 0;
  const tools = working ? s.connected : [];
  const test = useProofs(tools);
  const single =
    working && tools.length === 0 ? defaultTestAccount(s.accounts, s.running, s.added) : undefined;
  const testSingle = useAccountProof(single);
  const phase = s.accountProof?.phase;
  const sum: ProofSum = !working
    ? "none"
    : tools.length > 0
      ? sumOf(tools.map((c) => s.proofs[c.id] ?? { phase: "sending" }))
      : phase === "failed" || phase === "no-models"
        ? "failed"
        : phase === "passed" || phase === "limits"
          ? "passed"
          : "sending";
  const answeredBy = new Set(
    tools.length > 0
      ? tools.flatMap((c) => {
          const proof = s.proofs[c.id];
          return proof?.phase === "passed" && proof.account ? [proof.account] : [];
        })
      : sum === "passed" && single
        ? [single.id]
        : [],
  );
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
      <SetupMap
        tools={tools.length > 0 ? tools : s.connected}
        accounts={accounts}
        sum={sum}
        answeredBy={answeredBy}
        onTools={() => props.nav.go("tools")}
        onAccounts={() => props.nav.go("accounts")}
      />
      {tools.length > 0 && (
        <div class="proof-lines">
          {tools.map((client) => (
            <ToolProof
              key={client.id}
              client={client}
              proof={s.proofs[client.id]}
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
      {keep ?? <StartWithComputer />}
      {left && <p class="setup-quiet">{t("left")}</p>}
    </StepScreen>
  );
}
