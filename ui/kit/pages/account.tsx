import type { ComponentChildren } from "preact";
import { useEffect, useMemo, useState } from "preact/hooks";
import {
  type Account,
  type Device,
  type LoginMethod,
  leftOut,
  quotaReaders,
  runningExtensions,
  type UsageSummary,
} from "../api";
import { Button as BaseButton, PlanPill, SegmentedControl, StateChip } from "../base";
import { suggestionFits } from "../extensions/applies";
import { Slot } from "../extensions/slot";
import { Icon } from "../icons";
import { LoginFlow } from "../loginFlow";
import { LoginProxy, useLoginProxy } from "../loginProxy";
import {
  type AccountStatus,
  accountHref,
  accountStatus,
  forgetWindow,
  isQuotaOnly,
  keepWindow,
  keptAside,
  Placeholder,
  ProviderMark,
  providerColour,
  providerId,
  providerName,
  StatePane,
  StateWord,
  tryAgainWord,
  useFix,
  useNaming,
  useQuotaMembership,
  useQuotaRead,
  useShownAfter,
  useWindows,
  windowsGeneration,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import { rich, strings } from "../strings";
import { BUSY_SHOWS_AFTER_MS, Button, Facts, Notice, PageHead, useKit, useLoad, usePoll, when } from "../ui";
import { AccountComputers, LastShared, ManagedOnHome, useAccountNetwork } from "./accountComputers";
import { AccountComputerUsage } from "./accountComputerUsage";
import { usageQuery } from "./accountPanel.helpers";
import { Callout, kindIcon, kindLine, LimitList, useRun } from "./accountParts";
import { AccountEdit, AccountSettings } from "./accountSettings";
import { linesOf, orderWord, sectionsOf, signsInWith } from "./accounts.helpers";
import { AccountTools } from "./accountTools";
import { type AccountRound, useAccountRound } from "./accountUpdates";
import { succeededPercent } from "./activity";
import { methodWords, payKind } from "./addAccount";
import { ConfigDialog } from "./configDialog";
import { homeName } from "./devices.helpers";
import { planOf } from "./home.helpers";
import { RenameDialog } from "./renameDialog";
import { RequestLines } from "./requestLines";
import { type Reads, RoundNotice } from "./round";
import { servingKind } from "./routing.helpers";
import { QuotaButton, TurnOffButton } from "./rowActions";
import { pageTitle } from "./titles";
import { useInUse, useTurns } from "./turns";
import { WhoMayUse, whoTitle } from "./whoMayUse";
import { canRule, ruleOf } from "./whoMayUse.helpers";

const LATEST_ROWS = 6;
const WEEK_MODELS = 5;
const MOVE_POLL_MS = 500;
const MOVE_WAIT_MS = 20_000;

const t = strings("account", {
  fromExtensions: "From extensions",
  loading: "Loading accounts…",
  failed: "Could not read the accounts.",
  notFound: "This account is not in pluxy.",
  notFoundText: "It may have been removed.",
  movingTitle: "Moving to your home…",
  movingText:
    "Your home takes the account and lends it back to this pluxy. This page shows it as soon as it arrives.",
  back: "Back to accounts",
  fromHome: "From your home",
  moveToHome: "Move to your home",
  moveAbout:
    "Your home keeps this sign-in and lends it back to this pluxy. This pluxy then stops refreshing it, and only your home refreshes it.",
  moveAboutKey: "Your home keeps this API key and lends it back to this pluxy.",
  moveAboutOther: "Your home keeps this sign-in and lends it back to this pluxy.",
  moveOffline: "{home} is not online, so nothing can move now.",
  moveTitle: "Move {name} to your home?",
  moveText:
    "{home} takes this sign-in, refresh token included, and lends it back to this pluxy. This pluxy then deletes its own copy. Until your home answers, this sign-in does not refresh.",
  moveTextKey:
    "{home} takes this API key and lends it back to this pluxy. This pluxy then deletes its own copy.",
  moveTextOther:
    "{home} takes this sign-in and lends it back to this pluxy. This pluxy then deletes its own copy.",
  moveNow: "Move the sign-in",
  moveNowKey: "Move the API key",
  movePending:
    "This sign-in is moving to your home. This pluxy does not refresh it until your home confirms the move, which happens when they next connect.",
  movePendingKey:
    "This API key is moving to your home. Your home has not confirmed the move yet, which happens when they next connect.",
  openSettingsFile: "Open the settings file",
  use: "How pluxy uses it",
  useChoice: "What pluxy does with it",
  useLabel: "Use",
  pool: "Pool",
  poolAlone: "Only this account",
  routing: "Change the order",
  limits: "Quota",
  signIn: "Sign-in",
  signsInWith: "Signs in with",
  renews: "Stays signed in by itself",
  couldNotRenew: "Could not renew: {error}",
  ends: "Ends {when}",
  order: "Order",
  added: "Added",
  knownAs: "Known to tools as",
  week: "Last 7 days",
  seeUsage: "See its usage",
  weekLine: {
    one: "{total} request · {percent} succeeded",
    other: "{total} requests · {percent} succeeded",
  },
  seeRequests: "All its requests",
  noWeek: "No requests in the last 7 days.",
  weekFailed: "Could not read this week's requests.",
  latest: "Latest requests",
  latestFailed: "Could not read the latest requests.",
  statusUnread: "Could not check which AI services are running.",
  rename: "Rename",
  cancel: "Cancel",
  saved: "Saved.",
  turnOff: "Turn off",
  turnOn: "Turn on",
  remove: "Remove…",
  removeNow: "Remove",
  removeTitle: "Remove {name}?",
  removeText: "pluxy deletes its saved sign-in. To use it again, add it again.",
  savedInFile:
    "Changes here are saved into pluxy's settings file. Its ID and key can only be changed in that file.",
  more: "More options",
  moreHint: "Sign-in details, settings, models and a test request",
  removeHint: "Remove it from pluxy. pluxy deletes its saved sign-in.",
  signInAgain: "Sign in again",
  restartThroughProxy: "Start the sign-in again with this proxy",
  signedIn: "Signed in again.",
  signedInMoveCancelled:
    "Signed in again. This cancelled its move to your home: this pluxy keeps the new sign-in and refreshes it.",
  methods: "How to sign in",
  chooseWay: "Choose how to sign in to {provider} again.",
  start: "Start",
  startMethod: "Start: {method}",
  noMethods: "{provider} offers no way to sign in from here. Is it running?",
  openExtensions: "Open Extensions",
  loadingMethods: "Loading sign-in methods…",
  methodsFailed: "Could not read the sign-in methods.",
  tryAgain: "Try again",
  useForRequests: "Use for requests",
  onlyQuota: "Only show its quota",
  readerOnly: "{provider} only reads quota, so pluxy shows this account's quota and sends it no requests.",
});

export function accountAddress(hash: string): { id: string; part: string } | undefined {
  const path = hash.replace(/^#\/?/, "").split("?")[0] ?? "";
  const [first, raw = "", part = ""] = path.split("/");
  if (first !== "accounts") return undefined;
  let id = raw;
  try {
    id = decodeURIComponent(raw);
  } catch {}
  return { id, part };
}

function useAddress() {
  const [address, setAddress] = useState(() => accountAddress(location.hash) ?? { id: "", part: "" });
  useEffect(() => {
    const read = () => {
      const next = accountAddress(location.hash);
      if (next) setAddress(next);
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);
  return address;
}

export function AccountPage() {
  const { id, part } = useAddress();
  return <AccountView key={id} id={id} part={part} />;
}

function AccountSkeleton() {
  const shown = useShownAfter(BUSY_SHOWS_AFTER_MS);
  if (!shown) return null;
  return (
    <div class="account-skeleton" aria-hidden="true">
      <i class="account-skeleton-hero" />
      <i class="account-skeleton-limits" />
      <div class="account-skeleton-cols">
        <i class="account-skeleton-card" />
        <i class="account-skeleton-card" />
      </div>
    </div>
  );
}

function AccountView(props: { id: string; part: string }) {
  usePageRefresh({ offered: props.part !== "sign-in" });
  const { reads, run, again } = useAccountRound(props.id);
  const accounts = reads.accounts;
  const list = accounts.data?.accounts;
  useQuotaMembership(accounts.phase === "ready" ? list : undefined);
  const a = list?.find((x) => x.id === props.id);
  const naming = useNaming(list);
  const [moved, setMoved] = useState(false);
  const waitingForHome = moved && !a;
  usePoll(again, MOVE_POLL_MS, waitingForHome);
  useEffect(() => {
    if (a?.source === "home") setMoved(false);
  }, [a?.source]);
  useEffect(() => {
    if (!waitingForHome) return;
    const giveUp = setTimeout(() => setMoved(false), MOVE_WAIT_MS);
    return () => clearTimeout(giveUp);
  }, [waitingForHome]);
  if (!a) {
    if (waitingForHome) {
      return (
        <>
          <PageHead title={pageTitle("account")} />
          <StatePane kind="loading" title={t("movingTitle")}>
            <p>{t("movingText")}</p>
          </StatePane>
        </>
      );
    }
    if (accounts.phase === "loading") {
      return (
        <div class="account-page" role="status" aria-busy="true" aria-label={t("loading")}>
          <AccountSkeleton />
        </div>
      );
    }
    if (!list)
      return (
        <StatePane
          kind="failed"
          title={t("failed")}
          details={accounts.error}
          primary={{ label: t("tryAgain"), onClick: run }}
        />
      );
    return (
      <>
        <PageHead title={pageTitle("account")} />
        <StatePane kind="empty" title={t("notFound")} primary={{ label: t("back"), href: "#/accounts" }}>
          <p>{t("notFoundText")}</p>
        </StatePane>
      </>
    );
  }
  return (
    <Loaded
      key={a.source}
      account={a}
      all={list ?? []}
      part={props.part}
      name={naming.of(a)}
      nameOf={naming.of}
      byId={naming.byId}
      reads={reads}
      run={run}
      again={again}
      onMoved={() => setMoved(true)}
    />
  );
}

function Loaded(props: {
  account: Account;
  all: Account[];
  part: string;
  name: string;
  nameOf: (a: Account) => string;
  byId: (id: string) => string;
  reads: Reads<AccountRound>;
  run: () => unknown;
  again: () => unknown;
  onMoved: () => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const a = props.account;
  const ids = [...accountIdentities(a), a.id];
  const now = Date.now();
  const { accounts, status, week, latest, chains, packages } = props.reads;
  const running = useMemo(() => runningExtensions(status.data), [status.data]);
  const statusFailed = status.phase === "failed" && status.data === undefined;
  const siblings = props.all.filter((x) => x.extension === a.extension);
  const kind = servingKind(siblings);
  const [refreshed, setRefreshed] = useState(0);
  const one = useMemo(() => [a], [a]);
  const w = useWindows(one, running, refreshed).get(a.id);
  const cached = windowsGeneration(a.id);
  const readQuota = useQuotaRead();
  const s = accountStatus(
    a,
    {
      now,
      running,
      unchecked: statusFailed,
      safeMode: status.data?.safe_mode,
      servingKind: kind,
      chains: chains.data?.chains,
      packages: packages.data?.packages,
    },
    w?.state === "read" ? w.limits : undefined,
  );
  const keys = useLoad("keys", api.clientKeys);
  const reload = () => void props.again();
  const fix = useFix(props.again);
  const act = useRun(reload);
  const turnOff = (until?: Date) => act.run(() => api.setDisabled(a.id, true, until, a.pause_revision));
  const [notice, setNotice] = useState<string>();
  const [renaming, setRenaming] = useState(false);
  const signingIn = props.part === "sign-in" && a.source === "login";
  const network = useAccountNetwork(a);
  const broken = s.kind === "unreadable";
  const stale = [accounts, status, week, latest].some((r) => r.phase === "failed" && r.data !== undefined);
  const plan = planOf(a, w);
  const on = !a.disabled && leftOut(a) !== "banned";
  const reader = !!a.extension && quotaReaders(packages.data?.packages ?? []).has(a.extension);

  const inUse = useInUse(true, latest.data?.events);
  const everyone = useLoad("usage", () => api.usage(usageQuery()));
  const turns = useTurns(everyone.data?.models, props.all);
  const sections = sectionsOf({
    accounts: siblings,
    windows: new Map(w ? [[a.id, w]] : []),
    running,
    statusFailed,
    safeMode: status.data?.safe_mode,
    chains: chains.data?.chains,
    packages: packages.data?.packages,
    now,
    mask: (_, x) => props.nameOf(x),
    turns,
    inUse: inUse.has,
  });
  const line = linesOf(sections).find((l) => l.account.id === a.id);

  const asked = week.data?.total_requests ?? 0;
  const under = inUse.running.filter(
    (r) => r.account !== undefined && (r.account === a.id || r.account === a.public_id),
  );
  const events = latest.data?.events ?? [];
  const latestBody =
    events.length > 0 || under.length > 0 ? (
      <RequestLines
        running={under}
        events={events}
        names={{ account: props.byId, keys: keys.data?.keys, packages: packages.data?.packages }}
        now={now}
        rows={LATEST_ROWS}
        ofAccount
      />
    ) : latest.phase === "failed" && !latest.data ? (
      <SectionFailed text={t("latestFailed")} error={latest.error} ids={ids} onRetry={props.run} />
    ) : undefined;
  const weekBody = week.data ? (
    asked > 0 ? (
      <Week account={a.id} usage={week.data} devices={network.sharing?.devices} ids={accountIdentities(a)} />
    ) : (
      <p class="account-card account-quiet">{t("noWeek")}</p>
    )
  ) : week.phase === "failed" ? (
    <SectionFailed text={t("weekFailed")} error={week.error} ids={ids} onRetry={props.run} />
  ) : (
    <div class="account-card account-quiet" role="status" aria-busy="true">
      <Placeholder rows={3} />
    </div>
  );

  return (
    <article
      class="account-page"
      data-part="account-page"
      data-group={s.group}
      data-status={s.kind}
      data-stale={stale ? "" : undefined}
      style={{ "--b-colour": providerColour(a.extension) }}
    >
      <PageHead
        title={props.name}
        actions={
          a.source === "login" && !broken ? (
            <>
              <BaseButton variant="ghost" size="small" icon="pencil" onClick={() => setRenaming(true)}>
                {t("rename")}
              </BaseButton>
              {on ? (
                <TurnOffButton
                  all={props.all}
                  account={a}
                  label={t("turnOff")}
                  text={t("turnOff")}
                  busy={act.busy}
                  turnOff={turnOff}
                />
              ) : null}
            </>
          ) : (a.source === "config" || a.source === "home") && on ? (
            <TurnOffButton
              account={a}
              label={t("turnOff")}
              text={t("turnOff")}
              busy={act.busy}
              turnOff={turnOff}
            />
          ) : undefined
        }
      />
      <RoundNotice
        reads={{ accounts, status, week, latest }}
        unread={s.kind === "unchecked" ? [t("statusUnread")] : []}
        ids={ids}
        onRetry={props.run}
      />
      <div class="account-fade">
        <header class="account-hero" data-part="account-opening">
          <ProviderMark extension={a.extension} />
          <div class="account-hero-text">
            <h2 class="sr-only">{props.name}</h2>
            <div class="account-hero-chips">
              <StateWord status={s} turn={line?.turn} model={sections[0]?.model} ids={ids} />
              {plan && <PlanPill name={plan.name} step={plan.step} about={plan.about} />}
              {a.source === "home" && <StateChip tone="info">{t("fromHome")}</StateChip>}
            </div>
            <p class="account-hero-kind">
              <Icon name={kindIcon(a)} size={14} />
              <span>{kindLine(a)}</span>
            </p>
          </div>
        </header>
        {a.source === "home" && <ManagedOnHome data={network.link} />}
        {act.error && <Notice tone="danger">{p.text(act.error, ids)}</Notice>}
        {notice && <Notice tone="ok">{notice}</Notice>}
        <Callout
          key={a.extension}
          account={a}
          status={s}
          name={props.name}
          ids={ids}
          signingIn={signingIn}
          onItsPage
          run={fix}
        />
        {a.source !== "home" && <AccountComputers account={a} read={network} />}
        {signingIn && (
          <SignInAgain
            account={a}
            onDone={(moveCancelled) => {
              setNotice(t(moveCancelled ? "signedInMoveCancelled" : "signedIn"));
              reload();
              location.hash = accountHref(a.id);
            }}
          />
        )}
        {!broken && (
          <>
            {w && (
              <section class="account-section account-limits-card" aria-labelledby="account-limits">
                <div class="account-section-head">
                  <h2 id="account-limits">{t("limits")}</h2>
                  {s.kind !== "exhausted" && !s.shared && (
                    <QuotaButton account={a} name={props.name} actions={{ quota: w, readQuota }} />
                  )}
                </div>
                <LimitList
                  key={a.extension}
                  w={w}
                  name={props.name}
                  account={a}
                  exhausted={s.condition.kind === "exhausted"}
                  ids={ids}
                  now={now}
                  resetDone={(quota) => {
                    if (cached !== windowsGeneration(a.id)) return;
                    if (quota) keepWindow(a.id, { status: 200, body: quota });
                    else forgetWindow(a.id);
                    setRefreshed((n) => n + 1);
                  }}
                />
              </section>
            )}
            <HowUsed
              account={a}
              status={s}
              all={props.all}
              kind={kind}
              nameOf={props.nameOf}
              reader={reader}
              busy={act.busy}
              onUse={(quotaOnly) => act.run(() => api.setAccount(a.id, { quota_only: quotaOnly }))}
            />
            <div class="account-columns">
              {latestBody && (
                <section class="account-section" aria-labelledby="account-latest">
                  <div class="account-section-head">
                    <h2 id="account-latest">{t("latest")}</h2>
                    <a class="account-onward" href={`#/requests?account=${encodeURIComponent(a.id)}`}>
                      {t("seeRequests")}
                      <Icon name="chevron" size={12} />
                    </a>
                  </div>
                  {latestBody}
                </section>
              )}
              <section class="account-section" aria-labelledby="account-week">
                <div class="account-section-head">
                  <h2 id="account-week">{t("week")}</h2>
                  {asked > 0 && (
                    <a class="account-onward" href={`#/usage?account=${encodeURIComponent(a.id)}`}>
                      {t("seeUsage")}
                      <Icon name="chevron" size={12} />
                    </a>
                  )}
                </div>
                {weekBody}
              </section>
            </div>
          </>
        )}
        {!broken && !a.quota_only && (canRule(a) || ruleOf(a).kind !== "every") && (
          <section class="account-section" aria-labelledby="account-who">
            <div class="account-section-head">
              <h2 id="account-who">{whoTitle()}</h2>
            </div>
            <WhoMayUse account={a} onChanged={reload} />
          </section>
        )}
        <Slot
          slot="account.detail"
          context={{ account: a.id }}
          title={t("fromExtensions")}
          fits={suggestionFits({
            provider: providerId(a.extension),
            hasQuota: a.kind !== "api_key" && w !== undefined && w.state !== "none",
          })}
        />
        <More
          all={props.all}
          account={a}
          name={props.name}
          ids={ids}
          broken={broken}
          reload={reload}
          onSaved={setNotice}
          onMoved={props.onMoved}
        />
      </div>
      {renaming && (
        <RenameDialog
          account={a}
          name={props.name}
          close={() => setRenaming(false)}
          saved={() => {
            setNotice(t("saved"));
            reload();
          }}
        />
      )}
    </article>
  );
}

function HowUsed(props: {
  account: Account;
  status: AccountStatus;
  all: Account[];
  kind: string | null | undefined;
  nameOf: (a: Account) => string;
  reader: boolean;
  busy: boolean;
  onUse: (quotaOnly: boolean) => void;
}) {
  const p = usePrivacy();
  const { account: a, status: s } = props;
  const ids = accountIdentities(a);
  const aside = s.kind === "kept_aside";
  const pooling = s.kind !== "off" && !aside && !isQuotaOnly(a) && !keptAside(a, props.kind);
  const pool = pooling
    ? props.all
        .filter(
          (x) =>
            x.id !== a.id &&
            x.extension === a.extension &&
            !x.disabled &&
            !isQuotaOnly(x) &&
            (x.kind ?? "") === (a.kind ?? ""),
        )
        .map((x) => ({ id: x.id, name: props.nameOf(x) }))
        .sort((x, y) => x.name.localeCompare(y.name))
    : [];
  return (
    <section class="account-section" aria-labelledby="account-use">
      <div class="account-section-head">
        <h2 id="account-use">{t("use")}</h2>
      </div>
      <div class="account-card account-use-card">
        {aside && s.sentence && (
          <p class="account-use-line account-use-aside">
            {p.text(s.sentence, ids)} <a href="#/routing">{t("routing")}</a>
          </p>
        )}
        <dl class="account-facts">
          {a.extension && (
            <Fact label={t("order")}>
              <a href="#/routing">{orderWord(a, props.all)}</a>
            </Fact>
          )}
          {pooling &&
            (pool.length > 0 ? (
              <Fact label={t("pool")}>
                <ul class="account-pool">
                  {pool.map((x) => (
                    <li key={x.id}>
                      <a class="account-pool-chip" href={accountHref(x.id)}>
                        {x.name}
                      </a>
                    </li>
                  ))}
                </ul>
              </Fact>
            ) : (
              <Fact label={t("pool")}>{t("poolAlone")}</Fact>
            ))}
          {a.source === "login" && (
            <Fact label={t("useLabel")}>
              <UseFor account={a} reader={props.reader} busy={props.busy} onChange={props.onUse} />
            </Fact>
          )}
        </dl>
      </div>
    </section>
  );
}

function Fact(props: { label: string; sub?: ComponentChildren; children: ComponentChildren }) {
  return (
    <div class="account-fact">
      <dt>{props.label}</dt>
      <dd>
        <div class="account-fact-value">{props.children}</div>
        {props.sub}
      </dd>
    </div>
  );
}

const MOVE_WORDS = {
  key: { about: "moveAboutKey", text: "moveTextKey", now: "moveNowKey", pending: "movePendingKey" },
  token: { about: "moveAbout", text: "moveText", now: "moveNow", pending: "movePending" },
  other: { about: "moveAboutOther", text: "moveTextOther", now: "moveNow", pending: "movePending" },
} as const;

function moveWords(a: Account) {
  if (a.kind === "api_key") return MOVE_WORDS.key;
  return a.kind === "oauth" ? MOVE_WORDS.token : MOVE_WORDS.other;
}

function MoveToHome(props: { account: Account; name: string; reload: () => void; onMoved: () => void }) {
  const { api } = useKit();
  const link = useLoad("link", api.linkStatus);
  const act = useRun(props.reload);
  const p = usePrivacy();
  const [asking, setAsking] = useState(false);
  const home = p.id(homeName(link.data?.home));
  const words = moveWords(props.account);
  if (props.account.moving) {
    return (
      <section class="account-move" data-part="account-move">
        <p class="muted">{t(words.pending)}</p>
      </section>
    );
  }
  if (link.data?.state !== "linked" || !home) return null;
  const online = link.data.connection === "online";
  return (
    <section class="account-move" data-part="account-move">
      <p class="muted">{t(words.about)}</p>
      {!online && <p class="muted">{t("moveOffline", { home })}</p>}
      <div class="actions">
        <Button disabled={act.busy || !online} onClick={() => setAsking(true)}>
          {t("moveToHome")}
        </Button>
      </div>
      {act.error && <Notice tone="danger">{p.text(act.error)}</Notice>}
      {asking && (
        <ConfigDialog title={t("moveTitle", { name: props.name })} close={() => setAsking(false)}>
          <p>{t(words.text, { home })}</p>
          {act.error && <Notice tone="danger">{p.text(act.error)}</Notice>}
          <div class="actions">
            <Button
              variant="primary"
              disabled={act.busy}
              onClick={() =>
                act.run(
                  () => api.moveToHome(props.account.id),
                  () => {
                    setAsking(false);
                    props.onMoved();
                  },
                )
              }
            >
              {t(words.now)}
            </Button>
            <Button onClick={() => setAsking(false)}>{t("cancel")}</Button>
          </div>
        </ConfigDialog>
      )}
    </section>
  );
}

function More(props: {
  all: readonly Account[];
  account: Account;
  name: string;
  ids: readonly string[];
  broken: boolean;
  reload: () => void;
  onSaved: (notice: string) => void;
  onMoved: () => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const a = props.account;
  const act = useRun(props.reload);
  const [removing, setRemoving] = useState(false);
  return (
    <>
      <details
        class="account-more card"
        data-part="account-more"
        open={props.broken || new URLSearchParams(location.hash.split("?")[1] ?? "").has("alias")}
      >
        <summary>
          <span class="account-more-icon" aria-hidden="true">
            <Icon name="settings" size={16} />
          </span>
          <span class="account-more-text">
            <span class="account-more-title">{t("more")}</span>
            <span class="account-more-hint muted">{t("moreHint")}</span>
          </span>
          <span class="account-more-chevron" aria-hidden="true">
            <Icon name="chevronDown" size={16} />
          </span>
        </summary>
        <div class="account-more-body">
          {!props.broken && (
            <div class="account-about">
              <About account={a} ids={props.ids} />
            </div>
          )}
          {!props.broken && (
            <>
              <AccountSettings account={a} />
              {a.source !== "home" && (
                <div class="account-change-actions">
                  <AccountEdit
                    account={a}
                    name={props.name}
                    onChanged={() => {
                      props.onSaved(t("saved"));
                      props.reload();
                    }}
                    disabled={act.busy}
                  />
                  {a.source === "config" && (
                    <span class="muted">
                      {a.edit_in_file ? p.text(a.edit_in_file, props.ids) : t("savedInFile")}{" "}
                      <a href={`#/settings/config-file?account=${encodeURIComponent(a.id)}`}>
                        {t("openSettingsFile")}
                      </a>
                    </span>
                  )}
                </div>
              )}
            </>
          )}
          {!props.broken && <AccountTools account={a} onChanged={props.reload} />}
          {!props.broken && a.source === "login" && (
            <MoveToHome account={a} name={props.name} reload={props.reload} onMoved={props.onMoved} />
          )}
          {a.source === "login" && (
            <div class="account-remove">
              <p class="muted">{t("removeHint")}</p>
              <BaseButton variant="danger" icon="trash" disabled={act.busy} onClick={() => setRemoving(true)}>
                {t("remove")}
              </BaseButton>
            </div>
          )}
          {act.error && <Notice tone="danger">{p.text(act.error, props.ids)}</Notice>}
        </div>
      </details>
      {removing && (
        <ConfigDialog title={t("removeTitle", { name: props.name })} close={() => setRemoving(false)}>
          <p>{t("removeText")}</p>
          <LastShared accounts={[a]} all={props.all} />
          {act.error && <Notice tone="danger">{p.text(act.error, props.ids)}</Notice>}
          <div class="actions">
            <Button
              variant="danger"
              disabled={act.busy}
              onClick={() =>
                act.run(
                  () => api.removeAccount(a.id),
                  () => {
                    location.hash = "#/accounts";
                  },
                )
              }
            >
              {t("removeNow")}
            </Button>
            <Button onClick={() => setRemoving(false)}>{t("cancel")}</Button>
          </div>
        </ConfigDialog>
      )}
    </>
  );
}

function About(props: { account: Account; ids: readonly string[] }) {
  const p = usePrivacy();
  const a = props.account;
  const signedOut = a.state === "reauth_required" || a.state === "on_hold" || leftOut(a) === "needs_login";
  const sign =
    a.kind === "api_key"
      ? undefined
      : a.renewal_error
        ? t("couldNotRenew", { error: p.text(a.renewal_error.message, props.ids) ?? "" })
        : signedOut
          ? undefined
          : a.refreshable
            ? t("renews")
            : a.expires_at
              ? rich(t("ends"), { when: when(a.expires_at) })
              : undefined;
  return (
    <Facts
      rows={[
        [t("signsInWith"), signsInWith(a) || undefined],
        [t("signIn"), sign],
        [t("added"), when(a.created_at)],
        [
          t("knownAs"),
          a.public_id && a.public_id !== a.id ? <span class="mono">{a.public_id}</span> : undefined,
        ],
      ]}
    />
  );
}

function SectionFailed(props: {
  text: string;
  error?: string;
  ids: readonly string[];
  onRetry: () => unknown;
}) {
  const p = usePrivacy();
  return (
    <p class="account-failed" role="alert" title={p.text(props.error, props.ids)}>
      <span>{props.text}</span> <Button onClick={props.onRetry}>{tryAgainWord()}</Button>
    </p>
  );
}

function Week(props: { account: string; usage: UsageSummary; devices?: Device[]; ids: readonly string[] }) {
  const { usage } = props;
  const p = usePrivacy();
  const top = usage.models
    .filter((m) => m.total_requests > 0)
    .sort((x, y) => y.total_requests - x.total_requests)
    .slice(0, WEEK_MODELS);
  return (
    <div class="account-card account-week" data-part="account-week">
      <p class="account-week-summary">
        {rich(t("weekLine", { count: usage.total_requests }), {
          total: <strong>{usage.total_requests.toLocaleString()}</strong>,
          percent: <strong>{succeededPercent(usage.success_count, usage.total_requests)}</strong>,
        })}
      </p>
      <AccountComputerUsage account={props.account} usage={usage} devices={props.devices} />
      {top.length > 0 && (
        <ul class="account-week-models">
          {top.map((m) => (
            <li key={m.name} class="account-week-model">
              <span class="account-week-name" title={p.text(m.name, props.ids)}>
                {p.text(m.name, props.ids)}
              </span>
              <span class="account-week-count">{m.total_requests.toLocaleString()}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function SignInAgain(props: { account: Account; onDone: (moveCancelled: boolean) => void }) {
  const { api } = useKit();
  const p = usePrivacy();
  const a = props.account;
  const methods = useLoad("loginMethods", api.loginMethods);
  const [chosen, setChosen] = useState<LoginMethod>();
  const [attempt, setAttempt] = useState(0);
  const proxy = useLoginProxy();
  const [replacing, setReplacing] = useState(false);
  const [startedWith, setStartedWith] = useState("");
  const all = methods.data?.extensions.find((e) => e.extension === a.extension)?.methods ?? [];
  const fitting = all.filter((m) =>
    a.kind === "api_key" ? payKind(m) === "key" : a.kind === "oauth" ? payKind(m) !== "key" : true,
  );
  const available = fitting.length > 0 ? fitting : all;
  const method = chosen ?? (available.length === 1 ? available[0] : undefined);
  const provider = providerName(a.extension);
  return (
    <section
      class="account-section card account-sign-in"
      data-part="account-sign-in"
      aria-labelledby="account-sign-in"
    >
      <h2 id="account-sign-in">{t("signInAgain")}</h2>
      {methods.phase === "loading" && <p class="muted">{t("loadingMethods")}</p>}
      {methods.phase === "failed" && !methods.data && (
        <StatePane
          kind="failed"
          title={t("methodsFailed")}
          details={methods.error}
          primary={{ label: t("tryAgain"), onClick: methods.reload }}
        />
      )}
      {methods.data && available.length === 0 && (
        <p>
          {t("noMethods", { provider })} <a href="#/extensions">{t("openExtensions")}</a>
        </p>
      )}
      {!method && available.length > 1 && (
        <>
          <p>{t("chooseWay", { provider })}</p>
          <ul class="method-list" aria-label={t("methods")}>
            {available.map((m) => {
              const label = m.label || m.method;
              return (
                <li key={m.method} class="method" data-part="method">
                  <div class="method-row">
                    <span class="method-text">
                      <strong>{label}</strong>
                      <span class="muted">{methodWords(m)}</span>
                    </span>
                    <BaseButton
                      label={t("startMethod", { method: label })}
                      onClick={() => {
                        if (!proxy.ready()) return;
                        setStartedWith(proxy.url);
                        setChosen(m);
                      }}
                    >
                      {t("start")}
                    </BaseButton>
                  </div>
                </li>
              );
            })}
          </ul>
        </>
      )}
      {method && (
        <LoginFlow
          key={`${method.method}/${attempt}`}
          extension={a.extension ?? ""}
          method={method}
          existingAccountId={a.id}
          identities={accountIdentities(a)}
          keptInputs={Object.keys(a.settings ?? {})}
          loginProxy={proxy.url}
          beforeStart={proxy.ready}
          replacing={replacing}
          onSuccess={(_id, _updated, login) => props.onDone(login?.move_cancelled === true)}
          onReset={() => {
            setReplacing(false);
            if (available.length > 1) {
              setChosen(undefined);
              setAttempt((n) => n + 1);
            } else location.hash = accountHref(a.id);
          }}
        />
      )}
      {available.length > 0 && (
        <LoginProxy proxy={proxy}>
          {method && (method.inputs ?? []).length === 0 && proxy.url !== startedWith && (
            <div>
              <BaseButton
                onClick={() => {
                  if (!proxy.ready()) return;
                  setStartedWith(proxy.url);
                  setReplacing(true);
                  setAttempt((n) => n + 1);
                }}
              >
                {t("restartThroughProxy")}
              </BaseButton>
            </div>
          )}
        </LoginProxy>
      )}
      {methods.error && methods.data && <Notice tone="warn">{p.text(methods.error)}</Notice>}
    </section>
  );
}

type Use = "requests" | "quota";

function UseFor(props: {
  account: Account;
  reader: boolean;
  busy: boolean;
  onChange: (quotaOnly: boolean) => void;
}) {
  const a = props.account;
  if (props.reader) {
    return (
      <p class="account-use muted" data-part="account-use">
        {t("readerOnly", { provider: providerName(a.extension) })}
      </p>
    );
  }
  const value: Use = isQuotaOnly(a) ? "quota" : "requests";
  return (
    <div class="account-use" data-part="account-use">
      <SegmentedControl<Use>
        label={t("useChoice")}
        choices={[
          { value: "requests", label: t("useForRequests") },
          { value: "quota", label: t("onlyQuota") },
        ]}
        value={value}
        disabled={props.busy}
        onChange={(next) => {
          if (next !== value) props.onChange(next === "quota");
        }}
      />
    </div>
  );
}
