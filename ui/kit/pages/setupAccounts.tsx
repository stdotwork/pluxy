import { useState } from "preact/hooks";
import type { Account } from "../api";
import { Button } from "../base";
import type { Reply } from "../host";
import { Icon } from "../icons";
import {
  accountCondition,
  conditionWord,
  knownProvider,
  ProviderMark,
  providerAccount,
  providerId,
  providerName,
  providerPools,
  useNaming,
} from "../parts";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import { AddAccountPage } from "./addAccount";
import { servingKind } from "./routing.helpers";
import {
  type AccountKind,
  accountKinds,
  canServe,
  joinNames,
  onComputer,
  type SetupFacts,
  settleApply,
} from "./setup.helpers";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";

const t = strings("setupAccounts", {
  title: "Which AI accounts do you have?",
  lead: "Add one to start. Subscriptions and API keys both work.",
  nothing:
    "This copy of pluxy has no kinds of AI account to offer. Extensions lists where pluxy looks for them.",
  openExtensions: "Open Extensions",
  more: "More ({count})",
  hideMore: "Fewer",
  signIn: "Sign in",
  addAnother: "Add another",
  turnOn: "Turn on",
  turningOn: "Turning on…",
  turnOnFailed: "Could not turn on {provider}: {error}",
  close: "Done adding",
  cancel: "Cancel",
  found: "{label}: sign in with the same account.",
  movable:
    "{label}. pluxy can take that sign-in over and point Codex at pluxy, so only pluxy keeps it signed in.",
  use: "Use this Codex sign-in in pluxy",
  using: "Taking the sign-in…",
  useFailed: "pluxy could not take the sign-in: {error}",
  moved: "pluxy took the sign-in and Codex now goes through pluxy.",
  one: "Add another {account} and pluxy pools them: it shares the work and moves on when one runs out.",
  addKey: "Add",
  pooled: "Pooled: pluxy shares {provider} requests between {names}, and moves on when one runs out.",
  poolCount: { one: "{count} account", other: "{count} accounts, pooled" },
  asideCount: "{count} kept aside",
  apiKey: "API key, paid per use",
  subscription: "Subscription",
  keptAside:
    "Kept aside: {provider} requests use your {serving}. It is used only if you add it to a fallback in Routing: a list of what to try once your {serving} are out.",
  subscriptionsWord: "subscriptions",
  keysWord: "API keys",
  othersWord: "other accounts",
  servingNone: "None of these can take requests yet.",
  next: "Continue to coding tools",
});

interface PoolView {
  kind: string;
  accounts: Account[];
}

function poolsOf(extension: string, facts: Pick<SetupFacts, "setup" | "accounts">): PoolView[] {
  const mine = facts.accounts.filter((a) => a.extension === extension);
  const byId = new Map(mine.map((a) => [a.id, a]));
  const pools: PoolView[] = facts.setup.pools
    .filter((p) => p.provider === extension)
    .map((p) => ({
      kind: p.kind,
      accounts: p.accounts.flatMap((id) => {
        const a = byId.get(id);
        return a ? [a] : [];
      }),
    }))
    .filter((p) => p.accounts.length > 0);
  const placed = new Set(pools.flatMap((p) => p.accounts.map((a) => a.id)));
  const loose = mine.filter((a) => !placed.has(a.id));
  for (const a of loose) {
    const kind = a.kind ?? "oauth";
    const pool = pools.find((p) => p.kind === kind);
    if (pool) pool.accounts.push(a);
    else pools.push({ kind, accounts: [a] });
  }
  const serving = servingKind(mine);
  return pools.sort((a, b) => Number(b.kind === serving) - Number(a.kind === serving));
}

const servingWord = (kind: string | null | undefined) =>
  t(kind === "oauth" ? "subscriptionsWord" : kind === "api_key" ? "keysWord" : "othersWord");

function PoolBar(props: { accounts: Account[]; running?: ReadonlySet<string> }) {
  const naming = useNaming(props.accounts);
  return (
    <ol class="setup-pool-bar" data-part="setup-pool" data-count={props.accounts.length}>
      {props.accounts.map((a) => {
        const condition = accountCondition(a, props.running);
        return (
          <li key={a.id} class="setup-pool-seg" data-group={condition.group} data-kind={condition.kind}>
            <span class="setup-pool-name">{naming.of(a)}</span>
            <span class="setup-pool-state">
              <span class="setup-pool-dot" aria-hidden="true" />
              {conditionWord(condition)}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function Provider(props: { kind: AccountKind; open: boolean; onOpen: (open: boolean) => void }) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const { id } = props.kind;
  const provider = props.kind.title ?? providerName(id);
  const pooling = providerPools(id);
  const pools = poolsOf(id, s);
  const count = pools.reduce((n, p) => n + p.accounts.length, 0);
  const first = pools[0];
  const live = first ? first.accounts.filter((a) => !a.disabled && !a.quota_only).length : 0;
  const aside = pools.slice(1).reduce((n, p) => n + p.accounts.filter((a) => !a.disabled).length, 0);
  const servingNow = servingKind(s.accounts.filter((a) => a.extension === id));
  const found = s.setup.found.sign_ins.find((x) => x.provider === id);
  const signIn = found?.movable || count === 0 ? found : undefined;
  const because = count === 0 && !signIn ? props.kind.pick?.because : undefined;
  const { api, unauthorized } = useKit();
  const [using, setUsing] = useState(false);
  const [usedNote, setUsedNote] = useState<{ tone: "ok" | "danger"; text: string }>();
  const fail = (word: "useFailed" | "turnOnFailed", r: Reply<unknown>) => {
    if (r.status === 401) return unauthorized();
    setUsedNote({ tone: "danger", text: t(word, { provider, error: r.error?.message ?? String(r.status) }) });
  };
  const running = async (word: "useFailed" | "turnOnFailed"): Promise<boolean> => {
    if (props.kind.runs) return true;
    const installed = settleApply(await api.applySetup([id]), id);
    if (installed.kind === "gate") props.onOpen(true);
    if (installed.kind === "failed") fail(word, installed.reply);
    return installed.kind === "done";
  };
  const take = async (from: string) => {
    setUsing(true);
    setUsedNote(undefined);
    if (await running("useFailed")) {
      const r = await api.useSignIn(from);
      if (r.body) {
        setUsedNote(
          r.body.problem ? { tone: "danger", text: r.body.problem } : { tone: "ok", text: t("moved") },
        );
        s.setAdded(r.body.account);
      } else fail("useFailed", r);
    }
    setUsing(false);
  };
  const turnOn = async () => {
    setUsing(true);
    setUsedNote(undefined);
    if (await running("turnOnFailed")) s.reload();
    setUsing(false);
  };
  const serving = first ? first.accounts.filter((a) => canServe(a, s.running)) : [];
  return (
    <li
      class="setup-provider"
      data-part="setup-provider"
      data-provider={providerId(id)}
      data-open={props.open ? "" : undefined}
    >
      <div class="setup-provider-head">
        <span class="setup-mark-tile" aria-hidden="true">
          <ProviderMark extension={id} size="medium" />
        </span>
        <h3>{provider}</h3>
        {count > 0 && (
          <span class="setup-provider-count">
            {[
              live > 0 ? t("poolCount", { count: live }) : "",
              aside > 0 ? t("asideCount", { count: aside }) : "",
            ]
              .filter(Boolean)
              .join(" · ")}
          </span>
        )}
        {props.open ? (
          <Button size="small" variant="ghost" onClick={() => props.onOpen(false)}>
            {count === 0 ? t("cancel") : t("close")}
          </Button>
        ) : count > 0 && !props.kind.runs ? (
          <Button size="small" variant="primary" busy={using} onClick={turnOn}>
            {using ? t("turningOn") : t("turnOn")}
          </Button>
        ) : (
          <Button
            size="small"
            variant={count === 0 && (because || (signIn && !signIn.movable)) ? "primary" : "secondary"}
            onClick={() => props.onOpen(true)}
          >
            {count === 0 ? t(knownProvider(id)?.keyOnly ? "addKey" : "signIn") : t("addAnother")}
          </Button>
        )}
      </div>
      {because && <p class="setup-provider-note">{onComputer(because, s.remote)}</p>}
      {signIn && !signIn.movable && (
        <p class="setup-provider-note">{t("found", { label: onComputer(signIn.label, s.remote) })}</p>
      )}
      {signIn?.movable && (
        <div class="setup-provider-note" data-part="setup-found-sign-in">
          <p>{t("movable", { label: onComputer(signIn.label, s.remote) })}</p>
          <Button size="small" variant="primary" disabled={using} onClick={() => take(signIn.from)}>
            {using ? t("using") : t("use")}
          </Button>
        </div>
      )}
      {usedNote && <Notice tone={usedNote.tone}>{usedNote.text}</Notice>}
      {pools.map((pool, i) => (
        <div key={pool.kind} class="setup-provider-pool" data-kept={i > 0 ? "" : undefined}>
          {i > 0 && (
            <p class="setup-provider-label">{t(pool.kind === "api_key" ? "apiKey" : "subscription")}</p>
          )}
          <PoolBar accounts={pool.accounts} running={s.running} />
          {i === 0 && pooling && serving.length >= 2 && (
            <p class="setup-provider-note" data-part="setup-pooled">
              {t("pooled", {
                provider,
                names: joinNames(serving.map(naming.of)),
              })}
            </p>
          )}
          {i === 0 && pooling && serving.length === 1 && pool.accounts.length === 1 && (
            <p class="setup-provider-note">
              {t("one", { account: props.kind.account ?? providerAccount(id) })}
            </p>
          )}
          {i === 0 && serving.length === 0 && <p class="setup-provider-note">{t("servingNone")}</p>}
          {i > 0 && (
            <p class="setup-provider-note">
              {t("keptAside", { provider, serving: servingWord(servingNow) })}
            </p>
          )}
        </div>
      ))}
      {props.open && (
        <div class="setup-embed">
          <AddAccountPage embedded providers={[props.kind]} onSuccess={s.setAdded} />
        </div>
      )}
    </li>
  );
}

export function AccountsStep(props: { nav: SetupNav }) {
  const s = useSetupState();
  const { main, more } = accountKinds(s.setup, s.packages);
  const has = (kind: AccountKind) => s.accounts.some((a) => a.extension === kind.id);
  const running = [...main, ...more].filter((kind) => kind.runs);
  const [open, setOpen] = useState<string | undefined>(
    s.accounts.length === 0 && running.length === 1 ? running[0]?.id : undefined,
  );
  const [all, setAll] = useState(false);
  const inUse = more.some((kind) => kind.runs || has(kind));
  const shown = all || inUse ? [...main, ...more] : main;
  const done = s.accounts.some((a) => canServe(a, s.running));
  const addedHere = open !== undefined && s.accounts.some((a) => a.id === s.added && a.extension === open);
  const primary = !done ? null : open === undefined ? undefined : addedHere ? (
    <Button size="small" variant="primary" onClick={props.nav.next}>
      {t("next")}
    </Button>
  ) : null;
  return (
    <StepScreen
      step="accounts"
      title={t("title")}
      lead={done || shown.length === 0 ? undefined : t("lead")}
      nav={props.nav}
      skip={!done}
      primary={primary}
    >
      {shown.length === 0 ? (
        <div class="setup-empty">
          <p>{t("nothing")}</p>
          <a href="#/extensions">{t("openExtensions")}</a>
        </div>
      ) : (
        <ul class="setup-providers">
          {shown.map((kind) => (
            <Provider
              key={kind.id}
              kind={kind}
              open={open === kind.id}
              onOpen={(on) => setOpen(on ? kind.id : undefined)}
            />
          ))}
        </ul>
      )}
      {more.length > 0 && !inUse && (
        <button type="button" class="setup-more" aria-expanded={all} onClick={() => setAll(!all)}>
          <Icon name={all ? "chevronDown" : "plus"} size={14} />
          {all ? t("hideMore") : t("more", { count: more.length })}
        </button>
      )}
    </StepScreen>
  );
}
