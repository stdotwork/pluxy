import type { Account, SetupClient } from "../api";
import { BrandMark } from "../brand";
import { Icon } from "../icons";
import { ProviderMark, useNaming } from "../parts";
import { stateText } from "../states";
import { strings } from "../strings";
import { defaultTestAccount, type StepId, workingAccounts } from "./setup.helpers";
import { type ProofSum, proofKey, sumOf } from "./setupProof";
import { type SetupState, useSetupState } from "./setupStep";
import { ToolMark } from "./toolMark";

const t = strings("setupPicture", {
  map: "What sends requests through pluxy, and what answers them",
  tools: "Your tools",
  accounts: "Your accounts",
  connectTool: "Connect a tool",
  addAccount: "Add an account",
  more: "and {count} more",
});

const SHOWN = 3;

export interface ProofState {
  working: boolean;
  accounts: Account[];
  tools: SetupClient[];
  single?: Account;
  sum: ProofSum;
  answeredBy: ReadonlySet<string>;
}

export function proofState(s: SetupState): ProofState {
  const accounts = workingAccounts(s.accounts, s.running, s.used);
  const working = accounts.length > 0;
  const tools = working ? s.connected : [];
  const single = working && tools.length === 0 ? defaultTestAccount(accounts, s.running, s.added) : undefined;
  const phase = single && s.accountProofs.get(single.id)?.phase;
  const sum: ProofSum = !working
    ? "none"
    : tools.length > 0
      ? sumOf(tools.map((c) => s.proofs[proofKey(c)]))
      : phase === "failed" || phase === "no-models"
        ? "failed"
        : phase === "passed" || phase === "limits"
          ? "passed"
          : (phase ?? "waiting");
  const answered =
    tools.length > 0
      ? tools.flatMap((c) => {
          const proof = s.proofs[proofKey(c)];
          return proof?.phase === "passed" && proof.account ? [proof.account] : [];
        })
      : sum === "passed" && single
        ? [single.id]
        : [];
  return { working, accounts, tools, single, sum, answeredBy: new Set(answered) };
}

const spread = (n: number) => (n > 1 ? "" : undefined);

function Missing(props: { label: string; here: boolean; go: () => void }) {
  return (
    <li class="proof-node proof-empty">
      {props.here ? (
        <span>{props.label}</span>
      ) : (
        <button type="button" onClick={props.go}>
          <Icon name="plus" size={14} />
          {props.label}
        </button>
      )}
    </li>
  );
}

export function SetupPicture(props: { at: StepId; go: (step: StepId) => void }) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const { accounts, sum, answeredBy } = proofState(s);
  const connected = new Set(s.connected.map((c) => c.id));
  const found = s.setup.found.clients.filter((c) => c.installed && !connected.has(c.id));
  const tools = [...s.connected, ...(props.at === "done" ? [] : found)];
  const state = props.at === "done" ? sum : "none";
  const more = (n: number) => n > SHOWN && <li class="proof-more">{t("more", { count: n - SHOWN })}</li>;
  return (
    <section class="proof-map" data-part="setup-map" data-state={state} aria-label={t("map")}>
      <ul class="proof-side" data-spread={spread(tools.length)} aria-label={t("tools")}>
        {tools.slice(0, SHOWN).map((c) => (
          <li
            key={c.id}
            class="proof-node"
            data-quiet={connected.has(c.id) ? undefined : ""}
            data-state={props.at === "done" ? s.proofs[proofKey(c)]?.phase : undefined}
          >
            <ToolMark id={c.id} name={c.name} />
            <span class="setup-tool-name">
              <span class="proof-name">{c.name}</span>
              <span class="setup-quiet">{stateText(c.state, "tool")}</span>
            </span>
          </li>
        ))}
        {more(tools.length)}
        {tools.length === 0 && (
          <Missing label={t("connectTool")} here={props.at === "tools"} go={() => props.go("tools")} />
        )}
      </ul>
      <span class="proof-lane" aria-hidden="true">
        <span class="proof-wire" data-joined={connected.size > 0 ? "" : undefined} />
        <span class="proof-core">
          <BrandMark />
        </span>
        <span class="proof-wire" data-joined={accounts.length > 0 ? "" : undefined} />
        {(state === "sending" || state === "passed") && <i class="proof-dot" key={state} />}
      </span>
      <ul class="proof-side" data-end="" data-spread={spread(accounts.length)} aria-label={t("accounts")}>
        {accounts.slice(0, SHOWN).map((a) => (
          <li key={a.id} class="proof-node" data-state={answeredBy.has(a.id) ? "passed" : undefined}>
            <span class="setup-mark-tile" data-size="small" aria-hidden="true">
              <ProviderMark extension={a.extension ?? ""} size="small" />
            </span>
            <span class="proof-name">{naming.of(a)}</span>
          </li>
        ))}
        {more(accounts.length)}
        {accounts.length === 0 && (
          <Missing label={t("addAccount")} here={props.at === "accounts"} go={() => props.go("accounts")} />
        )}
      </ul>
    </section>
  );
}
