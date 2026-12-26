import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Account, type ClientKey, type Package, problem, runningExtensions, type Status } from "../api";
import { DEVICE_ASKED, DEVICES_CHANGED, LINK_CHANGED } from "../api/devices";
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
  StaleNotice,
  StatePane,
  sharedProblems,
  tryAgainWord,
  useFix,
  useNaming,
  useNow,
  useShownAfter,
  useWindows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { type RefreshOutcome, unreadParts, usePageRefresh, useRefreshSource } from "../refresh";
import { strings } from "../strings";
import { formatTime } from "../time";
import { BUSY_SHOWS_AFTER_MS, Notice, PageHead, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import { lentRows } from "./devices.helpers";
import { GoneKeysNotice } from "./goneKeysNotice";
import {
  failedReads,
  groupAccounts,
  providersOf,
  READ_MS,
  type Read,
  staleOf,
  type Verdict,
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
import { HomeStartMap } from "./homeStartMap";
import { flowsQuery, trendQuery } from "./homeToday";
import { BrokenToolLine, brokenTools } from "./homeTools";
import { StaleToolsNotice } from "./listenNotices";
import { notSignedIn } from "./notSignedIn";
import { finishedEvent, withNewer } from "./requestsLive";
import { installOrder, kindTitle } from "./setup.helpers";
import { laterPending, SetupLaterCard } from "./setupLater";
import { pageTitle } from "./titles";
import { useInUse } from "./turns";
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
  emptySentence:
    "Add the account you pay for, such as Claude, ChatGPT or Gemini. Your coding tools then use it through pluxy, and Overview shows what is left.",
  guidedSetup: "Guided setup",
  moreKinds: "More",
  refused: "pluxy refused the last change to its settings: {error}. The settings from {time} still serve.",
  noReason: "no reason given",
  openConfig: "Open the settings file",
  addTitle: "Add to Overview",
  extensionsTitle: "From extensions",
});

export const HOME_POLL_MS = 60_000;
export const HOME_EVENTS = ["account.changed", "core.started", "quota.updated", "request.finished"] as const;
export const EVENT_SETTLE_MS = 250;
export const QUOTA_AFTER_MS = 1_000;
export const COUNTS_AFTER_MS = 10_000;
export const LATEST_READ = 40;

interface Round {
  accounts: Read<Account[]>;
  status: Read<Status>;
  usage: Read<UsageSummary>;
  today: Read<UsageSummary>;
  latest: Read<UsageEvent[]>;
}

const LOADING: Round = {
  accounts: { phase: "loading" },
  status: { phase: "loading" },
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
const PARTS: readonly Part[] = ["accounts", "status", "usage", "today", "latest"];

function useRound() {
  const { api, unauthorized } = useKit();
  const [round, setRound] = useState<Round>(LOADING);
  const inflight = useRef<Promise<RefreshOutcome>>(undefined);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const asked = useRef<Partial<Record<Part, Promise<boolean>>>>({});
  const readParts = useCallback(
    async (parts: readonly Part[]): Promise<RefreshOutcome> => {
      let refused = false;
      const read = <T,>(
        part: Part,
        ask: () => Promise<Reply<T>>,
        update: (prev: Round, r: Reply<T>) => Partial<Round>,
      ): Promise<boolean> => {
        if (!parts.includes(part)) return Promise.resolve(true);
        const answer = answerWithin(ask(), READ_MS, t("readLate")).catch(unreachable);
        const mine: Promise<boolean> = answer.then((reply) => {
          if (!live.current || refused) return false;
          const newest = asked.current[part];
          if (newest && newest !== mine) return newest;
          if (reply.status === 401) {
            refused = true;
            unauthorized();
            return false;
          }
          setRound((prev) => ({ ...prev, ...update(prev, reply) }));
          return problem(reply) === undefined;
        });
        asked.current[part] = mine;
        return mine;
      };
      const [accounts, status, usage, today, latest] = await Promise.all([
        read("accounts", api.accounts, (prev, r) => ({
          accounts: settle(prev.accounts, r, (b) => b.accounts ?? []),
        })),
        read("status", api.status, (prev, r) => ({ status: settle(prev.status, r, (b) => b) })),
        read(
          "usage",
          () => api.usage(trendQuery(Date.now())),
          (prev, r) => ({ usage: settle(prev.usage, r, (b) => b) }),
        ),
        read(
          "today",
          () => api.usage(flowsQuery(Date.now())),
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
      const unread = unreadParts({ accounts, status, usage, today, latest });
      answered(unread, parts);
      return unread;
    },
    [api, unauthorized],
  );
  const run = useCallback((): Promise<RefreshOutcome> => {
    if (inflight.current) return inflight.current;
    const p = readParts(PARTS).finally(() => {
      inflight.current = undefined;
    });
    inflight.current = p;
    return p;
  }, [readParts]);
  const again = useCallback(async () => {
    await inflight.current;
    return live.current && (await run());
  }, [run]);
  const answered = useRefreshSource("accounts", async (progress) => {
    await inflight.current;
    progress();
    return again();
  });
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
      return readAfter(type, COUNTS_AFTER_MS, ["usage", "today"]);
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

function useOutages(): { list: Outage[]; reload: () => void } {
  const { api } = useKit();
  const read = useLoad("outages", api.outages);
  const list = read.data?.outages ?? [];
  const settling = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(settling.current), []);
  useCoreEvents(["outage.changed", "request.finished"], (signal) => {
    const counts = signal.kind === "event" && signal.event.type === "request.finished";
    if (counts && list.length === 0) return;
    clearTimeout(settling.current);
    settling.current = setTimeout(read.reload, counts ? QUOTA_AFTER_MS : 0);
  });
  return { list, reload: read.reload };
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
  if (verdict.tone !== "bad") return null;
  return (
    <div data-part="home-status" data-verdict={verdict.kind} data-tone={verdict.tone}>
      <Notice tone="danger">
        <strong>{verdict.headline}</strong>
        {verdict.note && ` ${verdict.note}`}
      </Notice>
    </div>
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
        icon="accounts"
        question={t("emptyQuestion")}
        sentence={t("emptySentence")}
        actions={
          reminded ? undefined : (
            <LinkButton href="#/setup" variant="primary">
              {t("guidedSetup")}
            </LinkButton>
          )
        }
      />
      <HomeStartMap
        tools={tools}
        starts={[
          ...kinds.map((k) => ({ extension: k.id, name: kindTitle(k), href: where(k.id) })),
          { name: t("moreKinds"), href: "#/add-account" },
        ]}
      />
    </div>
  );
}

export function HomePage() {
  const p = usePrivacy();
  const { api } = useKit();
  const { round, again } = useRound();
  const naming = useNaming(round.accounts.data);
  const { setup, keys, packages, settings, readSettings, readPackages, readSetup } = useOnce();
  const outages = useOutages();
  const devices = useLoad("devices", api.devices);
  const link = useLoad("link", api.linkStatus);
  useCoreEvents([DEVICES_CHANGED, DEVICE_ASKED, LINK_CHANGED], (signal) => {
    const type = signal.kind === "event" ? signal.event.type : undefined;
    if (type !== LINK_CHANGED) devices.reload();
    if (type === LINK_CHANGED || type === undefined) link.reload();
  });
  const now = useNow(30_000);
  const { accounts, status, usage, today, latest } = round;
  const list = accounts.data;
  const using = useInUse(!!list?.length, latest.data);
  const { traffic, staleAt } = useTrafficRead();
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
  );
  usePageRefresh();

  const fix = useFix(() => {
    readPackages();
    return again();
  });

  const hasAccounts = !!list && list.length > 0;
  const head = <PageHead title={pageTitle("home")} />;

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
  const staleTools = (
    <StaleToolsNotice
      stale={settings?.stale_clients ?? []}
      address={settings?.listen ?? ""}
      onUpdated={readSettings}
    />
  );
  const linked = link.data;
  const counted = usage.phase === "ready" && !!usage.data?.enabled;
  const computers = linked && (linked.state === "linked" || !!devices.data?.devices?.length) && (
    <Kept
      by={[
        linked,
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
  const linkRequests = devices.data?.requests && (
    <LinkRequests
      devices={devices.data}
      rows={lentRows(devices.data.accounts ?? [], list).filter((r) => r.account?.source === "login")}
      reload={devices.reload}
      follow
    />
  );
  if (!list || !grouped || list.length === 0) {
    return (
      <>
        {head}
        <SetupLaterCard />
        <div class="home" data-empty="">
          {computers}
          {linkRequests}
          {staleTools}
          <NoAccounts setup={setup} />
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
  });
  const verdict = verdictOf({
    status: status.data,
    counts: grouped.counts,
    firstBack: grouped.firstBack,
    providers,
    now,
  });
  const context = { now, running, unchecked: statusFailed, packages };
  const shared = sharedProblems(
    grouped.groups.needs.map((a) => ({ account: a, name: a.id, status: accountStatus(a, context) })),
  );
  const saidOnce = groupedIds(shared);
  const needs = accountProblems(
    grouped.groups.needs.filter((a) => !saidOnce.has(a.id)),
    context,
  );
  const down = new Set(outages.list.map((o) => o.provider));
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
  const reads = { accounts, status, usage, today, latest };
  const stale = staleOf(Object.values(reads));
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
          <StaleNotice of={failedReads(reads)} at={stale.at} error={stale.error} onRetry={again} />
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
          verdict={verdict}
          counts={grouped.counts}
          firstBack={grouped.firstBack}
          computers={computers}
          running={inFlight.length}
          quiet={inFlight.length === 0 && latest.data?.length === 0 && usage.data?.total_requests === 0}
          clients={setup?.found.clients}
          newest={latest.data?.[0]}
          account={(id) => naming.byId(id)}
          now={now}
        />
        {linkRequests}
        {staleTools}
        <GoneKeysNotice accounts={list} name={naming.of} />
        <Alert verdict={verdict} />
        <ProblemList problems={shared} now={now} run={fix} />
        <HomeProblemsBand
          accounts={needs}
          out={out}
          tools={failing}
          outages={
            outages.list.length > 0 && (
              <OutageLines outages={outages.list} reload={outages.reload} now={now} />
            )
          }
          broken={
            broken.length > 0 &&
            broken.map((c) => <BrokenToolLine key={c.id} client={c} reload={readSetup} />)
          }
          keys={keys}
          packages={packages}
          run={fix}
          now={now}
        />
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
        <Kept by={[usage, today.data, keys, list, again, now]}>
          {() => (
            <HomeFigures
              usage={usage}
              today={today.data}
              keys={keys}
              subscriptions={list.some((a) => a.kind === "oauth")}
              perUse={list.some((a) => billingOf(a) === "paid")}
              onRetry={again}
              now={now}
            />
          )}
        </Kept>
        <HomeRequests
          usage={usage}
          latest={latest}
          running={inFlight}
          names={{ account: naming.byId, keys, packages }}
          onRetry={again}
          now={now}
        />
        <Kept by={[]}>
          {() => <Slot slot="home.card" title={t("extensionsTitle")} offerTitle={t("addTitle")} />}
        </Kept>
      </div>
    </>
  );
}
