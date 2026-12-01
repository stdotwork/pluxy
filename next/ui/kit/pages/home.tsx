import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Account, type ClientKey, problem, runningExtensions, type Status } from "../api";
import type { Setup } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { Button, clockText, Empty, LinkButton, SegmentedControl } from "../base";
import { offlineSuggestions, SUGGESTIONS_SHOWN, type Suggestion } from "../extensions/slots";
import type { Reply } from "../host";
import { Icon } from "../icons";
import {
  accountCondition,
  accountFix,
  accountReason,
  type Outcome,
  ProviderMark,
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
import { relativeTime } from "../time";
import { BUSY_SHOWS_AFTER_MS, Notice, PageHead, useKit, useLoad, usePoll } from "../ui";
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
  weekStart,
} from "./home.helpers";
import { Activity } from "./homeActivity";
import { isQuotaView, QuotaGlance, type QuotaView, quotaViewChoices, quotaViewLabel } from "./homeQuota";
import { MAIN_KINDS } from "./setup.helpers";
import { laterPending, SetupLaterCard } from "./setupLater";

const t = strings("home", {
  title: "Home",
  tip: "Whether your tools can be served, and what is left",
  refresh: "Refresh",
  updated: "Updated {when}",
  checking: "Checking pluxy…",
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
  addHide: "Hide suggestions",
  getIt: "Install",
  findIt: "Find in Extensions",
  fromExtension: "Extension",
});

export const HOME_POLL_MS = 60_000;
export const FAILED_READ = 200;
const VIEW_PREF = "home-view";
const SUGGEST_PREF = "home-suggestions";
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

function settle<T, B>(prev: Read<T>, r: Reply<B>, pick: (body?: B) => T, at: number): Read<T> {
  const error = problem(r);
  if (error === undefined) return { phase: "ready", data: pick(r.body), at };
  return { phase: "failed", data: prev.data, error, status: r.status, at: prev.at };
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
    const p = (async () => {
      const now = new Date();
      const [a, s, w, f, l] = await Promise.all([
        api.accounts().catch(unreachable),
        api.status().catch(unreachable),
        api.usage(usageQuery(now)).catch(unreachable),
        api.usageEventsBefore({ failed: "true", since: weekStart(now) }, 0, FAILED_READ).catch(unreachable),
        api.usageEventsBefore({}, 0, 1).catch(unreachable),
      ]);
      if (!live.current) return;
      if ([a, s, w, f, l].some((r) => r.status === 401)) return unauthorized();
      const at = Date.now();
      setRound((prev) => ({
        accounts: settle(prev.accounts, a, (b) => b?.accounts ?? [], at),
        status: settle(prev.status, s, (b) => b as Status, at),
        week: settle(prev.week, w, (b) => b as UsageSummary, at),
        failed: settle(prev.failed, f, (b) => b?.events ?? [], at),
        last: settle(prev.last, l, (b) => b?.events ?? [], at),
      }));
    })().finally(() => {
      inflight.current = undefined;
    });
    inflight.current = p;
    return p;
  }, [api, unauthorized]);
  const again = useCallback(async () => {
    await inflight.current;
    await run();
  }, [run]);
  useEffect(() => {
    void run();
  }, [run]);
  usePoll(run, HOME_POLL_MS);
  return { round, run, again };
}

function useOnce() {
  const { api } = useKit();
  const [setup, setSetup] = useState<Setup>();
  const [keys, setKeys] = useState<ClientKey[]>();
  useEffect(() => {
    let live = true;
    api.setup().then((r) => {
      if (live && problem(r) === undefined) setSetup(r.body);
    });
    api.clientKeys().then((r) => {
      if (live && problem(r) === undefined) setKeys(r.body?.keys);
    });
    return () => {
      live = false;
    };
  }, [api]);
  return { setup, keys };
}

function useNow(every = 15_000) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(timer);
  }, [every]);
  return now;
}

function usePref<V extends string>(
  name: string,
  valid: (v: unknown) => v is V,
  fallback: V,
): [V, (v: V) => void] {
  const { host } = useKit();
  const [value, setValue] = useState<V>(() => {
    const saved = host.prefs.get(name);
    return valid(saved) ? saved : fallback;
  });
  const set = (v: V) => {
    setValue(v);
    host.prefs.set(name, v === fallback ? null : v);
  };
  return [value, set];
}

const isShown = (v: unknown): v is "shown" | "hidden" => v === "shown" || v === "hidden";

function Freshness(props: { at?: number }) {
  const now = useNow();
  if (props.at === undefined) return null;
  return (
    <span class="home-fresh" title={new Date(props.at).toLocaleString()}>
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

function StatusLine(props: { verdict: Verdict; facts: string }) {
  const { verdict } = props;
  return (
    <header class="home-status" data-part="home-status" data-verdict={verdict.kind} data-tone={verdict.tone}>
      <span class="home-status-dot" aria-hidden="true" />
      <div class="home-status-text">
        <h2 class="home-headline">{verdict.headline}</h2>
        {verdict.note && <p class="home-note">{verdict.note}</p>}
        <p class="home-facts">{props.facts}</p>
      </div>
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
      <h2 class="home-section-title">{t("needsTitle")}</h2>
      <ul class="home-needs-list">
        {shown.map((a) => {
          const c = accountCondition(a, props.running, props.now);
          const fix = accountFix(a, c);
          return (
            <li key={a.id} class="home-need">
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
        <a class="home-more" href="#/accounts">
          {t("needsMore", { count: more })}
        </a>
      )}
    </section>
  );
}

function SuggestionCard(props: { item: Suggestion }) {
  const { item } = props;
  return (
    <li class="home-suggest" data-part="home-suggestion" data-shape={item.shape}>
      <span class="home-suggest-kind">{t("fromExtension")}</span>
      <span class="home-suggest-title">{item.title}</span>
      <span class="home-suggest-line">{item.line}</span>
      <LinkButton
        href={item.package ? `#/extensions?install=${encodeURIComponent(item.package)}` : "#/extensions"}
        variant="ghost"
        size="small"
      >
        {item.package ? t("getIt") : t("findIt")}
      </LinkButton>
    </li>
  );
}

function HomeCards() {
  const [shown, setShown] = usePref(SUGGEST_PREF, isShown, "shown");
  const suggestions = offlineSuggestions("home.card").slice(0, SUGGESTIONS_SHOWN);
  if (shown === "hidden" || suggestions.length === 0) return null;
  return (
    <section class="home-slot" data-part="home-slot" data-slot="home.card" aria-label={t("addTitle")}>
      <header class="home-section-head">
        <h2 class="home-section-title">{t("addTitle")}</h2>
        <button type="button" class="home-hide" onClick={() => setShown("hidden")}>
          {t("addHide")}
        </button>
      </header>
      <ul class="home-suggests">
        {suggestions.map((s) => (
          <SuggestionCard key={s.id} item={s} />
        ))}
      </ul>
    </section>
  );
}

function NoAccounts(props: { setup?: Setup }) {
  const { host, api } = useKit();
  const methods = useLoad(api.loginMethods);
  const installed = new Set((methods.data?.extensions ?? []).map((e) => e.extension));
  const reminded = laterPending(host);
  const tools = props.setup?.found.clients.filter((c) => c.installed && c.state !== "unchecked") ?? [];
  const where = (id: string) => (installed.has(id) ? "#/add-account" : "#/setup");
  return (
    <div class="home-empty">
      <Empty
        question={t("emptyQuestion")}
        sentence={t("emptySentence")}
        actions={reminded ? undefined : <LinkButton href="#/setup">{t("guidedSetup")}</LinkButton>}
      />
      <ul class="home-kinds" aria-label={noAccountsTitle()}>
        {MAIN_KINDS.map((k) => (
          <li key={k.id}>
            <a class="home-kind" href={where(k.id)}>
              <ProviderMark extension={k.id} />
              <span>{k.title}</span>
            </a>
          </li>
        ))}
        <li>
          <a class="home-kind" data-more="" href={installed.size > 0 ? "#/add-account" : "#/extensions"}>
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
  const { setup, keys } = useOnce();
  const [view, setView] = usePref<QuotaView>(VIEW_PREF, isQuotaView, "provider");
  const [refreshed, setRefreshed] = useState(0);
  const now = useNow(30_000);
  const { accounts, status, week, failed, last } = round;
  const list = accounts.data;
  const running = runningExtensions(status.data);
  const statusFailed = status.phase === "failed" && status.data === undefined;
  const grouped = list && groupAccounts(list, running, now, statusFailed);
  const windows = useWindows(
    grouped && [...grouped.groups.waiting, ...grouped.groups.serving, ...grouped.unchecked],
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
  const head = (
    <PageHead
      title={t("title")}
      actions={
        <>
          <Freshness at={accounts.at} />
          {hasAccounts && (
            <SegmentedControl
              label={quotaViewLabel()}
              choices={quotaViewChoices()}
              value={view}
              onChange={setView}
            />
          )}
          <Button variant="ghost" icon="refresh" onClick={refresh}>
            {t("refresh")}
          </Button>
        </>
      }
    />
  );

  if (accounts.phase === "loading") {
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
          primary={{ label: tryAgainWord(), onClick: run }}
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
    last: lastAt ? relativeTime(new Date(lastAt), Math.max(now, Date.parse(lastAt))) : undefined,
    verdict: verdict.kind,
    back: grouped.firstBack === undefined ? undefined : clockText(grouped.firstBack, now),
  });
  const stale = staleOf([accounts, status, week, failed, last]);
  const config = status.data;
  const refusedConfig =
    config && config.desired.revision !== config.active.revision ? config.desired : undefined;
  const ids = list.flatMap(accountIdentities);
  const requests = new Map((record?.accounts ?? []).map((g) => [g.name, g.total_requests]));

  return (
    <>
      {head}
      <SetupLaterCard />
      <div class="home" data-stale={stale ? "" : undefined}>
        <StatusLine verdict={verdict} facts={facts} />
        {stale ? (
          <StaleNotice at={stale.at} error={stale.error} onRetry={run} />
        ) : (
          refusedConfig &&
          config && (
            <Notice tone="warn">
              {t("refused", {
                error: p.text(refusedConfig.error, ids) ?? t("noReason"),
                time: new Date(config.active.at).toLocaleTimeString(undefined, {
                  hour: "2-digit",
                  minute: "2-digit",
                  hourCycle: "h23",
                }),
              })}{" "}
              <a href="#/settings/config-file">{t("openConfig")}</a>
            </Notice>
          )
        )}
        <NeedsYou accounts={grouped.groups.needs} running={running} now={now} onTurnOn={turnOn} />
        <section class="home-quota" data-part="home-quota" data-view={view} aria-label={t("quota")}>
          <header class="home-section-head">
            <h2 class="home-section-title">{t("quota")}</h2>
            <a class="home-section-link" href="#/accounts">
              {t("allAccounts")}
              <Icon name="chevron" size={12} />
            </a>
          </header>
          <QuotaGlance view={view} providers={providers} now={now} requests={requests} />
        </section>
        <Activity
          week={record}
          weekFailed={week.phase === "failed" && !record ? week.error : undefined}
          failed={failed.data}
          failedRead={FAILED_READ}
          accounts={list}
          keys={keys}
          clients={setup?.found.clients}
          onRetry={run}
        />
        <HomeCards />
      </div>
    </>
  );
}

export const homePage = (): PageDef => ({
  id: "status",
  dest: "home",
  title: t("title"),
  tip: t("tip"),
  render: () => <HomePage />,
});
