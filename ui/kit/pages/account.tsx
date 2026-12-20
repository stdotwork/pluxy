import type { ComponentChildren } from "preact";
import { useEffect, useMemo, useState } from "preact/hooks";
import {
  type Account,
  type Chain,
  type LoginMethod,
  leftOut,
  type Package,
  problem,
  type QuotaLimit,
  type QuotaReply,
  quotaReaders,
  runningExtensions,
  type Status,
  type UsageGroup,
} from "../api";
import type { UsageSummary } from "../api/usage";
import type { UsageEventsReply } from "../api/usageEvents";
import { Button as BaseButton, PlanPill, SegmentedControl, StateChip, type Tone, WindowMeter } from "../base";
import { MeterKey } from "../base/meter";
import { suggestionFits } from "../extensions/applies";
import { Slot } from "../extensions/slot";
import type { Reply } from "../host";
import { Icon, type IconName } from "../icons";
import { LoginFlow } from "../loginFlow";
import { LoginProxy, useLoginProxy } from "../loginProxy";
import {
  type AccountStatus,
  accountHref,
  accountStatus,
  FixButton,
  forgetWindow,
  isQuotaOnly,
  keepWindow,
  keptAside,
  leftPercent,
  Placeholder,
  ProviderMark,
  providerColour,
  providerId,
  providerName,
  RefreshButton,
  RequestRow,
  StatePane,
  statusTone,
  tryAgainWord,
  useFix,
  useNaming,
  useShownAfter,
  useWindows,
  type Windows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { clockText, fullTime } from "../time";
import { BUSY_SHOWS_AFTER_MS, Button, Facts, Notice, PageHead, useKit, useLoad, usePoll, when } from "../ui";
import {
  balanceLabel,
  isBalanceLimit,
  limitTitle,
  paceOf,
  paidUsageReason,
  resetLabel,
} from "./account.helpers";
import { AccountEdit, AccountSettings } from "./accountSettings";
import { ACCOUNTS_POLL_MS, type Reads, RoundNotice, useRound } from "./accounts";
import { nameProblem, orderWord, signsInWith } from "./accounts.helpers";
import { AccountTools } from "./accountTools";
import { succeededPercent } from "./activity";
import { methodWords, payKind } from "./addAccount";
import { BankedResets } from "./bankedResets";
import { ConfigDialog } from "./configDialog";
import { believableReset, planOf } from "./home.helpers";
import { groupTiers, servingKind } from "./routing.helpers";

const MOVE_POLL_MS = 500;
const MOVE_WAIT_MS = 20_000;

const t = strings("account", {
  fromExtensions: "From extensions",
  title: "Account",
  loading: "Loading accounts…",
  failed: "Could not read the accounts.",
  notFound: "This account is not in pluxy.",
  notFoundText: "It may have been removed.",
  movingTitle: "Moving to your home…",
  movingText:
    "Your home takes the account and lends it back to this pluxy. This page shows it as soon as it arrives.",
  back: "Back to accounts",
  subscription: "{provider} subscription",
  apiKey: "{provider} API key, paid per use",
  otherKind: "{provider} account",
  inFile: "Set in pluxy's settings file",
  fromHome: "From your home",
  moveToHome: "Move to home",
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
  managedOnHome:
    "Managed on your home {home}. Sign in again, change or remove it there; here you can turn it off and on.",
  managedOnYourHome:
    "Managed on your home. Sign in again, change or remove it there; here you can turn it off and on.",
  said: "{provider} said: “{error}”",
  saidAt: "{provider} said: “{error}”, {when}",
  brokenFix:
    "Remove it and add it again. If you have a copy of its file, put it back and restart pluxy instead.",
  details: "Details",
  openSettingsFile: "Open the settings file",
  use: "How pluxy uses it",
  useChoice: "What pluxy does with it",
  useLabel: "Use",
  pool: "Pool",
  poolHow: "pluxy shares {provider} requests between them and moves on when one runs out.",
  poolAlone: "Only this account",
  onlyOne: "pluxy sends {provider} requests to it.",
  backupTier: "It is a backup: pluxy uses it when the accounts before it can't take a request.",
  routing: "Change in Routing",
  limits: "Quota",
  noLimit: "No limit",
  gauge: "{account}, {name}",
  subscriptionEnds: "Subscription ends {date}",
  readAt: "Read at {time}",
  notRead: "pluxy reads its quota while it can take requests.",
  reading: "Reading quota…",
  none: "No quota reported",
  notReported: "{provider} doesn't report quota for it.",
  paidPerUse: "An API key is paid per use, so it has no quota to show.",
  unavailable: "Couldn't read its quota.",
  signIn: "Sign-in",
  signsInWith: "Signs in with",
  renews: "Stays signed in by itself",
  couldNotRenew: "Could not renew: {error}",
  ends: "Ends {when}",
  order: "Order",
  rightNow: "Right now",
  underWay: { one: "{count} request under way", other: "{count} requests under way" },
  added: "Added",
  knownAs: "Known to tools as",
  week: "This week",
  weekLine: {
    one: "{total} request · {percent} succeeded",
    other: "{total} requests · {percent} succeeded",
  },
  byModel: "Requests by model",
  seeRequests: "See its requests",
  noWeek: "No requests in the last 7 days.",
  weekFailed: "Could not read this week's requests.",
  latest: "Latest requests",
  latestFailed: "Could not read the latest requests.",
  statusUnread: "Could not check which AI services are running.",
  rename: "Rename",
  renameTitle: "Rename {name}",
  name: "Name",
  save: "Save",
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
  useForRequestsHelp: "pluxy sends your coding tools' requests through it and shows its quota.",
  onlyQuotaHelp: "pluxy shows its quota and sends it no requests.",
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

type Round = {
  accounts: { accounts: Account[] };
  status: Status;
  week: UsageSummary;
  latest: UsageEventsReply;
  chains: { chains: Chain[] };
  packages: { packages: Package[] };
};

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
  const { api } = useKit();
  const filter = { since: "7d", account: props.id, model: "", provider: "", key_id: "", failed: "" };
  const { reads, run, again } = useRound<Round>(
    {
      accounts: api.accounts,
      status: api.status,
      week: () => api.usage(`since=7d&account=${encodeURIComponent(props.id)}`),
      latest: () => api.usageEventsBefore(filter, 0, 6),
      chains: api.chains,
      packages: api.packages,
    },
    ACCOUNTS_POLL_MS,
  );
  const accounts = reads.accounts;
  const list = accounts.data?.accounts;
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
          <PageHead title={t("title")} />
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
        <PageHead title={t("title")} />
        <StatePane kind="empty" title={t("notFound")} primary={{ label: t("back"), href: "#/accounts" }}>
          <p>{t("notFoundText")}</p>
        </StatePane>
      </>
    );
  }
  return (
    <Loaded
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

function useRun(reload: () => void) {
  const { unauthorized } = useKit();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const run = async (call: () => Promise<Reply<unknown>>, then?: () => void) => {
    setBusy(true);
    setError(undefined);
    const r = await call();
    setBusy(false);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) return setError(why);
    reload();
    then?.();
  };
  return { busy, error, run };
}

const kindLine = (a: Account) => {
  const provider = providerName(a.extension);
  const kind =
    a.kind === "oauth"
      ? t("subscription", { provider })
      : a.kind === "api_key"
        ? t("apiKey", { provider })
        : t("otherKind", { provider });
  if (a.source === "config") return `${kind} · ${t("inFile")}`;
  if (a.source === "home") return `${kind} · ${t("fromHome")}`;
  return kind;
};

const kindIcon = (a: Account): IconName => {
  if (a.source === "home") return "home";
  if (a.source === "config") return "file";
  return a.kind === "api_key" ? "key" : "user";
};

const CALLOUT_ICON: Record<Tone, IconName> = {
  good: "checkCircle",
  warn: "alert",
  bad: "xCircle",
  info: "clock",
  muted: "circlePause",
};

function Loaded(props: {
  account: Account;
  all: Account[];
  part: string;
  name: string;
  nameOf: (a: Account) => string;
  byId: (id: string) => string;
  reads: Reads<Round>;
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
  const s = accountStatus(
    a,
    {
      now,
      running,
      unchecked: statusFailed,
      servingKind: kind,
      chains: chains.data?.chains,
      packages: packages.data?.packages,
    },
    w?.state === "read" ? w.limits : undefined,
  );
  const keys = useLoad(api.clientKeys);
  const reload = () => void props.again();
  const fix = useFix(props.again);
  const act = useRun(reload);
  const [notice, setNotice] = useState<string>();
  const [renaming, setRenaming] = useState(false);
  const signingIn = props.part === "sign-in" && a.source === "login";
  const broken = s.kind === "unreadable";
  const stale = [accounts, status, week, latest].some((r) => r.phase === "failed" && r.data !== undefined);
  const plan = planOf(a, w);
  const on = !a.disabled && leftOut(a) !== "banned";
  const reader = !!a.extension && quotaReaders(packages.data?.packages ?? []).has(a.extension);

  const weekCard = (
    <section class="account-section card account-week-card" aria-labelledby="account-week">
      <div class="account-section-head">
        <h2 id="account-week">{t("week")}</h2>
        {(week.data?.total_requests ?? 0) > 0 && (
          <a class="account-onward" href={`#/requests?account=${encodeURIComponent(a.id)}`}>
            {t("seeRequests")}
            <Icon name="chevron" size={12} />
          </a>
        )}
      </div>
      {week.data ? (
        <Week
          total={week.data.total_requests}
          succeeded={week.data.success_count}
          models={week.data.models}
          ids={accountIdentities(a)}
        />
      ) : week.phase === "failed" ? (
        <SectionFailed text={t("weekFailed")} error={week.error} ids={ids} onRetry={props.run} />
      ) : (
        <div role="status" aria-busy="true">
          <Placeholder rows={3} />
        </div>
      )}
    </section>
  );
  const hasLatest = (latest.data?.events.length ?? 0) > 0 || (latest.phase === "failed" && !latest.data);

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
                <BaseButton
                  size="small"
                  icon="circlePause"
                  busy={act.busy}
                  onClick={() => act.run(() => api.setDisabled(a.id, true))}
                >
                  {t("turnOff")}
                </BaseButton>
              ) : null}
            </>
          ) : (a.source === "config" || a.source === "home") && on ? (
            <BaseButton
              size="small"
              icon="circlePause"
              busy={act.busy}
              onClick={() => act.run(() => api.setDisabled(a.id, true))}
            >
              {t("turnOff")}
            </BaseButton>
          ) : undefined
        }
      />
      <RoundNotice
        reads={[accounts, status, week, latest]}
        unread={s.kind === "unchecked" ? [t("statusUnread")] : []}
        ids={ids}
        onRetry={props.run}
      />
      <div class="account-fade">
        <header class="account-hero" data-part="account-opening">
          <ProviderMark extension={a.extension} />
          <div class="account-hero-text">
            <h2 class="account-hero-name">{props.name}</h2>
            <div class="account-hero-chips">
              <StateChip tone={statusTone(s.group)}>{s.word}</StateChip>
              {plan && <PlanPill name={plan.name} step={plan.step} about={plan.about} />}
              {a.source === "home" && <StateChip tone="info">{t("fromHome")}</StateChip>}
            </div>
            <p class="account-hero-kind">
              <Icon name={kindIcon(a)} size={14} />
              <span>{kindLine(a)}</span>
            </p>
          </div>
        </header>
        {a.source === "home" && <ManagedOnHome />}
        {act.error && <Notice tone="danger">{p.text(act.error, ids)}</Notice>}
        {notice && <Notice tone="ok">{notice}</Notice>}
        <Callout account={a} status={s} name={props.name} ids={ids} signingIn={signingIn} run={fix} />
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
            {w && (
              <section class="account-section account-limits-card" aria-labelledby="account-limits">
                <div class="account-section-head">
                  <h2 id="account-limits">{t("limits")}</h2>
                  {w.at !== undefined && a.kind !== "api_key" && (
                    <span class="account-read muted">
                      <span>{t("readAt", { time: clockText(w.at, now) })}</span>
                      <RefreshButton
                        onClick={() => {
                          forgetWindow(a.id);
                          setRefreshed((n) => n + 1);
                        }}
                      />
                    </span>
                  )}
                </div>
                <LimitList
                  w={w}
                  name={props.name}
                  account={a}
                  exhausted={s.condition.kind === "exhausted"}
                  ids={ids}
                  now={now}
                  resetDone={(quota) => {
                    if (quota) keepWindow(a.id, { status: 200, body: quota });
                    else forgetWindow(a.id);
                    setRefreshed((n) => n + 1);
                  }}
                />
              </section>
            )}
            {hasLatest ? (
              <div class="account-columns">
                {weekCard}
                <section class="account-section card account-latest-card" aria-labelledby="account-latest">
                  <div class="account-section-head">
                    <h2 id="account-latest">{t("latest")}</h2>
                  </div>
                  {latest.data ? (
                    <div class="account-requests">
                      {latest.data.events.map((e) => (
                        <RequestRow
                          key={e.seq}
                          event={e}
                          name={props.byId}
                          keys={keys.data?.keys}
                          packages={packages.data?.packages}
                        />
                      ))}
                    </div>
                  ) : (
                    <SectionFailed
                      text={t("latestFailed")}
                      error={latest.error}
                      ids={ids}
                      onRetry={props.run}
                    />
                  )}
                </section>
              </div>
            ) : (
              weekCard
            )}
          </>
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
            setRenaming(false);
            setNotice(t("saved"));
            reload();
          }}
        />
      )}
    </article>
  );
}

function Callout(props: {
  account: Account;
  status: AccountStatus;
  name: string;
  ids: readonly string[];
  signingIn: boolean;
  run: ReturnType<typeof useFix>;
}) {
  const p = usePrivacy();
  const { account: a, status: s } = props;
  const plain = s.kind === "serving" && !s.sentence;
  if (plain || s.kind === "kept_aside" || s.kind === "quota_only") return null;
  const failing = s.group === "needs" || s.group === "waiting";
  const error = failing ? a.last_error : undefined;
  const provider = providerName(a.extension);
  const configKey = s.kind === "key_refused" && a.source === "config";
  const selfLink = s.fix?.kind === "link" && s.fix.href === accountHref(a.id);
  const showFix = s.fix && !selfLink && !(props.signingIn && s.fix.kind === "link");
  const tone = statusTone(s.group);
  return (
    <section class="account-callout" data-part="account-callout" data-tone={tone} aria-label={s.word}>
      <span class="account-callout-icon" aria-hidden="true">
        <Icon name={CALLOUT_ICON[tone]} size={16} />
      </span>
      <div class="account-callout-text">
        {s.sentence && <p class="account-callout-sentence">{p.text(s.sentence, props.ids)}</p>}
        {error && (
          <p class="account-said muted">
            {a.last_error_at
              ? rich(t("saidAt", { provider, error: p.text(error.message, props.ids) ?? "" }), {
                  when: when(a.last_error_at),
                })
              : t("said", { provider, error: p.text(error.message, props.ids) ?? "" })}
          </p>
        )}
        {s.kind === "unreadable" && (
          <>
            <p>{t("brokenFix")}</p>
            {a.health?.why && (
              <details class="account-details">
                <summary>{t("details")}</summary>
                <pre class="mono">{p.text(a.health.why, props.ids)}</pre>
              </details>
            )}
          </>
        )}
      </div>
      {(configKey || showFix) && (
        <div class="account-callout-actions">
          {configKey ? (
            <a
              class="b-button"
              data-part="button"
              data-variant="primary"
              data-size="medium"
              href={`#/settings/config-file?account=${encodeURIComponent(a.id)}`}
            >
              <span class="b-button-text">{t("openSettingsFile")}</span>
            </a>
          ) : s.fix ? (
            <FixButton account={a} fix={s.fix} name={props.name} size="medium" run={props.run} />
          ) : null}
        </div>
      )}
    </section>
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
  const provider = providerName(a.extension);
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
  const tiers = groupTiers(props.all.filter((x) => x.extension === a.extension && !isQuotaOnly(x)));
  const backup =
    pooling && tiers.length > 1 && tiers.findIndex((tier) => tier.accounts.some((x) => x.id === a.id)) > 0;
  return (
    <section class="account-section card account-use-card" aria-labelledby="account-use">
      <h2 id="account-use">{t("use")}</h2>
      {aside && s.sentence && (
        <p class="account-use-line account-use-aside">
          {p.text(s.sentence, ids)} <a href="#/settings/routing">{t("routing")}</a>
        </p>
      )}
      <dl class="account-facts">
        {a.extension && (
          <Fact
            label={t("order")}
            sub={backup ? <span class="account-use-line">{t("backupTier")}</span> : undefined}
          >
            <a href="#/settings/routing">{orderWord(a, props.all)}</a>
          </Fact>
        )}
        {pooling &&
          (pool.length > 0 ? (
            <Fact label={t("pool")} sub={<span class="account-use-line">{t("poolHow", { provider })}</span>}>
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
            <Fact label={t("pool")} sub={<span class="account-use-line">{t("onlyOne", { provider })}</span>}>
              {t("poolAlone")}
            </Fact>
          ))}
        {a.source === "login" && (
          <Fact label={t("useLabel")}>
            <UseFor account={a} reader={props.reader} busy={props.busy} onChange={props.onUse} />
          </Fact>
        )}
        {!!a.active_requests && (
          <Fact label={t("rightNow")}>{t("underWay", { count: a.active_requests })}</Fact>
        )}
      </dl>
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
  const link = useLoad(api.linkStatus);
  const act = useRun(props.reload);
  const [asking, setAsking] = useState(false);
  const home = link.data?.home?.name || link.data?.home?.address;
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
      {act.error && <Notice tone="danger">{act.error}</Notice>}
      {asking && (
        <ConfigDialog title={t("moveTitle", { name: props.name })} close={() => setAsking(false)}>
          <p>{t(words.text, { home })}</p>
          {act.error && <Notice tone="danger">{act.error}</Notice>}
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

function ManagedOnHome() {
  const { api } = useKit();
  const link = useLoad(api.linkStatus);
  const home = link.data?.home?.name || link.data?.home?.address;
  return (
    <p class="muted account-managed" data-part="account-managed">
      {home ? t("managedOnHome", { home }) : t("managedOnYourHome")}
    </p>
  );
}

function More(props: {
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

function LimitNote(props: { limit: QuotaLimit; reason?: string }) {
  const text = [props.limit.note, props.reason].filter(Boolean).join(" ");
  return text ? <p class="account-limit-note">{text}</p> : null;
}

function AccountLimit(props: {
  limit: QuotaLimit;
  exhausted: boolean;
  now: number;
  colour: string;
  reason?: string;
}) {
  const l = props.limit;
  if (isBalanceLimit(l)) {
    const b = balanceLabel(l);
    return (
      <div class="account-limit account-balance">
        <span class="account-limit-name" title={b.title}>
          {b.title}
        </span>
        <span class="account-balance-value">{b.value}</span>
        <LimitNote limit={l} reason={props.reason} />
      </div>
    );
  }
  const title = limitTitle(l);
  const left = leftPercent(l);
  const pace = props.exhausted ? undefined : paceOf(l, props.now);
  if (left === undefined) {
    const reset = resetLabel(l, props.now);
    return (
      <div class="account-limit account-limit-plain">
        <span class="account-limit-name" title={title}>
          {title}
        </span>
        <span class="account-limit-right">
          {l.unlimited && <span class="account-limit-value">{t("noLimit")}</span>}
          {reset &&
            (reset.at ? (
              <time class="account-limit-reset" dateTime={reset.at.toISOString()} title={fullTime(reset.at)}>
                {reset.text}
              </time>
            ) : (
              <span class="account-limit-reset">{reset.text}</span>
            ))}
        </span>
        <LimitNote limit={l} reason={props.reason} />
      </div>
    );
  }
  return (
    <div class="account-limit" title={title}>
      <WindowMeter
        label={title}
        source={{
          kind: "one",
          reading: {
            usedPercent: 100 - left,
            exhausted: props.exhausted,
            resetsAt: believableReset(l, props.now),
            windowMs: (l.window_seconds ?? 0) * 1000,
          },
        }}
        now={props.now}
        colour={props.colour}
      />
      {pace?.text && (
        <p class="account-limit-pace" data-pace={pace.kind}>
          {pace.text}
        </p>
      )}
      <LimitNote limit={l} reason={props.reason} />
    </div>
  );
}

function LimitsEmpty(props: { icon: IconName; text: string; title?: string; busy?: boolean }) {
  return (
    <div
      class="account-limits-empty"
      role={props.busy ? "status" : undefined}
      aria-busy={props.busy ? "true" : undefined}
      title={props.title}
    >
      <span class="account-limits-empty-icon" aria-hidden="true">
        <Icon name={props.icon} size={16} />
      </span>
      <p class="muted">{props.text}</p>
    </div>
  );
}

function LimitList(props: {
  w?: Windows;
  name: string;
  account: Account;
  exhausted: boolean;
  ids: readonly string[];
  now: number;
  resetDone: (quota: QuotaReply | null) => void;
}) {
  const p = usePrivacy();
  const w = props.w;
  const a = props.account;
  if (!w) return <p class="muted">{t("notRead")}</p>;
  const noneText =
    a.kind === "api_key"
      ? t("paidPerUse")
      : a.extension
        ? t("notReported", { provider: providerName(a.extension) })
        : t("none");
  const hasFoot = w.endsAt !== undefined;
  return (
    <div class="account-limits" data-part="limits" data-state={w.state}>
      <MeterKey />
      {w.state === "reading" && <LimitsEmpty icon="loader" text={t("reading")} busy />}
      {w.state === "none" && <LimitsEmpty icon={a.kind === "api_key" ? "coins" : "gauge"} text={noneText} />}
      {w.state === "failed" && (
        <LimitsEmpty icon="alertCircle" text={t("unavailable")} title={p.text(w.error, props.ids)} />
      )}
      {w.limits.map((l) => (
        <AccountLimit
          key={l.id}
          limit={l}
          exhausted={props.exhausted}
          now={props.now}
          colour={providerColour(a.extension)}
          reason={l.paid ? paidUsageReason(w.limits, a.spend_paid_usage === true, props.now) : undefined}
        />
      ))}
      {w.resets && <BankedResets account={a} name={props.name} resets={w.resets} done={props.resetDone} />}
      {hasFoot && (
        <div class="account-limits-foot">
          {w.endsAt !== undefined && (
            <span>
              <Icon name="clock" size={14} />
              {rich(t("subscriptionEnds"), { date: when(w.endsAt) })}
            </span>
          )}
        </div>
      )}
    </div>
  );
}

function Week(props: { total: number; succeeded: number; models: UsageGroup[]; ids: readonly string[] }) {
  const p = usePrivacy();
  if (props.total === 0) return <p class="muted account-week-none">{t("noWeek")}</p>;
  const percent = succeededPercent(props.succeeded, props.total);
  const top = props.models
    .filter((m) => m.total_requests > 0)
    .sort((x, y) => y.total_requests - x.total_requests)
    .slice(0, 5);
  const most = top[0]?.total_requests ?? 1;
  return (
    <>
      <div class="account-week-figure">
        <p class="account-week-summary">
          {rich(t("weekLine", { count: props.total }), {
            total: <strong class="account-week-total">{props.total.toLocaleString()}</strong>,
            percent: <strong>{percent}</strong>,
          })}
        </p>
        <span class="account-week-split" aria-hidden="true">
          <span
            class="account-week-ok"
            style={{ width: `${Math.min(100, (props.succeeded / props.total) * 100)}%` }}
          />
        </span>
      </div>
      {top.length > 0 && (
        <div class="account-week-models">
          <h3 class="account-micro" id="account-by-model">
            {t("byModel")}
          </h3>
          <ul class="account-bars" aria-labelledby="account-by-model">
            {top.map((m) => (
              <li key={m.name} class="account-bar">
                <span class="account-bar-name mono" title={p.text(m.name, props.ids)}>
                  {p.text(m.name, props.ids)}
                </span>
                <span class="account-bar-count">{m.total_requests.toLocaleString()}</span>
                <span class="account-bar-track" aria-hidden="true">
                  <span class="account-bar-fill" style={{ width: `${(m.total_requests / most) * 100}%` }} />
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </>
  );
}

function SignInAgain(props: { account: Account; onDone: (moveCancelled: boolean) => void }) {
  const { api } = useKit();
  const p = usePrivacy();
  const a = props.account;
  const methods = useLoad(api.loginMethods);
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
      <p class="muted">{t(value === "quota" ? "onlyQuotaHelp" : "useForRequestsHelp")}</p>
    </div>
  );
}

function RenameDialog(props: { account: Account; name: string; close: () => void; saved: () => void }) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [value, setValue] = useState(props.account.label ?? "");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const save = async () => {
    const why = nameProblem(value);
    if (why) return setError(why);
    setBusy(true);
    setError(undefined);
    const r = await api.setAccount(props.account.id, { label: value.trim() });
    setBusy(false);
    if (r.status === 401) return unauthorized();
    const failed = problem(r);
    if (failed !== undefined) return setError(p.text(failed, accountIdentities(props.account)));
    props.saved();
  };
  return (
    <ConfigDialog title={t("renameTitle", { name: props.name })} close={props.close}>
      <form
        class="stack"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <label class="field" data-part="field">
          <span class="label">{t("name")}</span>
          <input
            data-slot="input"
            type="text"
            autocomplete="off"
            value={value}
            aria-invalid={error ? "true" : undefined}
            onInput={(e) => {
              setValue(e.currentTarget.value);
              setError(undefined);
            }}
          />
        </label>
        {error && <Notice tone="danger">{error}</Notice>}
        <div class="actions">
          <Button type="submit" variant="primary" disabled={busy}>
            {t("save")}
          </Button>
          <Button onClick={props.close}>{t("cancel")}</Button>
        </div>
      </form>
    </ConfigDialog>
  );
}

export const accountPage = (): PageDef => ({
  id: "account",
  under: "accounts",
  title: t("title"),
  addresses: ["accounts/"],
  render: () => <AccountPage />,
});
