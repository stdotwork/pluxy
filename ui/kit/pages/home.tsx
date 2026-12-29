import type { ComponentChildren } from "preact";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Account, type ClientKey, type Package, problem, runningExtensions, type Status } from "../api";
import { DEVICE_ASKED, DEVICES_CHANGED, deviceUsageArrived, LINK_CHANGED } from "../api/devices";
import type { Outage } from "../api/outages";
import type { CoreSettings } from "../api/settings";
import type { Setup } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { Empty, LinkButton } from "../base";
import { answerWithin, type Reply } from "../host";
import { Kept } from "../kept";
import { appearsLater, later } from "../later";
import {
  accountStatus,
  billingOf,
  groupedIds,
  ProblemList,
  type QuotaList,
  StaleNotice,
  StatePane,
  sharedProblems,
  tryAgainWord,
  useFix,
  useNaming,
  useQuotaMembership,
  useShownAfter,
  useWindows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { type RefreshOutcome, unreadParts, usePageRefresh, useRefreshSource } from "../refresh";
import { strings } from "../strings";
import { formatTime } from "../time";
import { BUSY_SHOWS_AFTER_MS, Notice, PageHead, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import { sharingRows } from "./devices.helpers";
import { GoneKeysNotice } from "./goneKeysNotice";
import {
  failedReads,
  groupAccounts,
  providersOf,
  READ_MS,
  type Read,
  staleOf,
  verdictOf,
  weekStart,
} from "./home.helpers";
import { accountTiles } from "./homeAccounts";
import { HomeFigures } from "./homeFigures";
import { HomeNow } from "./homeNow";
import { OutageLines } from "./homeOutages";
import { accountProblems, outProblems, toolProblems } from "./homeProblems";
import { HomeProblemsBand } from "./homeProblemsBand";
import { HomeRequests } from "./homeRequests";
import { HomeServices } from "./homeServices";
import { HomeStartMap, type MapStart } from "./homeStartMap";
import { homeQueries } from "./homeToday";
import { BrokenToolLine, brokenTools } from "./homeTools";
import { LinkedEmpty } from "./linkedEmpty";
import { StaleToolsNotice } from "./listenNotices";
import { notSignedIn } from "./notSignedIn";
import { finishedEvent, withNewer } from "./requestsLive";
import { installOrder, kindTitle } from "./setup.helpers";
import { LinkChoice } from "./setupChoice";
import { laterPending, SetupLaterCard } from "./setupLater";
import { pageTitle } from "./titles";
import { useInUse } from "./turns";
import { midnight } from "./usageView";
import { useApprovals } from "./useApprovals";
import { runningElsewhere, useTrafficRead } from "./useComputers";

export const homeMore = later(() => import("./groups/homeMore"));
const HomeComputers = appearsLater(homeMore, (m) => m.HomeComputers);
const Slot = appearsLater(homeMore, (m) => m.Slot);
const LinkRequests = appearsLater(homeMore, (m) => m.LinkRequests);

const HOME_KINDS = 4;

const t = strings("home", {
  checking: "Checking pluxy…",
  readLate: "pluxy did not answer in time.",
  noReply: "pluxy sent an empty reply.",
  unreachable: "Cannot reach pluxy.",
  unreachableHelp: "Check that pluxy is running, then try again.",
  noList: "pluxy could not list its accounts.",
  emptyQuestion: "Which AI account should pluxy use?",
  emptySentence: "Choose a service below to sign in, then connect a coding tool.",
  noAccounts: "No accounts yet",
  addFirst: "Sign in to an AI service, then connect a coding tool.",
  guidedSetup: "Guided setup",
  moreKinds: "More AI services",
  refused: "pluxy refused the last change to its settings: {error}. The settings from {time} still serve.",
  noReason: "no reason given",
  openConfig: "Open the settings file",
  addTitle: "Add to Overview",
  extensionsTitle: "From extensions",
});

export const HOME_POLL_MS = 60_000;
export const HOME_EVENTS = [
  "account.changed",
  "core.started",
  "quota.updated",
  "request.finished",
  "outage.changed",
] as const;
export const EVENT_SETTLE_MS = 250;
export const QUOTA_AFTER_MS = 1_000;
export const COUNTS_AFTER_MS = 10_000;
export const LATEST_READ = 40;

type DatedUsage = UsageSummary & { day: number };

interface Round {
  accounts: Read<Account[]>;
  status: Read<Status>;
  outages: Read<Outage[]>;
  usage: Read<DatedUsage>;
  today: Read<DatedUsage>;
  latest: Read<UsageEvent[]>;
}

const LOADING: Round = {
  accounts: { phase: "loading" },
  status: { phase: "loading" },
  outages: { phase: "loading" },
  usage: { phase: "loading" },
  today: { phase: "loading" },
  latest: { phase: "loading" },
};

function settle<T, B>(prev: Read<T>, r: Reply<B>, pick: (body: B) => T): Read<T> {
  const error = problem(r);
  if (error === undefined && r.body != null) return { phase: "ready", data: pick(r.body), at: Date.now() };
  return { phase: "failed", data: prev.data, error: error ?? t("noReply"), status: r.status, at: prev.at };
}

const unreachable = (): Reply<never> => ({ status: 0, error: { code: "unreachable", message: "" } });

type Part = keyof Round;
const ACCOUNT_PARTS = ["accounts", "status", "usage", "today", "latest"] as const;
const PARTS: readonly Part[] = [...ACCOUNT_PARTS, "outages"];

interface PendingRead {
  done: Promise<boolean>;
  next?: Promise<boolean>;
}

function readInTurn(
  pending: Partial<Record<Part, PendingRead>>,
  part: Part,
  load: () => Promise<boolean>,
  progress?: () => void,
): Promise<boolean> {
  const start = () => {
    const current: PendingRead = { done: load() };
    pending[part] = current;
    void current.done.then(() => {
      if (!current.next) delete pending[part];
    });
    return current.done;
  };
  const active = pending[part];
  if (!active) return start();
  if (progress) void active.done.then(progress);
  active.next ??= active.done.then(start);
  return active.next;
}

function useRound() {
  const { api, unauthorized } = useKit();
  const [round, setRound] = useState<Round>(LOADING);
  const pending = useRef<Partial<Record<Part, PendingRead>>>({});
  const quotaList = useRef<QuotaList | undefined>(undefined);
  const timers = useRef<Partial<Record<Part, ReturnType<typeof setTimeout>>>>({});
  const settling = useRef<ReturnType<typeof setTimeout>>(undefined);
  const counts = useRef<ReturnType<typeof setTimeout>>(undefined);
  const fromDevices = useRef(false);
  const nextCounts = useRef(0);
  const missed = useRef(false);
  const finishedDuringOutageRead = useRef(false);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
      clearTimeout(settling.current);
      clearTimeout(counts.current);
      for (const timer of Object.values(timers.current)) clearTimeout(timer);
    };
  }, []);
  const readParts = useCallback(
    async (parts: readonly Part[], progress?: () => void): Promise<RefreshOutcome> => {
      const read = <T,>(
        part: Part,
        ask: () => Promise<Reply<T>>,
        update: (prev: Round, r: Reply<T>) => Partial<Round>,
      ): Promise<boolean> => {
        if (!parts.includes(part)) return Promise.resolve(true);
        const load = async () => {
          if (!live.current) return false;
          if (part === "outages") finishedDuringOutageRead.current = false;
          clearTimeout(timers.current[part]);
          delete timers.current[part];
          const reply = await answerWithin(ask(), READ_MS, t("readLate")).catch(unreachable);
          if (!live.current) return false;
          if (reply.status === 401) {
            live.current = false;
            unauthorized();
            return false;
          }
          setRound((prev) => ({ ...prev, ...update(prev, reply) }));
          return problem(reply) === undefined && reply.body != null;
        };
        return readInTurn(pending.current, part, load, progress);
      };
      const listAccounts = () => {
        if (!progress) return api.accounts();
        const started = Date.now();
        const reply = api.accounts(AbortSignal.timeout(READ_MS));
        quotaList.current = { started, reply };
        queueMicrotask(() => {
          quotaList.current = undefined;
        });
        return reply;
      };
      const totals = async (which: "today" | "yesterday") => {
        const queries = homeQueries(new Date());
        const reply = await api.usage(queries[which]);
        return { ...reply, body: reply.body && { ...reply.body, day: queries.day } };
      };
      const [accounts, status, outages, usage, today, latest] = await Promise.all([
        read("accounts", listAccounts, (prev, r) => ({
          accounts: settle(prev.accounts, r, (b) => b.accounts),
        })),
        read("status", api.status, (prev, r) => ({ status: settle(prev.status, r, (b) => b) })),
        read("outages", api.outages, (prev, r) => ({
          outages: settle(prev.outages, r, (b) => b.outages ?? []),
        })),
        read(
          "usage",
          () => totals("yesterday"),
          (prev, r) => ({ usage: settle(prev.usage, r, (b) => b) }),
        ),
        read(
          "today",
          () => totals("today"),
          (prev, r) => ({ today: settle(prev.today, r, (b) => b) }),
        ),
        read(
          "latest",
          () => api.usageEventsBefore({ since: weekStart() }, 0, LATEST_READ),
          (prev, r) => ({
            latest: settle(prev.latest, r, (b) => withNewer(b.events ?? [], prev.latest.data ?? [])),
          }),
        ),
      ]);
      const unread = unreadParts({ accounts, status, outages, usage, today, latest });
      answered(unread, parts);
      return unread;
    },
    [api, unauthorized],
  );
  const refresh = useCallback(
    (parts: readonly Part[], progress?: () => void) => {
      clearTimeout(settling.current);
      settling.current = undefined;
      clearTimeout(counts.current);
      counts.current = undefined;
      fromDevices.current = false;
      return readParts(parts, progress);
    },
    [readParts],
  );
  const again = useCallback(() => {
    missed.current = false;
    return refresh(PARTS);
  }, [refresh]);
  const answered = useRefreshSource("accounts", (progress) => refresh(PARTS, progress), round.outages.at);
  usePoll(again, HOME_POLL_MS);
  const [now, setNow] = useState(Date.now);
  const day = midnight(new Date(now)).getTime();
  useEffect(() => {
    const next = midnight(new Date(now), 1).getTime();
    const timer = setTimeout(
      () => {
        const at = Date.now();
        setNow(at);
        if (midnight(new Date(at)).getTime() !== day) void readParts(["usage", "today"]);
      },
      Math.min(30_000, next - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [now, day, readParts]);
  useEffect(() => {
    void again();
    const shown = () => {
      if (missed.current && document.visibilityState === "visible") void again();
    };
    document.addEventListener("visibilitychange", shown);
    return () => document.removeEventListener("visibilitychange", shown);
  }, [again]);
  const soon = (part: "accounts" | "outages") => {
    timers.current[part] ??= setTimeout(() => void readParts([part]), QUOTA_AFTER_MS);
  };
  useEffect(() => {
    if (round.outages.data?.length && finishedDuringOutageRead.current) soon("outages");
  }, [round.outages]);
  const reloadOutages = () => void readParts(["outages"]);
  const readCounts = () => {
    counts.current = undefined;
    nextCounts.current = Date.now() + COUNTS_AFTER_MS;
    const latest = fromDevices.current;
    fromDevices.current = false;
    void readParts(latest ? ["usage", "today", "latest"] : ["usage", "today"]);
  };
  const deviceUsage = () => {
    if (fromDevices.current) return;
    fromDevices.current = true;
    clearTimeout(counts.current);
    counts.current = setTimeout(readCounts, Math.max(EVENT_SETTLE_MS, nextCounts.current - Date.now()));
  };
  useCoreEvents(HOME_EVENTS, (signal) => {
    if (document.visibilityState !== "visible") {
      missed.current = true;
      return;
    }
    if (signal.kind === "resync") return void again();
    const { type } = signal.event;
    if (type === "outage.changed") return reloadOutages();
    if (type === "quota.updated") return soon("accounts");
    if (type === "request.finished") {
      if (round.outages.data?.length) soon("outages");
      else if (pending.current.outages) finishedDuringOutageRead.current = true;
      const finished = finishedEvent(signal.event);
      if (finished)
        setRound((prev) => ({
          ...prev,
          latest: {
            ...prev.latest,
            data: withNewer(prev.latest.data ?? [], [finished]).slice(0, LATEST_READ),
          },
        }));
      counts.current ??= setTimeout(readCounts, COUNTS_AFTER_MS);
      return;
    }
    settling.current ??= setTimeout(() => void refresh(ACCOUNT_PARTS), EVENT_SETTLE_MS);
  });
  const current = (read: Read<DatedUsage>) =>
    !read.data || read.data.day === day
      ? read
      : read.phase === "failed"
        ? { ...read, data: undefined }
        : LOADING.today;
  return {
    round: { ...round, usage: current(round.usage), today: current(round.today) },
    now,
    again,
    deviceUsage,
    reloadOutages,
    quotaList,
  };
}

function useOnce() {
  const { api } = useKit();
  const [setup, setSetup] = useState<Setup>();
  const [keys, setKeys] = useState<ClientKey[]>();
  const [packages, setPackages] = useState<Package[]>();
  const [settings, setSettings] = useState<CoreSettings>();
  const live = useRef(true);
  const read = useCallback(async <T,>(request: Promise<Reply<T>>, take: (body: T | undefined) => void) => {
    const reply = await request;
    const ok = problem(reply) === undefined;
    if (live.current && ok) take(reply.body);
    return ok;
  }, []);
  const readSettings = useCallback(() => read(api.coreSettings(), setSettings), [api, read]);
  const readPackages = useCallback(
    () => read(api.packages(), (body) => setPackages(body?.packages)),
    [api, read],
  );
  const readSetup = useCallback(() => read(api.setup(), setSetup), [api, read]);
  const readKeys = useCallback(() => read(api.clientKeys(), (body) => setKeys(body?.keys)), [api, read]);
  useEffect(() => {
    live.current = true;
    for (const readOne of [readSettings, readPackages, readSetup, readKeys]) void readOne();
    return () => {
      live.current = false;
    };
  }, [readSettings, readPackages, readSetup, readKeys]);
  useRefreshSource("settings", readSettings);
  useRefreshSource("packages", readPackages);
  useRefreshSource("setup", readSetup);
  useRefreshSource("keys", readKeys);
  useCoreEvents(["client.changed", "config.changed"], () => {
    void readSetup();
    void readSettings();
  });
  useEffect(() => {
    const back = () => document.visibilityState === "visible" && void readSetup();
    document.addEventListener("visibilitychange", back);
    return () => document.removeEventListener("visibilitychange", back);
  }, [readSetup]);
  return { setup, keys, packages, settings, readSettings, readPackages, readSetup };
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

function NoAccounts(props: { setup?: Setup; children: ComponentChildren }) {
  const { host } = useKit();
  const reminded = laterPending(host);
  const tools = props.setup?.found.clients.filter((c) => c.installed && c.state !== "unchecked") ?? [];
  const where = (id: string) => `#/add-account?provider=${encodeURIComponent(id)}`;
  const offered = props.setup ? installOrder(props.setup) : undefined;
  const kinds = offered ? [...offered.main, ...offered.more].slice(0, HOME_KINDS) : [];
  const starts: MapStart[] = kinds.map((k) => ({ extension: k.id, name: kindTitle(k), href: where(k.id) }));
  const hasChoices = starts.length > 0;
  if (hasChoices) starts.push({ name: t("moreKinds"), href: "#/add-account" });
  const guided = reminded ? undefined : (
    <LinkButton href="#/setup" variant={hasChoices ? "primary" : "secondary"}>
      {t("guidedSetup")}
    </LinkButton>
  );
  return (
    <div class="home-empty">
      <Empty
        icon="accounts"
        question={hasChoices ? t("emptyQuestion") : t("noAccounts")}
        sentence={hasChoices ? t("emptySentence") : t("addFirst")}
        actions={
          hasChoices ? (
            guided
          ) : (
            <>
              <LinkButton href="#/add-account" variant="primary">
                {pageTitle("addAccount")}
              </LinkButton>
              {guided}
            </>
          )
        }
      />
      {props.children}
      <HomeStartMap tools={tools} starts={starts} />
    </div>
  );
}

export function HomePage() {
  const p = usePrivacy();
  const { api } = useKit();
  const { round, now, again, deviceUsage, reloadOutages, quotaList } = useRound();
  const naming = useNaming(round.accounts.data);
  const { setup, keys, packages, settings, readSettings, readPackages, readSetup } = useOnce();
  const outages = round.outages.data ?? [];
  const devices = useLoad("devices", api.devices);
  const approvals = useApprovals(devices.data?.requests, round.accounts.data);
  const link = useLoad("link", api.linkStatus);
  const { traffic, staleAt, countSoon } = useTrafficRead();
  useCoreEvents([DEVICES_CHANGED, DEVICE_ASKED, LINK_CHANGED], (signal) => {
    if (deviceUsageArrived(signal)) {
      if (devices.phase === "failed") devices.reload();
      if (document.visibilityState === "visible") {
        deviceUsage();
        countSoon();
      }
      return;
    }
    const type = signal.kind === "event" ? signal.event.type : undefined;
    if (type !== LINK_CHANGED) devices.reload();
    if (type === LINK_CHANGED || type === undefined) link.reload();
  });
  const { accounts, status, usage: yesterday, today, latest } = round;
  const recent = today.data && yesterday.data && today.data.total_requests + yesterday.data.total_requests;
  const list = accounts.data;
  useQuotaMembership(accounts.phase === "ready" ? list : undefined);
  const using = useInUse(!!list?.length, latest.data);
  const elsewhere = runningElsewhere(staleAt === undefined ? traffic : undefined, p).filter(
    (r) => devices.phase === "ready" && devices.data?.devices?.some((d) => d.id === r.device && d.online),
  );
  const inFlight = [...using.running, ...elsewhere];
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
    undefined,
    () => quotaList.current,
  );
  usePageRefresh();

  const fix = useFix(() => {
    readPackages();
    return again();
  });

  const hasAccounts = !!list && list.length > 0;
  const head = <PageHead title={pageTitle("home")} />;

  if (
    accounts.phase === "loading" ||
    (hasAccounts && status.phase === "loading") ||
    (list?.length === 0 && link.phase === "loading")
  ) {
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
  const staleTools = (
    <StaleToolsNotice
      stale={settings?.stale_clients ?? []}
      address={settings?.listen ?? ""}
      onUpdated={readSettings}
    />
  );
  const linked = link.data;
  const counted = today.phase === "ready" && !!today.data?.enabled;
  const computers = linked && (linked.state === "linked" || !!devices.data?.devices?.length) && (
    <Kept
      by={[
        linked,
        status.data?.version,
        link.phase,
        devices.data,
        devices.phase,
        traffic,
        counted,
        staleAt,
        using.running.length,
        now,
      ]}
    >
      {() => (
        <HomeComputers
          link={linked}
          version={status.data?.version}
          devices={devices.data?.devices ?? []}
          staleLink={link.phase === "failed"}
          staleDevices={devices.phase === "failed"}
          traffic={traffic}
          counted={counted}
          staleAt={staleAt}
          localRunning={using.running.length}
          now={now}
        />
      )}
    </Kept>
  );
  const linkRequests = devices.phase === "ready" &&
    accounts.phase === "ready" &&
    devices.data?.requests &&
    (devices.data.requests.length > 0 || !!devices.data.devices?.length) && (
      <LinkRequests
        devices={devices.data}
        approvals={approvals}
        rows={sharingRows(devices.data.accounts, list).accountRows}
        reload={devices.reload}
        follow
      />
    );
  if (!list || !grouped || list.length === 0) {
    return (
      <>
        {head}
        <SetupLaterCard accounts={list} status={status.data} />
        <div class="home" data-empty="">
          {computers}
          {linkRequests}
          {staleTools}
          {linked?.state === "linked" ? (
            <div class="home-empty">
              <LinkedEmpty link={link.phase === "ready" ? linked : undefined} />
            </div>
          ) : (
            <NoAccounts setup={setup}>
              <LinkChoice link={link} devices={devices} />
            </NoAccounts>
          )}
        </div>
      </>
    );
  }

  const providers = providersOf({
    accounts: list,
    windows,
    running,
    now,
    statusFailed,
    mask: (_, a) => naming.of(a),
  }).map((provider) =>
    provider.out && provider.pools.some((pool) => pool.serves && pool.members.some((m) => m.unchecked))
      ? { ...provider, out: false }
      : provider,
  );
  const verdict = verdictOf({
    status: status.data,
    counts: grouped.counts,
    firstBack: grouped.firstBack,
    providers,
    now,
  });
  const context = { now, running, unchecked: statusFailed, packages, safeMode: status.data?.safe_mode };
  const attention = grouped.groups.needs
    .map((a) => ({ account: a, name: a.id, status: accountStatus(a, context) }))
    .filter((line) => line.status.kind !== "safe_mode");
  const shared = sharedProblems(attention);
  const saidOnce = groupedIds(shared);
  const needs = accountProblems(
    attention.filter((line) => !saidOnce.has(line.account.id)).map((line) => line.account),
    context,
  );
  const down = new Set(outages.map((o) => o.provider));
  const out =
    verdict.tone === "bad"
      ? []
      : outProblems(
          providers.filter((x) => !down.has(x.extension)),
          now,
        );
  const explained = new Set([
    ...down,
    ...out.map((x) => x.extension),
    ...shared.flatMap((x) => x.extensions),
    ...needs.flatMap((x) => (x.status.shared && x.extension ? [x.extension] : [])),
  ]);
  const failing = verdict.tone === "bad" ? [] : toolProblems(latest.data ?? [], explained, now);
  const broken = brokenTools(
    setup?.found.clients ?? [],
    new Set((settings?.stale_clients ?? []).map((c) => c.id)),
  );
  const stale = staleOf(Object.values(round));
  const config = status.data;
  const refusedConfig =
    config && config.desired.revision !== config.active.revision ? config.desired : undefined;
  const ids = list.flatMap(accountIdentities);

  return (
    <>
      {head}
      <SetupLaterCard accounts={list} status={status.data} />
      <div class="home" data-stale={stale ? "" : undefined}>
        {stale ? (
          <StaleNotice of={failedReads(round)} at={stale.at} error={stale.error} onRetry={again} />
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
        {!stale &&
          config?.trouble?.map((trouble) => (
            <Notice key={trouble} tone="warn">
              {p.text(trouble, ids)}
            </Notice>
          ))}
        <HomeNow
          linked={linked?.state === "linked"}
          verdict={verdict}
          counts={grouped.counts}
          firstBack={grouped.firstBack}
          computers={computers}
          running={inFlight.length}
          quiet={inFlight.length === 0 && latest.data?.length === 0 && recent === 0}
          clients={setup?.found.clients}
          onlyRequest={latest.data?.length === 1 && (recent ?? 0) <= 1 ? latest.data[0] : undefined}
          account={(id) => naming.byId(id)}
          now={now}
        />
        {linkRequests}
        {staleTools}
        <GoneKeysNotice accounts={list} name={naming.of} />
        <ProblemList problems={shared} now={now} run={fix} />
        <HomeProblemsBand
          accounts={needs}
          out={out}
          tools={failing}
          outages={outages.length > 0 && <OutageLines outages={outages} reload={reloadOutages} now={now} />}
          broken={
            broken.length > 0 &&
            broken.map((c) => <BrokenToolLine key={c.id} client={c} reload={readSetup} />)
          }
          keys={keys}
          packages={packages}
          run={fix}
          now={now}
        />
        <Kept by={[today, yesterday.data, keys, list, again, now]}>
          {() => (
            <HomeFigures
              usage={today}
              yesterday={yesterday.data}
              keys={keys}
              subscriptions={list.some((a) => a.kind === "oauth")}
              perUse={list.some((a) => billingOf(a) === "paid")}
              onRetry={again}
              now={now}
            />
          )}
        </Kept>
        <div class="home-details">
          <HomeServices
            providers={providers}
            tiles={accountTiles({ accounts: list, windows, context, name: naming.of })}
            windows={windows}
            name={naming.of}
            inUse={using.has}
            running={using.runs}
            unsigned={notSignedIn(packages, list)}
            now={now}
          />
          <HomeRequests
            usage={yesterday.data?.total_requests ? yesterday : today}
            latest={latest}
            running={inFlight}
            names={{ account: naming.byId, keys, packages, here: computers ? linked?.name : undefined }}
            onRetry={again}
            now={now}
          />
        </div>
        <Kept by={[]}>
          {() => <Slot slot="home.card" title={t("extensionsTitle")} offerTitle={t("addTitle")} />}
        </Kept>
      </div>
    </>
  );
}
