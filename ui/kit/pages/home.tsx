import type { ComponentChildren } from "preact";
import { useCallback, useContext, useEffect, useRef, useState } from "preact/hooks";
import { type Account, type ClientKey, type Package, problem, runningExtensions, type Status } from "../api";
import type { CoreSettings } from "../api/settings";
import type { Setup } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { usePageFrame } from "../appFrame";
import { Button, clockText, Empty, LinkButton, SegmentedControl } from "../base";
import { Slot } from "../extensions/slot";
import { answerWithin, type Reply } from "../host";
import { Icon, type IconName } from "../icons";
import {
  accountCondition,
  accountFix,
  accountReason,
  type Outcome,
  ProviderMark,
  RefreshButton,
  StaleNotice,
  StatePane,
  tryAgainWord,
  useNaming,
  useOutcome,
  useShownAfter,
  useWindows,
} from "../parts";
import { expireWindows } from "../parts/hooks";
import { accountIdentities, usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { formatTime, fullTime, relativeTime } from "../time";
import {
  BUSY_SHOWS_AFTER_MS,
  HeadContext,
  Notice,
  PageHead,
  useCoreEvents,
  useKit,
  usePoll,
  usePref,
} from "../ui";
import {
  countsLine,
  groupAccounts,
  noAccountsTitle,
  providersOf,
  type Read,
  staleOf,
  usageQuery,
  type Verdict,
  verdictOf,
  weekByProvider,
  weekStart,
} from "./home.helpers";
import { Activity } from "./homeActivity";
import { ProviderCards } from "./homeCards";
import { InFlightNow, READ_MS } from "./homeInFlight";
import { ProviderLanes, PulseHero } from "./homeLanes";
import { LayoutSwitch, useHomeLayout } from "./homeLayout";
import { MeterLegend } from "./homeMeter";
import { isQuotaView, QuotaGlance, type QuotaView, quotaViewChoices, quotaViewLabel } from "./homeQuota";
import { ProviderRows } from "./homeRows";
import { StaleToolsNotice } from "./network";
import { NotSignedIn, notSignedIn } from "./notSignedIn";
import { installOrder, kindTitle } from "./setup.helpers";
import { laterPending, SetupLaterCard } from "./setupLater";

const HOME_KINDS = 4;

const TONE_ICON: Record<Verdict["tone"], IconName> = {
  good: "serving",
  warn: "needsYou",
  bad: "alert",
  muted: "off",
};

const t = strings("home", {
  title: "Home",
  updated: "Updated {when}",
  checking: "Checking pluxy…",
  readLate: "pluxy did not answer in time.",
  noReply: "pluxy sent an empty reply.",
  unreachable: "Cannot reach pluxy.",
  unreachableHelp: "Check that pluxy is running, then try again.",
  noList: "pluxy could not list its accounts.",
  emptyQuestion: "Which AI account should pluxy use?",
  emptySentence:
    "Add the account you pay for, such as Claude, ChatGPT or Gemini. Your coding tools then use it through pluxy, and Home shows what is left.",
  guidedSetup: "Guided setup",
  found: {
    one: "Found on this computer: {tools}. Setup can connect it to pluxy.",
    other: "Found on this computer: {tools}. Setup can connect them to pluxy.",
  },
  moreKinds: "More",
  needsTitle: "Needs you",
  needsMore: { one: "1 more on Accounts", other: "{count} more on Accounts" },
  quota: "Quota",
  allAccounts: "Accounts",
  refused: "pluxy refused the last change to its settings: {error}. The settings from {time} still serve.",
  noReason: "no reason given",
  openConfig: "Open the settings file",
  addTitle: "Add to Home",
  extensionsTitle: "From extensions",
  railTitle: "Activity",
});

export const HOME_POLL_MS = 60_000;
export const HOME_EVENTS = ["account.changed", "core.started"] as const;
export const EVENT_SETTLE_MS = 250;
export const FAILED_READ = 200;
const VIEW_PREF = "home-view";
const NEEDS_SHOWN = 3;

interface Round {
  accounts: Read<Account[]>;
  status: Read<Status>;
  week: Read<UsageSummary>;
  failed: Read<UsageEvent[]>;
  last: Read<UsageEvent[]>;
}

const LOADING: Round = {
  accounts: { phase: "loading" },
  status: { phase: "loading" },
  week: { phase: "loading" },
  failed: { phase: "loading" },
  last: { phase: "loading" },
};

function settle<T, B>(prev: Read<T>, r: Reply<B>, pick: (body: B) => T): Read<T> {
  const error = problem(r);
  if (error === undefined && r.body != null) return { phase: "ready", data: pick(r.body), at: Date.now() };
  return { phase: "failed", data: prev.data, error: error ?? t("noReply"), status: r.status, at: prev.at };
}

const unreachable = (): Reply<never> => ({ status: 0, error: { code: "unreachable", message: "" } });

function useRound() {
  const { api, unauthorized } = useKit();
  const [round, setRound] = useState<Round>(LOADING);
  const inflight = useRef<Promise<void>>(undefined);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const run = useCallback((): Promise<void> => {
    if (inflight.current) return inflight.current;
    setRound((prev) => ({
      ...prev,
      week: { ...prev.week, phase: "loading" },
      failed: { ...prev.failed, phase: "loading" },
      last: prev.last.data?.length ? prev.last : { ...prev.last, phase: "loading" },
    }));
    let refused = false;
    const read = async <T,>(
      request: Promise<Reply<T>>,
      update: (prev: Round, r: Reply<T>) => Partial<Round>,
    ) => {
      const reply = await answerWithin(request, READ_MS, t("readLate")).catch(unreachable);
      if (!live.current || refused) return;
      if (reply.status === 401) {
        refused = true;
        return unauthorized();
      }
      setRound((prev) => ({ ...prev, ...update(prev, reply) }));
    };
    const p = (async () => {
      await Promise.all([
        read(api.accounts(), (prev, r) => ({ accounts: settle(prev.accounts, r, (b) => b.accounts ?? []) })),
        read(api.status(), (prev, r) => ({ status: settle(prev.status, r, (b) => b) })),
        read(api.usage(usageQuery()), (prev, r) => ({ week: settle(prev.week, r, (b) => b) })),
        read(api.usageEventsBefore({ failed: "true", since: weekStart() }, 0, FAILED_READ), (prev, r) => ({
          failed: settle(prev.failed, r, (b) => b.events ?? []),
        })),
        read(api.usageEventsBefore({}, 0, 1), (prev, r) => ({
          last: settle(prev.last, r, (b) => b.events ?? []),
        })),
      ]);
    })().finally(() => {
      inflight.current = undefined;
    });
    inflight.current = p;
    return p;
  }, [api, unauthorized]);
  const again = useCallback(async () => {
    await inflight.current;
    if (live.current) await run();
  }, [run]);
  useEffect(() => {
    void run();
  }, [run]);
  usePoll(run, HOME_POLL_MS);
  const settling = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(settling.current), []);
  useCoreEvents(HOME_EVENTS, (signal) => {
    if (signal.kind !== "event" || document.visibilityState !== "visible") return;
    clearTimeout(settling.current);
    settling.current = setTimeout(() => void again(), EVENT_SETTLE_MS);
  });
  return { round, run, again };
}

function useOnce() {
  const { api } = useKit();
  const [setup, setSetup] = useState<Setup>();
  const [keys, setKeys] = useState<ClientKey[]>();
  const [packages, setPackages] = useState<Package[]>();
  const [settings, setSettings] = useState<CoreSettings>();
  const [settingsRead, setSettingsRead] = useState(0);
  useEffect(() => {
    let live = true;
    api.coreSettings().then((r) => {
      if (live && problem(r) === undefined) setSettings(r.body);
    });
    return () => {
      live = false;
    };
  }, [api, settingsRead]);
  useEffect(() => {
    let live = true;
    api.setup().then((r) => {
      if (live && problem(r) === undefined) setSetup(r.body);
    });
    api.clientKeys().then((r) => {
      if (live && problem(r) === undefined) setKeys(r.body?.keys);
    });
    api.packages().then((r) => {
      if (live && problem(r) === undefined) setPackages(r.body?.packages);
    });
    return () => {
      live = false;
    };
  }, [api]);
  return { setup, keys, packages, settings, readSettings: () => setSettingsRead((n) => n + 1) };
}

function useNow(every = 15_000) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(timer);
  }, [every]);
  return now;
}

function Freshness(props: { at?: number }) {
  const now = useNow();
  if (props.at === undefined) return null;
  return (
    <span class="home-fresh" title={fullTime(new Date(props.at))}>
      {t("updated", { when: relativeTime(new Date(props.at), Math.max(now, props.at)) })}
    </span>
  );
}

function Skeleton() {
  const shown = useShownAfter(BUSY_SHOWS_AFTER_MS);
  if (!shown) return null;
  return (
    <div class="home-skeleton" aria-hidden="true">
      <i class="skeleton-line" />
      <i class="skeleton-card" />
      <i class="skeleton-card" />
    </div>
  );
}

function StatusLine(props: { verdict: Verdict; facts: string; children?: ComponentChildren }) {
  const { verdict } = props;
  return (
    <header class="home-status" data-part="home-status" data-verdict={verdict.kind} data-tone={verdict.tone}>
      <span class="home-status-icon" aria-hidden="true">
        <Icon name={TONE_ICON[verdict.tone]} size={16} />
      </span>
      <div class="home-status-text">
        <h2 class="home-headline">{verdict.headline}</h2>
        {verdict.note && <p class="home-note">{verdict.note}</p>}
        <p class="home-facts">{props.facts}</p>
      </div>
      {props.children && <div class="home-status-aside">{props.children}</div>}
    </header>
  );
}

function NeedFix(props: {
  account: Account;
  fix: NonNullable<ReturnType<typeof accountFix>>;
  name: string;
  onTurnOn: (id: string) => Promise<Outcome>;
}) {
  const { fix } = props;
  const p = usePrivacy();
  const outcome = useOutcome();
  const [error, setError] = useState<string>();
  const label = `${fix.label}: ${props.name}`;
  if (fix.href)
    return (
      <LinkButton
        href={fix.href}
        variant={fix.variant === "primary" ? "primary" : "secondary"}
        size="small"
        label={label}
      >
        {fix.label}
      </LinkButton>
    );
  if (fix.run !== "turnOn") return null;
  const ids = [...accountIdentities(props.account), props.account.id];
  return (
    <span class="home-need-fix">
      <Button
        size="small"
        label={label}
        onClick={async () => {
          setError(undefined);
          try {
            setError(outcome(await props.onTurnOn(props.account.id)));
          } catch (err) {
            setError(err instanceof Error ? err.message : String(err));
          }
        }}
      >
        {fix.label}
      </Button>
      {error && (
        <span class="home-need-error" role="alert">
          {p.text(error, ids)}
        </span>
      )}
    </span>
  );
}

function NeedsYou(props: {
  accounts: Account[];
  running?: ReadonlySet<string>;
  now: number;
  onTurnOn: (id: string) => Promise<Outcome>;
}) {
  const p = usePrivacy();
  const naming = useNaming();
  if (props.accounts.length === 0) return null;
  const shown = props.accounts.slice(0, NEEDS_SHOWN);
  const more = props.accounts.length - shown.length;
  return (
    <section class="home-needs" data-part="needs-band" aria-label={t("needsTitle")}>
      <h2 class="sr-only">{t("needsTitle")}</h2>
      <ul class="home-needs-list">
        {shown.map((a) => {
          const c = accountCondition(a, props.running, props.now);
          const fix = accountFix(a, c);
          return (
            <li key={a.id} class="home-need">
              <Icon name="needsYou" size={14} />
              <ProviderMark extension={a.extension} />
              <span class="home-need-text">
                <a class="home-need-name" href={`#/accounts/${encodeURIComponent(a.id)}`}>
                  {naming.of(a)}
                </a>
                <span class="home-need-why">{p.text(accountReason(a, c, props.now))}</span>
              </span>
              {fix && <NeedFix account={a} fix={fix} name={naming.of(a)} onTurnOn={props.onTurnOn} />}
            </li>
          );
        })}
      </ul>
      {more > 0 && (
        <a class="home-more" href="#/accounts?show=needs">
          {t("needsMore", { count: more })}
        </a>
      )}
    </section>
  );
}

function NoAccounts(props: { setup?: Setup }) {
  const { host } = useKit();
  const reminded = laterPending(host);
  const tools = props.setup?.found.clients.filter((c) => c.installed && c.state !== "unchecked") ?? [];
  const where = (id: string) => `#/add-account?provider=${encodeURIComponent(id)}`;
  const offered = props.setup ? installOrder(props.setup) : undefined;
  const kinds = offered ? [...offered.main, ...offered.more].slice(0, HOME_KINDS) : [];
  return (
    <div class="home-empty">
      <Empty
        question={t("emptyQuestion")}
        sentence={t("emptySentence")}
        actions={reminded ? undefined : <LinkButton href="#/setup">{t("guidedSetup")}</LinkButton>}
      />
      <ul class="home-kinds" aria-label={noAccountsTitle()}>
        {kinds.map((k) => (
          <li key={k.id}>
            <a class="home-kind" href={where(k.id)}>
              <ProviderMark extension={k.id} />
              <span>{kindTitle(k)}</span>
            </a>
          </li>
        ))}
        <li>
          <a class="home-kind" data-more="" href="#/add-account">
            <span class="home-kind-more" aria-hidden="true">
              <Icon name="plus" />
            </span>
            <span>{t("moreKinds")}</span>
          </a>
        </li>
      </ul>
      {tools.length > 0 && (
        <p class="home-found">
          {t("found", { count: tools.length, tools: tools.map((c) => c.name).join(", ") })}
        </p>
      )}
    </div>
  );
}

export function HomePage() {
  const { api } = useKit();
  const p = usePrivacy();
  const naming = useNaming();
  const { round, run, again } = useRound();
  const { setup, keys, packages, settings, readSettings } = useOnce();
  const [view, setView] = usePref<QuotaView>(VIEW_PREF, isQuotaView, "provider");
  const [layout, setLayout] = useHomeLayout();
  const [refreshed, setRefreshed] = useState(0);
  const now = useNow(30_000);
  const { accounts, status, week, failed, last } = round;
  const list = accounts.data;
  const running = runningExtensions(status.data);
  const statusFailed = status.phase === "failed" && status.data === undefined;
  const grouped =
    list && status.phase !== "loading" ? groupAccounts(list, running, now, statusFailed) : undefined;
  const windows = useWindows(
    grouped && [
      ...grouped.groups.waiting,
      ...grouped.groups.serving,
      ...grouped.aside,
      ...grouped.quotaOnly,
      ...grouped.unchecked,
    ],
    running,
    refreshed,
  );

  const refresh = async () => {
    expireWindows();
    setRefreshed((n) => n + 1);
    await run();
  };
  const turnOn = async (id: string): Promise<Outcome> => {
    const r = await api.setDisabled(id, false);
    if (problem(r) === undefined) await again();
    return r;
  };

  const hasAccounts = !!list && list.length > 0;
  const framed = useContext(HeadContext) !== undefined;
  const fresh = <Freshness at={accounts.at} />;
  const viewSwitch = hasAccounts ? (
    <SegmentedControl label={quotaViewLabel()} choices={quotaViewChoices()} value={view} onChange={setView} />
  ) : undefined;
  usePageFrame({ freshness: fresh, view: viewSwitch });
  const head = (
    <PageHead
      title={t("title")}
      actions={
        framed ? (
          <RefreshButton onClick={refresh} />
        ) : (
          <>
            {fresh}
            <RefreshButton onClick={refresh} />
            {viewSwitch}
          </>
        )
      }
    />
  );

  if (accounts.phase === "loading" || (hasAccounts && status.phase === "loading")) {
    return (
      <>
        {head}
        <div class="home">
          <StatePane kind="loading" title={t("checking")} rows={0} />
          <Skeleton />
        </div>
      </>
    );
  }
  if (accounts.phase === "failed" && !hasAccounts) {
    const nothing = accounts.status === 0;
    return (
      <>
        {head}
        <StatePane
          kind="failed"
          title={nothing ? t("unreachable") : t("noList")}
          details={accounts.error}
          primary={{ label: tryAgainWord(), onClick: again }}
        >
          {nothing && t("unreachableHelp")}
        </StatePane>
      </>
    );
  }
  if (!list || !grouped || list.length === 0) {
    return (
      <>
        {head}
        <SetupLaterCard />
        <div class="home" data-empty="">
          <StaleToolsNotice
            stale={settings?.stale_clients ?? []}
            address={settings?.listen ?? ""}
            onUpdated={readSettings}
          />
          <NoAccounts setup={setup} />
        </div>
      </>
    );
  }

  const record = week.data;
  const providers = providersOf({
    accounts: list,
    windows,
    running,
    now,
    statusFailed,
    mask: (_, a) => naming.of(a),
  });
  const verdict = verdictOf({
    status: status.data,
    counts: grouped.counts,
    firstBack: grouped.firstBack,
    providers,
    week: record?.enabled ? { total: record.total_requests, failed: record.failure_count } : undefined,
    now,
  });
  const lastAt = last.data?.[0]?.timestamp;
  const facts = countsLine({
    counts: grouped.counts,
    last: lastAt
      ? relativeTime(new Date(lastAt), Math.max(now, Date.parse(lastAt)))
      : last.phase === "ready" && week.phase === "ready"
        ? undefined
        : null,
    verdict: verdict.kind,
    back: grouped.firstBack === undefined ? undefined : clockText(grouped.firstBack, now),
  });
  const stale = staleOf([accounts, status, week, failed, last]);
  const config = status.data;
  const refusedConfig =
    config && config.desired.revision !== config.active.revision ? config.desired : undefined;
  const ids = list.flatMap(accountIdentities);
  const requests = record?.enabled
    ? new Map(record.accounts.map((g) => [g.name, g.total_requests]))
    : undefined;

  const weekUse = record?.enabled ? weekByProvider(record.providers) : undefined;
  const notices = (
    <>
      {stale ? (
        <StaleNotice at={stale.at} error={stale.error} onRetry={again} />
      ) : (
        refusedConfig &&
        config && (
          <Notice tone="warn">
            {t("refused", {
              error: p.text(refusedConfig.error, ids) ?? t("noReason"),
              time: formatTime(new Date(config.active.at), "clock"),
            })}{" "}
            <a href="#/settings/config-file">{t("openConfig")}</a>
          </Notice>
        )
      )}
      <StaleToolsNotice
        stale={settings?.stale_clients ?? []}
        address={settings?.listen ?? ""}
        onUpdated={readSettings}
      />
    </>
  );
  const inFlight = (
    <InFlightNow
      keys={keys}
      packages={packages}
      accounts={list}
      refreshed={refreshed}
      pollMs={HOME_POLL_MS}
    />
  );
  const needs = <NeedsYou accounts={grouped.groups.needs} running={running} now={now} onTurnOn={turnOn} />;
  const byProvider =
    layout === "b" ? (
      <ProviderCards providers={providers} now={now} requests={requests} week={weekUse} />
    ) : layout === "c" ? (
      <ProviderLanes providers={providers} now={now} requests={requests} week={weekUse} />
    ) : (
      <ProviderRows providers={providers} now={now} requests={requests} week={weekUse} />
    );
  const quota = (
    <section class="home-quota" data-part="home-quota" data-view={view} aria-label={t("quota")}>
      <header class="home-section-head">
        <h2 class="home-section-title">{t("quota")}</h2>
        {view === "provider" && <MeterLegend />}
        <a class="home-section-link" href="#/accounts">
          {t("allAccounts")}
          <Icon name="chevron" size={12} />
        </a>
      </header>
      {view === "provider" ? (
        byProvider
      ) : (
        <QuotaGlance view={view} providers={providers} now={now} requests={requests} />
      )}
    </section>
  );
  const slot = <Slot slot="home.card" title={t("extensionsTitle")} offerTitle={t("addTitle")} />;
  const activity = (
    <Activity
      week={week}
      failed={failed}
      failedRead={FAILED_READ}
      accounts={list}
      keys={keys}
      clients={setup?.found.clients}
      onRetry={again}
      now={now}
    />
  );
  const statusBlock =
    layout === "c" ? (
      <PulseHero
        verdict={verdict}
        facts={facts}
        counts={grouped.counts}
        lastAt={lastAt}
        now={now}
        week={record}
        back={grouped.firstBack === undefined ? undefined : clockText(grouped.firstBack, now)}
      >
        {inFlight}
      </PulseHero>
    ) : (
      <StatusLine verdict={verdict} facts={facts}>
        {inFlight}
      </StatusLine>
    );

  return (
    <>
      {head}
      <SetupLaterCard />
      <div class="home" data-layout={layout} data-stale={stale ? "" : undefined}>
        <LayoutSwitch layout={layout} onChange={setLayout} />
        {statusBlock}
        {notices}
        {needs}
        {layout === "a" ? (
          <div class="home-split">
            <div class="home-main">
              {quota}
              {slot}
            </div>
            <aside class="home-rail" aria-label={t("railTitle")}>
              {activity}
            </aside>
          </div>
        ) : (
          <>
            {quota}
            {slot}
            {activity}
          </>
        )}
        <NotSignedIn services={notSignedIn(packages, list)} />
      </div>
    </>
  );
}

export const homePage = (): PageDef => ({
  id: "home",
  title: t("title"),
  render: () => <HomePage />,
});
