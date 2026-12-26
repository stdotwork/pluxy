import { useEffect, useRef, useState } from "preact/hooks";
import type { Account } from "../api";
import { LINK_CHANGED, type LinkStatus } from "../api/devices";
import { Button, LinkButton } from "../base";
import { DEVICES_ADDRESS, LINK_FORM_ADDRESS } from "../homeLink";
import type { Reply } from "../host";
import { Icon } from "../icons";
import {
  accountCondition,
  conditionWord,
  isQuotaOnly,
  knownProvider,
  ProviderMark,
  providerAccount,
  providerId,
  providerName,
  providerPools,
  quotaOnlyWord,
  useNaming,
} from "../parts";
import { type Privacy, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useCoreEvents, useKit, useLoad } from "../ui";
import { AddAccountPage } from "./addAccount";
import { homeName, linkingNow } from "./devices.helpers";
import {
  type AccountKind,
  accountKinds,
  canServe,
  joinNames,
  onComputer,
  type SetupFacts,
  servingKindNow,
  settleApply,
  workingAccounts,
} from "./setup.helpers";
import { accountsWord, type SetupNav, StepScreen, useSetupState } from "./setupStep";

const t = strings("setupAccounts", {
  title: "Which AI accounts do you have?",
  lead: "pluxy sits between your coding tools and the accounts you pay for, and shows what each has left. Add one to start: a subscription, or an API key, which is a secret code from that service.",
  nothing:
    "This copy of pluxy has no kinds of AI account to offer. Extensions lists where pluxy looks for them.",
  openExtensions: "Open Extensions",
  more: "More ({count})",
  hideMore: "Fewer",
  add: "Add",
  addAnother: "Add another",
  turnOn: "Turn on",
  turningOn: "Turning on…",
  turnOnFailed: "Could not turn on {provider}: {error}",
  close: "Close",
  found: "{label}: sign in with the same account.",
  movable:
    "{label}. pluxy can take that sign-in over and point Codex at pluxy, so only pluxy keeps it signed in.",
  use: "Use this Codex sign-in in pluxy",
  using: "Taking the sign-in…",
  useFailed: "pluxy could not take the sign-in: {error}",
  moved: "pluxy took the sign-in and Codex now goes through pluxy.",
  one: "If you add another {account}, pluxy can switch to it when one reaches its limit.",
  otherService:
    "Choose this for OpenRouter, Ollama or an OpenAI-compatible service that gave you a web address.",
  pooled: "Pooled: pluxy shares {provider} requests between {names}, and moves on when one runs out.",
  aside: "Kept aside",
  apiKey: "API key, paid per use",
  subscription: "Subscription",
  keptAside:
    "{provider} requests use your {serving}. A fallback in Accounts › Order & fallbacks can use this when they run out.",
  subscriptionsWord: "subscriptions",
  keysWord: "API keys",
  othersWord: "other accounts",
  servingNone: "None of these can take requests yet.",
  elsewhere: "Already have pluxy on another computer?",
  linkHere: "Use its accounts here",
  linking: "Linking this computer to your home…",
  linkWaiting: "Waiting for {home} to approve this computer.",
  linkedNone: "This computer is linked to {home}, but has no accounts from it yet.",
  linked: "This computer uses the accounts on {home}.",
  linkAway: "This computer is linked to {home}, which is not answering now.",
  openLink: "Open the link",
});

interface PoolView {
  kind: string;
  accounts: Account[];
}

function poolsOf(
  extension: string,
  facts: Pick<SetupFacts, "setup" | "accounts" | "running" | "used">,
): PoolView[] {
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
  const serving = servingKindNow(mine, facts.running, facts.used);
  return pools.sort((a, b) => Number(b.kind === serving) - Number(a.kind === serving));
}

const servingWord = (kind: string | null | undefined) =>
  t(kind === "oauth" ? "subscriptionsWord" : kind === "api_key" ? "keysWord" : "othersWord");

function PoolBar(props: { accounts: Account[]; running?: ReadonlySet<string>; aside: boolean }) {
  const naming = useNaming(props.accounts);
  return (
    <ol class="setup-pool-bar" data-part="setup-pool" data-count={props.accounts.length}>
      {props.accounts.map((a) => {
        const condition = accountCondition(a, props.running);
        const aside = props.aside && condition.group === "serving";
        const quotaOnly = isQuotaOnly(a) && condition.group === "serving";
        return (
          <li
            key={a.id}
            class="setup-pool-seg"
            data-group={quotaOnly ? "quota" : aside ? "aside" : condition.group}
            data-kind={condition.kind}
          >
            <span class="setup-pool-name">{naming.of(a)}</span>
            <span class="setup-pool-state">
              <span class="setup-pool-dot" aria-hidden="true" />
              {quotaOnly ? quotaOnlyWord() : aside ? t("aside") : conditionWord(condition)}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function Provider(props: {
  kind: AccountKind;
  open: boolean;
  added: boolean;
  onOpen: (open: boolean) => void;
  onAdded: (id: string) => void;
}) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const { id } = props.kind;
  const provider = props.kind.title ?? providerName(id);
  const pooling = providerPools(id);
  const pools = poolsOf(id, s);
  const count = pools.reduce((n, p) => n + p.accounts.length, 0);
  const first = pools[0];
  const servingNow = servingKindNow(
    s.accounts.filter((a) => a.extension === id),
    s.running,
    s.used,
  );
  const found = s.setup.found.sign_ins.find((x) => x.provider === id);
  const signIn = found?.movable || count === 0 ? found : undefined;
  const because =
    count > 0 || signIn
      ? undefined
      : (props.kind.pick?.because ?? (knownProvider(id)?.keyOnly ? t("otherService") : undefined));
  const [round, setRound] = useState(0);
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
        {count > 0 && <span class="setup-provider-count">{accountsWord(id, s.accounts, s)}</span>}
        {props.open && !props.added ? (
          <Button size="small" variant="ghost" onClick={() => props.onOpen(false)}>
            {t("close")}
          </Button>
        ) : count > 0 && !props.kind.runs && !props.kind.pick ? (
          <LinkButton size="small" href="#/extensions">
            {t("openExtensions")}
          </LinkButton>
        ) : count > 0 && !props.kind.runs ? (
          <Button size="small" variant="primary" busy={using} onClick={turnOn}>
            {using ? t("turningOn") : t("turnOn")}
          </Button>
        ) : (
          <Button
            size="small"
            variant={
              count === 0 && (props.kind.pick?.because || (signIn && !signIn.movable))
                ? "primary"
                : "secondary"
            }
            onClick={() => {
              setRound(round + 1);
              props.onOpen(true);
            }}
          >
            {t(count === 0 ? "add" : "addAnother")}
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
          <PoolBar accounts={pool.accounts} running={s.running} aside={i > 0} />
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
          {i > 0 && pool.accounts.some((a) => a.disabled || canServe(a, s.running)) && (
            <p class="setup-provider-note">
              {t("keptAside", { provider, serving: servingWord(servingNow) })}
            </p>
          )}
        </div>
      ))}
      {props.open && (
        <div class="setup-embed">
          <AddAccountPage key={round} embedded providers={[props.kind]} onSuccess={props.onAdded} />
        </div>
      )}
    </li>
  );
}

function linkWords(link: LinkStatus, accounts: Account[], p: Privacy): string | undefined {
  if (linkingNow(link)) return t("linking");
  const home = p.id(homeName(link.home));
  if (link.state === "waiting") return t("linkWaiting", { home });
  if (link.state !== "linked") return undefined;
  if (link.connection === "offline") return t("linkAway", { home });
  return t(accounts.some((a) => a.source === "home") ? "linked" : "linkedNone", { home });
}

function HomeLine() {
  const p = usePrivacy();
  const s = useSetupState();
  const { api } = useKit();
  const link = useLoad("link", api.linkStatus);
  useCoreEvents([LINK_CHANGED], link.reload);
  if (link.phase === "loading") return null;
  const words = link.data && linkWords(link.data, s.accounts, p);
  if (!words && s.accounts.length > 0) return null;
  return (
    <p class="setup-quiet setup-promise" data-part="setup-link">
      <Icon name="devices" size={14} />
      <span>
        {words ? onComputer(words, s.remote) : t("elsewhere")}{" "}
        <a href={words ? DEVICES_ADDRESS : LINK_FORM_ADDRESS}>{t(words ? "openLink" : "linkHere")}</a>
      </span>
    </p>
  );
}

export function AccountsStep(props: { nav: SetupNav }) {
  const s = useSetupState();
  const { main, more } = accountKinds(s.setup, s.packages, s.accounts, s.running);
  const has = (kind: AccountKind) => s.accounts.some((a) => a.extension === kind.id);
  const running = [...main, ...more].filter((kind) => kind.runs);
  const [open, setOpen] = useState<string | undefined>(
    s.accounts.length === 0 && running.length === 1 ? running[0]?.id : undefined,
  );
  const [added, setAdded] = useState<string>();
  const onward = useRef<HTMLButtonElement>(null);
  const [all, setAll] = useState(false);
  const inUse = more.some((kind) => kind.runs || has(kind));
  const folds = more.length > 1 && !inUse;
  const shown = all || !folds ? [...main, ...more] : main;
  const done = workingAccounts(s.accounts, s.running, s.used).length > 0;
  const addedHere = added !== undefined && s.accounts.some((a) => a.id === added);
  const moves = done && (open === undefined || addedHere);
  useEffect(() => {
    if (addedHere && moves) onward.current?.focus();
  }, [added, addedHere, moves]);
  return (
    <StepScreen
      step="accounts"
      title={t("title")}
      lead={done || shown.length === 0 ? undefined : t("lead")}
      nav={props.nav}
      skip={!done}
      primary={moves ? undefined : null}
      primaryRef={onward}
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
              added={open === kind.id && addedHere}
              onOpen={(on) => {
                setAdded(undefined);
                setOpen(on ? kind.id : undefined);
              }}
              onAdded={(id) => {
                setAdded(id);
                s.setAdded(id);
              }}
            />
          ))}
        </ul>
      )}
      {folds && (
        <button type="button" class="setup-more" aria-expanded={all} onClick={() => setAll(!all)}>
          <Icon name={all ? "chevronDown" : "plus"} size={14} />
          {all ? t("hideMore") : t("more", { count: more.length })}
        </button>
      )}
      <HomeLine />
    </StepScreen>
  );
}
