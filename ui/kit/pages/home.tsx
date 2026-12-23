import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Account, type ClientKey, type Package, problem, runningExtensions, type Status } from "../api";
import type { CoreSettings } from "../api/settings";
import type { Setup } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { Button, Empty, LinkButton } from "../base";
import { Slot } from "../extensions/slot";
import { answerWithin, type Reply } from "../host";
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
import { accountIdentities, usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { formatTime } from "../time";
import { BUSY_SHOWS_AFTER_MS, Notice, PageHead, useCoreEvents, useKit, usePoll } from "../ui";
import {
  groupAccounts,
  noAccountsTitle,
  providersOf,
  READ_MS,
  type Read,
  staleOf,
  usageQuery,
  type Verdict,
  verdictOf,
  weekStart,
} from "./home.helpers";
import { QuotaList } from "./homeQuota";
import { HomeRequests } from "./homeRequests";
import { StaleToolsNotice } from "./network";
import { notSignedIn } from "./notSignedIn";
import { finishedEvent, withNewer } from "./requestsLive";
import { installOrder, kindTitle } from "./setup.helpers";
import { laterPending, SetupLaterCard } from "./setupLater";
import { useInUse, useTurns } from "./turns";

const HOME_KINDS = 4;

const t = strings("home", {
  title: "Home",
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
  refused: "pluxy refused the last change to its settings: {error}. The settings from {time} still serve.",
  noReason: "no reason given",
  openConfig: "Open the settings file",
  addTitle: "Add to Home",
  extensionsTitle: "From extensions",
});

export const HOME_POLL_MS = 60_000;
export const HOME_EVENTS = ["account.changed", "core.started", "quota.updated", "request.finished"] as const;
export const EVENT_SETTLE_MS = 250;
export const QUOTA_AFTER_MS = 1_000;
export const COUNTS_AFTER_MS = 10_000;
export const FAILED_READ = 200;
export const LATEST_READ = 40;
const NEEDS_SHOWN = 3;

interface Round {
  accounts: Read<Account[]>;
  status: Read<Status>;
  week: Read<UsageSummary>;
  failed: Read<UsageEvent[]>;
  latest: Read<UsageEvent[]>;
}

const LOADING: Round = {
  accounts: { phase: "loading" },
  status: { phase: "loading" },
  week: { phase: "loading" },
  failed: { phase: "loading" },
  latest: { phase: "loading" },
};

function settle<T, B>(prev: Read<T>, r: Reply<B>, pick: (body: B) => T): Read<T> {
  const error = problem(r);
  if (error === undefined && r.body != null) return { phase: "ready", data: pick(r.body), at: Date.now() };
  return { phase: "failed", data: prev.data, error: error ?? t("noReply"), status: r.status, at: prev.at };
}

const unreachable = (): Reply<never> => ({ status: 0, error: { code: "unreachable", message: "" } });

type Part = keyof Round;
const PARTS: readonly Part[] = ["accounts", "status", "week", "failed", "latest"];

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
  const asked = useRef<Record<Part, number>>({ accounts: 0, status: 0, week: 0, failed: 0, latest: 0 });
  const readParts = useCallback(
    async (parts: readonly Part[]): Promise<void> => {
      let refused = false;
      const read = async <T,>(
        part: Part,
        ask: () => Promise<Reply<T>>,
        update: (prev: Round, r: Reply<T>) => Partial<Round>,
      ) => {
        if (!parts.includes(part)) return;
        const mine = ++asked.current[part];
        const reply = await answerWithin(ask(), READ_MS, t("readLate")).catch(unreachable);
        if (!live.current || refused || mine !== asked.current[part]) return;
        if (reply.status === 401) {
          refused = true;
          return unauthorized();
        }
        setRound((prev) => ({ ...prev, ...update(prev, reply) }));
      };
      await Promise.all([
        read("accounts", api.accounts, (prev, r) => ({
          accounts: settle(prev.accounts, r, (b) => b.accounts ?? []),
        })),
        read("status", api.status, (prev, r) => ({ status: settle(prev.status, r, (b) => b) })),
        read(
          "week",
          () => api.usage(usageQuery()),
          (prev, r) => ({ week: settle(prev.week, r, (b) => b) }),
        ),
        read(
          "failed",
          () => api.usageEventsBefore({ failed: "true", since: weekStart() }, 0, FAILED_READ),
          (prev, r) => ({ failed: settle(prev.failed, r, (b) => b.events ?? []) }),
        ),
        read(
          "latest",
          () => api.usageEventsBefore({ since: weekStart() }, 0, LATEST_READ),
          (prev, r) => ({
            latest: settle(prev.latest, r, (b) => withNewer(b.events ?? [], prev.latest.data ?? [])),
          }),
        ),
      ]);
    },
    [api, unauthorized],
  );
  const run = useCallback((): Promise<void> => {
    if (inflight.current) return inflight.current;
    setRound((prev) => ({
      ...prev,
      week: { ...prev.week, phase: "loading" },
      failed: { ...prev.failed, phase: "loading" },
    }));
    const p = readParts(PARTS).finally(() => {
      inflight.current = undefined;
    });
    inflight.current = p;
    return p;
  }, [readParts]);
  const again = useCallback(async () => {
    await inflight.current;
    if (live.current) await run();
  }, [run]);
  useEffect(() => {
    void run();
  }, [run]);
  usePoll(run, HOME_POLL_MS);
  const settling = useRef<ReturnType<typeof setTimeout>>(undefined);
  const due = useRef(new Map<string, ReturnType<typeof setTimeout>>());
  useEffect(
    () => () => {
      clearTimeout(settling.current);
      for (const timer of due.current.values()) clearTimeout(timer);
    },
    [],
  );
  const readAfter = (type: string, ms: number, parts: readonly Part[]) => {
    if (due.current.has(type)) return;
    const read = () => {
      due.current.delete(type);
      void readParts(parts);
    };
    due.current.set(type, setTimeout(read, ms));
  };
  useCoreEvents(HOME_EVENTS, (signal) => {
    if (signal.kind !== "event" || document.visibilityState !== "visible") return;
    const { type } = signal.event;
    if (type === "quota.updated") return readAfter(type, QUOTA_AFTER_MS, ["accounts"]);
    if (type === "request.finished") {
      const finished = finishedEvent(signal.event);
      if (finished)
        setRound((prev) => ({
          ...prev,
          latest: {
            ...prev.latest,
            data: withNewer(prev.latest.data ?? [], [finished]).slice(0, LATEST_READ),
          },
        }));
      return readAfter(type, COUNTS_AFTER_MS, ["week", "failed"]);
    }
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

function Alert(props: { verdict: Verdict }) {
  const { verdict } = props;
  if (verdict.tone !== "bad" && verdict.kind !== "most-failed") return null;
  return (
    <div data-part="home-status" data-verdict={verdict.kind} data-tone={verdict.tone}>
      <Notice tone={verdict.tone === "bad" ? "danger" : "warn"}>
        <strong>{verdict.headline}</strong>
        {verdict.note && ` ${verdict.note}`}
      </Notice>
    </div>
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
      <span class="home-need-fix">
        <LinkButton
          href={fix.href}
          variant={fix.variant === "primary" ? "primary" : "secondary"}
          size="small"
          label={label}
        >
          {fix.label}
        </LinkButton>
      </span>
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
  const { round, again } = useRound();
  const naming = useNaming(round.accounts.data);
  const { setup, keys, packages, settings, readSettings } = useOnce();
  const now = useNow(30_000);
  const { accounts, status, week, failed, latest } = round;
  const list = accounts.data;
  const using = useInUse(!!list?.length, latest.data);
  const turns = useTurns(week.data?.models, list);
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
    0,
  );

  const turnOn = async (id: string): Promise<Outcome> => {
    const r = await api.setDisabled(id, false);
    if (problem(r) === undefined) await again();
    return r;
  };

  const hasAccounts = !!list && list.length > 0;
  const head = <PageHead title={t("title")} />;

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
  const stale = staleOf([accounts, status, week, failed, latest]);
  const config = status.data;
  const refusedConfig =
    config && config.desired.revision !== config.active.revision ? config.desired : undefined;
  const ids = list.flatMap(accountIdentities);

  return (
    <>
      {head}
      <SetupLaterCard />
      <div class="home" data-stale={stale ? "" : undefined}>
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
        <Alert verdict={verdict} />
        <NeedsYou accounts={grouped.groups.needs} running={running} now={now} onTurnOn={turnOn} />
        <QuotaList
          providers={providers}
          unsigned={notSignedIn(packages, list)}
          turns={turns}
          inUse={using.has}
          now={now}
        />
        <Slot slot="home.card" title={t("extensionsTitle")} offerTitle={t("addTitle")} />
        <HomeRequests
          week={week}
          latest={latest}
          failed={failed}
          running={using.running}
          names={{ account: naming.byId, keys, packages }}
          clients={setup?.found.clients}
          onRetry={again}
          now={now}
        />
      </div>
    </>
  );
}

export const homePage = (): PageDef => ({
  id: "home",
  title: t("title"),
  render: () => <HomePage />,
});
