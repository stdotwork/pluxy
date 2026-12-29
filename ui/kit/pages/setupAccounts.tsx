import { useEffect, useRef, useState } from "preact/hooks";
import type { Account } from "../api";
import { DEVICE_ASKED, DEVICES_CHANGED, type LinkStatus } from "../api/devices";
import { Button, LinkButton } from "../base";
import { DEVICES_ADDRESS } from "../homeLink";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { later, shownLater } from "../later";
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
import { Notice, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import { AddAccountPage } from "./addAccount";
import { homeName, isHome, linkingNow } from "./devices.helpers";
import {
  type AccountKind,
  accountKinds,
  canServe,
  joinNames,
  onComputer,
  type SetupFacts,
  servingKindNow,
  settleApply,
  usedAccounts,
  workingAccounts,
} from "./setup.helpers";
import { LinkChoice, SETUP_LINK, SetupChoice } from "./setupChoice";
import { SetupPicture } from "./setupPicture";
import { accountsWord, type SetupNav, StepScreen, useSetupState } from "./setupStep";

const t = strings("setupAccounts", {
  title: "Connect an AI account",
  lead: "Add a subscription or API key from a service below. Next, choose which coding tools will use it through pluxy.",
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
  linking: "Linking this computer to your home…",
  linkWaiting: "Waiting for {home} to approve this computer.",
  linkedNone: "This computer is linked to {home}, but has no accounts from it yet.",
  linked: "This computer uses the accounts on {home}.",
  linkAway: "This computer is linked to {home}, which is not answering now.",
  openLink: "Open the link",
  join: "Use accounts from another computer",
  here: "This computer",
  home: "your home",
  linkedHere: "{device} is linked to {home}",
  check: "Check again",
  checking: "Checking the link and accounts…",
  unknown: "Could not check the link and accounts. Try again or open Devices.",
  lost: "Your home is not answering. Check that pluxy is running there and both computers can reach each other.",
  connecting: "Connecting to your home…",
  none: "No accounts from home yet.",
  local: "An account on {device} is ready.",
  share:
    "On {home}, open Devices and select {device}. If it belongs to a group, open the group, choose accounts for all members and select Save group. Otherwise, choose an account under Accounts from home and select Save access.",
  notReady: "No shared account is ready yet. Check the accounts and providers in Devices.",
  received: {
    one: "One account from home. Choose which coding tools to connect.",
    other: "{count} accounts from home. Choose which coding tools to connect.",
  },
  devices: "Open Devices",
  own: "Add an account",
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

function useHome() {
  const { api } = useKit();
  const { link } = useSetupState();
  const devices = useLoad("devices", api.devices);
  const live = useCoreEvents([DEVICES_CHANGED, DEVICE_ASKED], devices.reload);
  return { link, devices, live };
}

const joining = later(() => import("./groups/devices"));

export function LinkStep({ nav }: { nav: SetupNav }) {
  const p = usePrivacy();
  const s = useSetupState();
  const { link, devices, live } = useHome();
  const sawLink = useRef(false);
  const current = link.phase === "ready" ? link.data : undefined;
  const reload = () => {
    link.reload();
    devices.reload();
    s.reload();
  };
  usePoll(reload, 5000, !live && !link.loading && !devices.loading && s.accountRead !== "loading");
  useEffect(() => {
    if (current && current.state !== "none") sawLink.current = true;
    if (current?.state === "linked") s.reload();
  }, [current?.state, current?.linked_at, current?.home?.core_id, current?.connection]);
  const back = () => nav.go("accounts");
  if (current?.state === "none" && devices.phase === "ready" && devices.data && !isHome(devices.data))
    return (
      <StepScreen
        step="accounts"
        title={t("join")}
        nav={{ ...nav, back: undefined, moved: false }}
        primary={null}
      >
        {sawLink.current &&
          current.ended &&
          current.ended.why !== "unlinked" &&
          shownLater(joining, (m) => m.EndedNotice, { ended: current.ended })}
        {shownLater(joining, (m) => m.LinkToHome, { link: current, reload, cancel: back })}
      </StepScreen>
    );
  if (current?.state === "waiting") return shownLater(joining, (m) => m.Waiting, { link: current, reload });
  const linked = current?.state === "linked";
  const names = {
    device: p.id(current?.name) || t("here"),
    home: p.id(homeName(current?.home)) || t("home"),
  };
  const chat = usedAccounts(s.models?.filter((model) => model.chat !== false));
  const available =
    s.accountRead === "ready" && s.running && chat
      ? workingAccounts(s.accounts, s.running, s.used).filter(
          (a) => chat.has(a.id) && accountCondition(a, s.running).group === "serving",
        )
      : [];
  const fromHome = available.filter((a) => a.source === "home").length;
  const result = () => {
    if (link.loading || (linked ? s.accountRead === "loading" : devices.loading)) return "checking";
    if (!linked || !current.connection) return "unknown";
    if (current.connection === "connecting") return "connecting";
    if (current.connection !== "online") return "lost";
    if (s.accountRead !== "ready" || !s.running || !s.used) return "unknown";
    if (fromHome) return "received";
    return s.accounts.some((a) => a.source === "home") || current.providers?.length ? "notReady" : "none";
  };
  const status = result();
  const busy = status === "checking";
  const ready = status === "received";
  const local =
    linked && !busy && !ready && available.some((a) => a.source === "login" || a.source === "config");
  return (
    <StepScreen
      key={current?.state}
      step="accounts"
      title={linked && !link.loading ? t("linkedHere", names) : t("join")}
      nav={{ ...nav, back: undefined }}
      hero={{ icon: ready ? "check" : "devices", tone: ready ? "ok" : "warn", busy }}
      extra={
        <Button size="small" variant="ghost" onClick={local ? reload : back}>
          {t(local ? "check" : "own")}
        </Button>
      }
      primary={
        ready || local ? undefined : (
          <Button size="small" variant="primary" busy={busy} onClick={reload}>
            {t("check")}
          </Button>
        )
      }
    >
      <p role="status">{t(status, { count: fromHome })}</p>
      {local && <p>{t("local", names)}</p>}
      {ready && <SetupPicture at="accounts" go={nav.go} />}
      {status === "none" && <p>{t("share", names)}</p>}
      {!busy && !ready && status !== "none" && <a href={DEVICES_ADDRESS}>{t("devices")}</a>}
    </StepScreen>
  );
}

function HomeLine() {
  const p = usePrivacy();
  const s = useSetupState();
  const { link, devices } = useHome();
  const words = link.data && linkWords(link.data, s.accounts, p);
  if (!words) return s.accounts.length === 0 ? <LinkChoice setup link={link} devices={devices} /> : null;
  return (
    <div data-part="setup-link">
      <SetupChoice
        icon="devices"
        href={s.accounts.length ? DEVICES_ADDRESS : SETUP_LINK}
        label={t("openLink")}
        detail={onComputer(words, s.remote)}
      />
    </div>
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
      <HomeLine />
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
    </StepScreen>
  );
}
