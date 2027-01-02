import type { ComponentProps } from "preact";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { problem, type UsageEvent, type UsageEventsReply, type UsageGroup } from "../api";
import { DEVICES_CHANGED, type Device, deviceUsageArrived } from "../api/devices";
import { usePageFrame } from "../appFrame";
import { Button, Empty, Search, SegmentedControl, SkeletonRows } from "../base";
import type { Reply } from "../host";
import { Kept } from "../kept";
import { TRACE_LOG_ADDRESS } from "../nav";
import {
  accountStatus,
  ProviderMark,
  providerName,
  requestKeyName,
  requestSource,
  StaleNotice,
  StatePane,
  tryAgainWord,
  useNaming,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { isUnanswered, usePageRefresh, useRefreshSource, useSettling, useTurned } from "../refresh";
import { useSave } from "../save";
import { rich, strings } from "../strings";
import { clockText, daysFrom, formatTime } from "../time";
import { Notice, PageHead, TableFrame, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import {
  accountValue,
  coreFilters,
  csvName,
  csvOf,
  FIND_PAGE,
  type Filters,
  filtersOf,
  hasFilters,
  hasWindow,
  isWanted,
  matchesSearch,
  NO_FILTERS,
  NO_WINDOW,
  onAnotherComputer,
  type Picked,
  queryOf,
  readDownTo,
  readNewest,
  SAVE_LIMIT,
  SLOW_MS,
  searchOf,
  traceMode,
  wantedOf,
  windowName,
  withRequest,
  withSearch,
} from "./activity";
import { FilterChip, type FilterChoice, FilterMenu, type FilterOption } from "./activityChips";
import { ActivityScope, RecordOff, recordOffReason } from "./activityParts";
import { activityComputerNames } from "./computers";
import { TRACE_SHAPE } from "./logs.helpers";
import { causesOf, RequestCauses } from "./requestCauses";
import { RequestPane } from "./requestPane";
import type { Run } from "./requestRuns";
import { RequestsChart } from "./requestsChart";
import {
  caughtUp,
  FOLLOW_POLL_MS,
  finishedEvent,
  matchesFilters,
  nearbyPage,
  trimmed,
  useInView,
  useRunning,
  withNewer,
} from "./requestsLive";
import { RunningNow } from "./requestsNow";
import { slug } from "./requestsRunning";
import { dayRuns, isPriced, RequestHeads, RequestsTable } from "./requestsTable";
import {
  type KeptView,
  keptView,
  type List,
  leaveForLog,
  newView,
  recordVisit,
  type Visit,
  visitHere,
} from "./requestsVisit";
import { pageTitle } from "./titles";
import { ToolMark } from "./toolMark";
import { offlineBefore, useLocalLink } from "./usageComputerData";
import { UsageDelay } from "./usageComputers";
import { restName } from "./usageLabels";
import { DEVICE_USAGE_MS } from "./usageRead";
import { midnight } from "./usageView";
import { useRunningElsewhere } from "./useComputers";

const t = strings("requests", {
  save: "Save as spreadsheet",
  showOlder: "Show older",
  fillGap: "Show missing requests",
  original: "Back to original request",
  around: "5 minutes before and after {time}",
  alone: "No other requests were recorded in these 10 minutes.",
  inMonth: "{count} in 30 days",
  clearFilters: "Clear filters",
  find: "Search requests",
  findTrace: "Find in all requests",
  back: "Back to search",
  allRequests: "All requests",
  trace: "Trace ID {id}",
  missing: "This computer has no saved request with that trace ID.",
  unsupported: "This version can’t search all requests by trace ID.",
  searchOlder: "Update pluxy on this computer or go back to search and choose Show older.",
  limited:
    "This version can only check recent requests. Update pluxy on this computer to search all saved requests.",
  invalid: "Could not verify the trace ID in the reply.",
  clearSearch: "Clear search",
  noFoundTitle: "No matching requests",
  noLoaded: "No match in the loaded requests",
  findFurther: "Choose Find in all requests to search the full history without filters.",
  noFound: "No loaded request matches “{search}”.",
  searchLoaded: "Searching the {count} newest requests loaded. Show older to search further.",
  which: "Which requests",
  all: "All",
  failed: "Failed",
  slow: "Slow",
  slowNote: "Waited {seconds} seconds or longer for the first word.",
  whenPick: "Which days",
  anyTime: "Any time",
  today: "Today",
  days7: "7 days",
  days30: "30 days",
  loading: "Reading requests…",
  failedTitle: "Could not read the requests.",
  noRecent: "No recent requests.",
  noRecentText: "Requests from your coding tools show here once a tool uses pluxy.",
  connect: "Connect a tool",
  olderCounted: "pluxy no longer keeps the details of its older requests. {usage} still counts them.",
  usage: "Usage",
  noMatch: "No requests match.",
  noMatchText: "No request pluxy keeps fits these filters.",
  end: "That is every request pluxy keeps, back to {when}.",
  endMatching: "That is every matching request pluxy keeps, back to {when}.",
  endToday: "{time} today",
  endUsage: "Usage counts older ones.",
  checkComputer: "Check the trace ID and try the computer that handled the request.",
  gone: "Request not found in recent history on this computer.",
  lost: {
    one: "pluxy could not save {count} request to disk since it started. They show here until pluxy restarts.",
    other:
      "pluxy could not save {count} requests to disk since it started. They show here until pluxy restarts.",
  },
  logs: "Logs",
  accountProvider: "{account} · {provider}",
  download: "Download requested.",
  downloadCapped: "Download requested for the newest {count} matching requests. pluxy keeps more.",
  savedCapped: "Saved the newest {count} matching requests. pluxy keeps more.",
  saveFailed: "Could not read the requests to save. Try again.",
  newer: { one: "{count} new", other: "{count} new" },
  provider: "Provider",
  account: "Account",
  model: "Model",
  keyKind: "Tool or key",
  device: "Computer",
  when: "When",
});

const NEARBY_MS = 5 * 60_000;
const SHOW = 50;
const DEVICE_POLL_MS = 5_000;
const DAY_MS = 86_400_000;
const PANE_ALONE = 760;
const PANE_MOTION_MS = 160;

export function endWhen(time: string, now: number = Date.now(), locale?: string): string {
  const at = Date.parse(time);
  if (Number.isNaN(at)) return time;
  return daysFrom(at, now) === 0
    ? t("endToday", { time: formatTime(at, "clock", locale) })
    : clockText(at, now, locale);
}

const dayEnd = () => midnight(new Date(), 1).getTime();
const listKey = (filters: Filters, end = dayEnd()) => `${filters.within ? end : 0}:${queryOf(filters)}`;

const olderCursor = (list: List) => list.gap?.before ?? list.rows.at(-1)?.seq;

const restoredList = (view: KeptView, revision: number): List | undefined =>
  view.list && { ...view.list, revision, stale: true };

const topIn = (scroller: HTMLElement, el: HTMLElement) =>
  el.getBoundingClientRect().top - scroller.getBoundingClientRect().top;

function focusFirst(targets: readonly (HTMLElement | null | undefined)[], block: ScrollLogicalPosition) {
  for (const target of targets) {
    if (!target) continue;
    target.focus({ preventScroll: true });
    if (document.activeElement !== target) continue;
    target.scrollIntoView?.({ block });
    return;
  }
}

interface Rows {
  rows: UsageEvent[];
  more: boolean;
}

export function withOlder(newest: Rows, shown: Rows): Rows {
  const last = newest.rows[newest.rows.length - 1];
  if (!last || !shown.rows.some((e) => e.seq === last.seq)) return newest;
  const older = shown.rows.filter((e) => e.seq < last.seq);
  return older.length === 0 ? newest : { rows: [...newest.rows, ...older], more: shown.more };
}

function recentEvents(events: UsageEvent[], arrived: UsageEvent[]) {
  const rows = withNewer(events, arrived);
  return rows.length > FIND_PAGE ? rows.slice(0, FIND_PAGE) : rows;
}

function Running(props: { names: ComponentProps<typeof RunningNow>["names"]; devices?: readonly Device[] }) {
  const { requests, reload } = useRunning(true);
  const elsewhere = useRunningElsewhere(props.devices);
  return <RunningNow requests={[...requests, ...elsewhere]} names={props.names} reload={reload} />;
}

function traceOf(query: URLSearchParams) {
  const id = query.get("trace");
  return id && TRACE_SHAPE.test(id) && !query.has("seq") && !searchOf(query) && !hasFilters(filtersOf(query))
    ? id
    : undefined;
}

export function RequestsPage() {
  const { host } = useKit();
  const key = useMemo(newView, [host]);
  return <RequestHistory key={key} />;
}

function RequestHistory() {
  const { api, host, unauthorized } = useKit();
  const p = usePrivacy();
  const [visit, setVisit] = useState<Visit>(
    () => visitHere() ?? { query: new URLSearchParams(), view: newView(), pushed: false },
  );
  const memory = keptView(host, visit.view);
  const { query, nearby } = visit;
  const filters = filtersOf(query);
  const lookup = traceOf(query);
  const selected = query.get("turn");
  const seq = Number(selected);
  const wanted = lookup
    ? selected === "all"
      ? undefined
      : { trace: lookup, seq: Number.isSafeInteger(seq) && seq > 0 ? seq : undefined }
    : wantedOf(query);
  const want = wanted ? `${wanted.seq ?? ""}/${wanted.trace}` : "";
  const search = searchOf(query);
  const { turn, next, wait, settle } = useTurned();
  const end = useMemo(dayEnd, [turn, visit.view]);
  const key = lookup ?? listKey(filters, end);
  const accounts = useLoad("accounts", api.accounts);
  const devices = useLoad("devices", api.devices);
  const [delivered, setDelivered] = useState(false);
  const [syncingDelivery, setSyncingDelivery] = useState(false);
  const followingDevices = useCoreEvents(
    [DEVICES_CHANGED],
    (signal) => {
      if (deviceUsageArrived(signal)) setDelivered(true);
      else devices.reload();
    },
    !lookup,
  );
  usePoll(
    devices.reload,
    DEVICE_POLL_MS,
    !devices.loading && (!followingDevices || devices.phase === "failed"),
  );
  const currentDevices = devices.phase === "ready" ? devices.data?.devices : undefined;
  const keys = useLoad("keys", api.clientKeys);
  const packages = useLoad("packages", api.packages);
  const settings = useLoad("settings", api.coreSettings);
  const summary = useLoad("usage", () => api.usage("since=30d&bucket=24h"));
  const naming = useNaming(accounts.data?.accounts);
  const requestLog = settings.phase === "loading" ? memory.requestLog : settings.data?.logs.request_log;
  const [list, setList] = useState(() => restoredList(memory, 0));
  const [failure, setFailure] = useState<{ error: string; retry: "refresh" | "catchUp" | "showOlder" }>();
  const [reading, setReading] = useState(true);
  const [older, setOlder] = useState(false);
  const [off, setOff] = useState(false);
  const [expanded, setExpanded] = useState<ReadonlySet<number>>(memory.expanded ?? new Set());
  const [stamp, setStamp] = useState(0);
  const latest = useRef(list);
  latest.current = list;
  const run = useRef(0);
  const arrived = useRef<UsageEvent[] | undefined>(undefined);
  const root = useRef<HTMLDivElement>(null);
  const focusSearch = useRef(false);
  const backButton = useRef<HTMLButtonElement>(null);
  const [listTop, setListTop] = useState<HTMLDivElement | null>(null);
  const grab = useRef(false);
  const leave = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const [leaving, setLeaving] = useState(false);
  const closing = useRef(false);
  const lastOpen = useRef<number | undefined>(undefined);
  const listHidden = useRef(false);
  const newest = useRef(memory.held);
  const restoring = useRef(memory.list?.key === key);
  const reasonsRead = useSettling();
  const saved = useSave();
  const [saving, setSaving] = useState(false);
  const [saveFailed, setSaveFailed] = useState(false);
  const [capped, setCapped] = useState(false);

  const coreFilter = () => coreFilters(filters, accounts.data?.accounts);
  const everyFailed = filters.failed ? listKey({ ...filters, reason: undefined }, end) : "";
  const [failedSeen, setFailedSeen] = useState(memory.failed);
  const pendingFailures = useRef<{
    read: ReturnType<typeof api.usageEventsBefore>;
    arrived: UsageEvent[];
  }>(undefined);
  const pendingLocal = useRef<UsageEvent[]>([]);
  const shown = list?.key === key ? list : undefined;
  const answer = shown?.answer?.want === want ? shown.answer : undefined;
  const opened =
    wanted && shown?.rows.find((e) => (answer?.seq ? e.seq === answer.seq : isWanted(e, wanted)));
  const open = opened?.seq;
  const local = opened && !onAnotherComputer(opened);
  const otherFilters = filters.model || filters.provider || filters.account || filters.key;
  const delayed = offlineBefore(
    nearby ? [] : (currentDevices ?? []),
    filters.device,
    filters.until ? Date.parse(filters.until) : undefined,
  ).filter((d) => !otherFilters || shown?.rows.some((e) => e.device === d.id));
  const link = useLocalLink(
    !!(
      currentDevices?.length ||
      summary.data?.devices?.length ||
      filters.device ||
      opened ||
      shown?.rows.some((e) => e.device)
    ),
  );
  const here = link?.core_id;
  const deviceNames = activityComputerNames(currentDevices, summary.data?.devices, p, {
    homeId: devices.loading ? undefined : link?.homeId,
    events: shown?.rows,
  });
  const linked = new Map(currentDevices?.map((d) => [d.id, deviceNames.get(d.id) ?? p.id(d.name)]));
  const computerName = (e: UsageEvent) => (e.device && deviceNames.get(e.device)) || p.id(e.device_name);
  const computer = local ? here : opened?.device;
  const gone = answer !== undefined && answer.seq === undefined;
  const seek = opened || gone ? "" : want;

  useEffect(() => {
    if (!filters.within || open) return;
    let timer: ReturnType<typeof setTimeout>;
    const check = () => {
      clearTimeout(timer);
      if (document.hidden) return;
      if (dayEnd() !== end) next();
      else timer = setTimeout(check, end - Date.now());
    };
    check();
    document.addEventListener("visibilitychange", check);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", check);
    };
  }, [filters.within, end, open, next]);

  const visitRef = useRef(visit);
  const leftForSettings = useRef<HTMLElement | undefined>(undefined);
  const show = (next: Visit) => {
    visitRef.current = next;
    setVisit(next);
  };
  const arrive = () => {
    const last = visitRef.current;
    clearTimeout(leave.current);
    setLeaving(false);
    closing.current = false;
    const next = visitHere(last);
    if (!next) return;
    grab.current = false;
    focusSearch.current = last.fromSearch === next.view;
    if (next.view !== last.view) {
      const back = keptView(host, next.view);
      setList(restoredList(back, turn));
      setExpanded(back.expanded ?? new Set());
      setFailedSeen(back.failed);
      newest.current = back.held;
      restoring.current =
        back.list !== undefined && back.list.key === (traceOf(next.query) ?? listKey(filtersOf(next.query)));
    }
    show(next);
  };
  const arriveRef = useRef(arrive);
  arriveRef.current = arrive;
  useEffect(() => {
    const onHash = () => arriveRef.current();
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);
  const go = (next: Visit, how: "push" | "replace") => {
    recordVisit(next, how);
    show(next);
  };

  const readFailures = () => {
    const all = coreFilters({ ...filters, reason: undefined }, accounts.data?.accounts);
    const read = api.usageEventsBefore(all, 0, FIND_PAGE);
    pendingFailures.current = { read, arrived: [] };
    void read.then((r) => {
      const pending = pendingFailures.current;
      if (pending?.read !== read) return;
      if (r.status === 200 && r.body)
        setFailedSeen({ key: everyFailed, events: recentEvents(r.body.events, pending.arrived) });
      pendingFailures.current = undefined;
      reasonsRead.settle(turn, !isUnanswered(r));
    });
  };
  useEffect(() => {
    if (accounts.phase === "loading") return;
    if (!everyFailed) return reasonsRead.settle(turn, true);
    readFailures();
    return () => {
      pendingFailures.current = undefined;
    };
  }, [everyFailed, turn, accounts.phase, reasonsRead]);

  const controller = useMemo(() => new AbortController(), [key, visit.view, turn]);
  useEffect(() => () => controller.abort(), [controller]);
  const read = async (before: number, limit: number): Promise<Reply<UsageEventsReply>> => {
    if (lookup) {
      const r = await api.usageEventsBefore({ trace: lookup }, before, 100, controller.signal);
      const body = r.body;
      if (r.status !== 200 || !body) return r;
      if (body.enabled === false || (body.trace === undefined && !before))
        return { ...r, body: { ...body, events: [], more: false } };
      if (body.trace !== lookup || !Array.isArray(body.events) || body.events.some((e) => e?.id !== lookup))
        return { status: 502, error: { code: "trace", message: t("invalid") } };
      return r;
    }
    const shared = !before && everyFailed && everyFailed === key && pendingFailures.current;
    if (!shared) return api.usageEventsBefore(coreFilter(), before, limit);
    const r = await shared.read;
    if (r.status !== 200 || !r.body || r.body.events.length <= limit) return r;
    return { ...r, body: { ...r.body, events: r.body.events.slice(0, limit), more: true } };
  };
  useEffect(() => {
    if (accounts.phase === "loading") return;
    setOlder(false);
    if (shown?.revision === turn && !seek) {
      setReading(false);
      setFailure(undefined);
      if (shown.stale && !lookup) void catchUp();
      settle(turn, true);
      return;
    }
    const mine = ++run.current;
    const landing = !shown || seek !== "";
    arrived.current = [];
    setReading(true);
    setFailure(undefined);
    void (async () => {
      let rows: UsageEvent[];
      let more: boolean;
      let answered: List["answer"];
      let enabled: boolean | undefined;
      const target = nearby
        ? { seq: Math.min(nearby.seq, wanted?.seq ?? nearby.seq), trace: "" }
        : (wanted ?? (lookup ? { trace: lookup } : undefined));
      let first = lookup ? await read(0, SHOW) : undefined;
      if (mine !== run.current) return;
      let newerTurns: Rows | undefined;
      if (wanted?.seq && !opened && first?.body?.more && first.body.next > wanted.seq) {
        newerTurns = { rows: first.body.events, more: true };
        first = await read(wanted.seq + 1, SHOW);
      }
      if (mine !== run.current) return;
      const limited = !!(
        first?.status === 200 &&
        first.body &&
        first.body.enabled !== false &&
        first.body.trace === undefined
      );
      if (target && (!lookup || (limited && !visit.fromSearch))) {
        const r = await readDownTo(
          target,
          SHOW,
          async (before, limit) => {
            if (mine !== run.current) return { status: 0 };
            const reply = lookup
              ? await api.usageEventsBefore({}, before, limit, controller.signal)
              : await read(before, limit);
            if (reply.body?.enabled === false) enabled = false;
            return reply;
          },
          nearby ? SHOW : 0,
        );
        if (mine !== run.current) return;
        if ("unauthorized" in r) return unauthorized();
        if ("error" in r) {
          arrived.current = undefined;
          setFailure({ error: r.error, retry: "refresh" });
          setReading(false);
          settle(turn, false);
          return;
        }
        ({ rows, more } = r);
        if (lookup) {
          rows = rows.filter((e) => e.id === lookup);
          more = false;
        }
        if (wanted && !lookup) {
          const seq = nearby
            ? rows.find((e) => isWanted(e, wanted))?.seq
            : r.found
              ? rows[rows.length - 1]?.seq
              : undefined;
          answered = { want, seq };
        }
      } else {
        const r = first ?? (await read(0, SHOW));
        if (mine !== run.current) return;
        if (r.status === 401) return unauthorized();
        const why = problem(r);
        if (why !== undefined || !r.body) {
          arrived.current = undefined;
          setFailure({ error: why ?? "", retry: "refresh" });
          setReading(false);
          settle(turn, false);
          return;
        }
        enabled = r.body.enabled;
        rows = r.body.events;
        more = r.body.more;
      }
      const before = latest.current;
      const again = before?.key === key ? before : undefined;
      setOff(enabled === false);
      const newest = { rows: withNewer(rows, arrived.current ?? []), more };
      const combined = newerTurns
        ? nearbyPage(newest, newerTurns)
        : !again
          ? newest
          : nearby || lookup
            ? nearbyPage(again, newest)
            : withOlder(newest, again);
      if (lookup && wanted) answered = { want, seq: combined.rows.find((e) => isWanted(e, wanted))?.seq };
      arrived.current = undefined;
      setList({
        key,
        ...combined,
        at: Date.now(),
        revision: turn,
        answer: answered,
        limited,
        older: again?.older,
      });
      if (landing) {
        const traced = answered?.seq;
        grab.current = traced !== undefined;
        setExpanded(new Set(traced === undefined ? [] : [traced]));
        setStamp((n) => n + 1);
      }
      setReading(false);
      settle(turn, true);
    })();
    return () => {
      run.current++;
      arrived.current = undefined;
    };
  }, [key, seek, turn, visit.view, accounts.phase, settle]);

  useEffect(() => () => clearTimeout(leave.current), []);

  const inView = useInView(listTop);
  const atTop = inView.known();
  const catchingUp = useRef(0);
  const catchUp = async () => {
    if (arrived.current || list?.key !== key) return;
    const mine = run.current;
    const attempt = ++catchingUp.current;
    const r = await read(0, SHOW);
    if (mine !== run.current || attempt !== catchingUp.current) return;
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    const { body } = r;
    if (why !== undefined || !body) return setFailure({ error: why ?? "", retry: "catchUp" });
    setFailure(undefined);
    setOff(body.enabled === false);
    inView.measure();
    setList((l) => {
      if (l?.key !== key) return l;
      const top = list.rows[0]?.seq;
      const next = nearby
        ? nearbyPage(l, { rows: body.events, more: body.more }, top)
        : l.rows[0]?.seq === top
          ? caughtUp(l, body)
          : withOlder({ rows: withNewer(body.events, l.rows), more: body.more }, l);
      return { ...l, ...next, stale: false, at: Date.now() };
    });
  };
  const sync = () => {
    if (lookup || arrived.current || !shown) return;
    if (everyFailed) readFailures();
    return catchUp();
  };
  const syncDelivery = useRef(sync);
  syncDelivery.current = sync;
  useEffect(() => {
    if (!delivered || reading || syncingDelivery) return;
    const timer = setTimeout(async () => {
      setDelivered(false);
      setSyncingDelivery(true);
      try {
        await syncDelivery.current();
      } finally {
        setSyncingDelivery(false);
      }
    }, DEVICE_USAGE_MS);
    return () => clearTimeout(timer);
  }, [delivered, reading, syncingDelivery]);
  const addFinished = (events: UsageEvent[]) => {
    if (lookup) return;
    const selected = coreFilter();
    const all = selected.error_code ? { ...selected, error_code: "" } : selected;
    const matching = events.filter((e) => matchesFilters(e, all, here));
    if (!matching.length) return;
    if (everyFailed) {
      const pending = pendingFailures.current;
      if (pending) pending.arrived = recentEvents(pending.arrived, matching);
      setFailedSeen((s) => (s?.key === everyFailed ? { ...s, events: recentEvents(s.events, matching) } : s));
    }
    const rows = selected.error_code ? matching.filter((e) => matchesFilters(e, selected, here)) : matching;
    if (!rows.length) return;
    arrived.current?.push(...rows);
    const free = inView.measure() && open === undefined;
    setList((l) => {
      if (l?.key !== key) return l;
      const next = { ...l, rows: withNewer(l.rows, rows), at: Date.now() };
      return free && !nearby && !l.older && !l.answer?.seq ? trimmed(next) : next;
    });
  };
  useLayoutEffect(() => {
    if (here && pendingLocal.current.length) addFinished(pendingLocal.current);
    pendingLocal.current = [];
  }, [here, filters.device]);
  const following = useCoreEvents(
    ["request.finished"],
    (signal) => {
      if (lookup) return;
      if (signal.kind === "resync") {
        if (arrived.current || !shown) return void next();
        return void sync();
      }
      const event = finishedEvent(signal.event);
      if (!event) return;
      if (!event.device && !here && filters.device && !linked.has(filters.device)) {
        if (matchesFilters(event, { ...coreFilter(), device: "", error_code: "" }))
          pendingLocal.current = recentEvents(pendingLocal.current, [event]);
        return;
      }
      addFinished([event]);
    },
    !lookup,
  );
  usePoll(sync, FOLLOW_POLL_MS, !following);
  useCoreEvents(
    ["config.changed"],
    () => {
      settings.reload();
      keys.reload();
    },
    !lookup,
  );

  const listHides = () =>
    (root.current?.querySelector<HTMLElement>(".req-split")?.clientWidth ?? Number.POSITIVE_INFINITY) <=
    PANE_ALONE;
  const focusPane = () => root.current?.querySelector<HTMLElement>('[data-part="detail"]')?.focus();
  const rowOf = (seq: number) =>
    root.current?.querySelector<HTMLElement>(`[data-seq="${seq}"] .req-open`) ?? undefined;
  const isTrace = (link: Element) => !!link.closest('[data-part="trace-id"]');
  const logLink = (from: KeptView["leftBy"]) => {
    if (!from) return undefined;
    const links = root.current?.querySelectorAll<HTMLElement>('[data-part="detail"] a') ?? [];
    return [...links].find((a) => a.getAttribute("href") === from.href && isTrace(a) === from.trace);
  };
  const frame = () => root.current?.closest<HTMLElement>("[data-pane]") ?? undefined;
  const scrollToListTop = (at: number | undefined) => {
    const scroller = frame();
    if (!scroller || !listTop) return;
    scroller.scrollTop = at === undefined ? 0 : scroller.scrollTop + topIn(scroller, listTop) - at;
  };

  useLayoutEffect(() => {
    const before = lastOpen.current;
    lastOpen.current = open;
    if (open !== undefined) {
      listHidden.current = listHides();
      setExpanded((all) => (all.has(open) ? all : new Set(all).add(open)));
      if (listHidden.current) focusPane();
      else if (!restoring.current) rowOf(open)?.scrollIntoView?.({ block: "nearest" });
      return;
    }
    if (before === undefined || !shown) return;
    if (listHidden.current) scrollToListTop(memory.listTop);
    listHidden.current = false;
    if (document.activeElement && document.activeElement !== document.body) return;
    focusFirst(
      [
        rowOf(before),
        root.current?.querySelector<HTMLElement>(".req-open"),
        document.querySelector<HTMLElement>('[data-part="page-title"]'),
      ],
      "nearest",
    );
  }, [open]);

  useLayoutEffect(() => {
    if (!restoring.current || !listTop) return;
    const scroller = frame();
    if (open === undefined || !listHides()) scrollToListTop(memory.listTop);
    else if (scroller && memory.pane?.seq === open) scroller.scrollTop = memory.pane.scroll;
    const leftBy = open === undefined ? undefined : logLink(memory.leftBy);
    memory.leftBy = undefined;
    if (leftBy) focusFirst([leftBy], "nearest");
    else if (open !== undefined && !listHides()) rowOf(open)?.focus({ preventScroll: true });
    restoring.current = false;
  }, [visit.view, listTop]);

  useEffect(() => {
    const at = leftForSettings.current;
    if (!at || at.closest("[inert]")) return;
    leftForSettings.current = undefined;
    if (at.isConnected) at.focus({ preventScroll: true });
  });

  const noteSettingsOpened = (e: FocusEvent) => {
    const { target, relatedTarget: to } = e;
    if (target instanceof HTMLElement && to instanceof Element && to.closest('[data-part="settings"]'))
      leftForSettings.current = target;
  };

  const noteLogOpened = (e: MouseEvent) => {
    if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
    const link = e.target instanceof Element ? e.target.closest("a") : null;
    const href = link?.getAttribute("href") ?? "";
    memory.leftBy = link && href.startsWith(TRACE_LOG_ADDRESS) ? { href, trace: isTrace(link) } : undefined;
    if (memory.leftBy) leaveForLog(href);
  };

  const readScroll = () => {
    const scroller = frame();
    if (!scroller || restoring.current) return;
    if (listTop && listTop.getClientRects().length > 0)
      memory.listTop = scroller.scrollTop > 0 ? topIn(scroller, listTop) : undefined;
    else if (open !== undefined) memory.pane = { seq: open, scroll: scroller.scrollTop };
  };
  useLayoutEffect(() => {
    const scroller = frame();
    readScroll();
    scroller?.addEventListener("scroll", readScroll, { passive: true });
    return () => scroller?.removeEventListener("scroll", readScroll);
  }, [memory, listTop, open]);

  useLayoutEffect(() => {
    Object.assign(memory, { list, expanded, held: newest.current, failed: failedSeen, requestLog });
  });

  useEffect(() => {
    const seq = list?.answer?.seq ?? nearby?.seq;
    if (seq === undefined || stamp === 0) return;
    focusFirst(
      [rowOf(seq), root.current?.querySelector<HTMLElement>('[data-part="detail"]')],
      open && listHides() ? "start" : "center",
    );
  }, [stamp]);

  const selection = (event?: UsageEvent) =>
    lookup
      ? new URLSearchParams({ trace: lookup, turn: event ? String(event.seq) : "all" })
      : new URLSearchParams(withRequest(query.toString(), event));
  const pick = (seq: number, take: boolean) => {
    const event = shown?.rows.find((e) => e.seq === seq);
    if (!event || closing.current) return;
    clearTimeout(leave.current);
    setLeaving(false);
    readScroll();
    grab.current = take;
    const next = selection(event);
    if (opened) return go({ ...visit, query: next }, "replace");
    go({ ...visit, query: next, pushed: true }, "push");
  };
  const seeNearby = (device: string, event: UsageEvent) => {
    readScroll();
    const at = Date.parse(event.timestamp);
    const query = queryOf({
      ...NO_FILTERS,
      device,
      since: new Date(at - NEARBY_MS).toISOString(),
      until: new Date(at + NEARBY_MS).toISOString(),
    });
    go(
      { query: new URLSearchParams(query), view: newView(), pushed: false, nearby: { seq: event.seq, at } },
      "push",
    );
  };
  const closePane = () => {
    if (closing.current) return;
    const done = () => {
      if (visit.pushed) {
        closing.current = true;
        history.back();
        return;
      }
      setLeaving(false);
      go({ ...visit, query: selection() }, "replace");
    };
    const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? true;
    if (still || listHides()) return done();
    clearTimeout(leave.current);
    setLeaving(true);
    leave.current = setTimeout(done, PANE_MOTION_MS);
  };
  const setQuery = (next: string) =>
    go({ query: new URLSearchParams(next), view: newView(), pushed: false }, "replace");
  const trace = TRACE_SHAPE.test(search.trim()) ? search.trim() : undefined;
  const findTrace = () => {
    if (!trace) return;
    readScroll();
    go(
      { query: new URLSearchParams({ trace }), view: newView(), pushed: false, fromSearch: visit.view },
      "push",
    );
  };
  useLayoutEffect(() => {
    if (lookup && !shown) backButton.current?.focus();
    if (!focusSearch.current) return;
    focusSearch.current = false;
    root.current?.querySelector<HTMLInputElement>('[type="search"]')?.focus();
  }, [visit.view]);
  const setFilters = (next: Filters) => setQuery(withSearch(queryOf(next), search));
  const setSearch = (next: string) =>
    go({ ...visit, query: new URLSearchParams(withSearch(query.toString(), next)) }, "replace");
  const refresh = () => {
    next();
    accounts.reload();
    devices.reload();
    keys.reload();
    settings.reload();
    summary.reload();
  };

  usePageRefresh();
  const answered = useRefreshSource("requests", () => wait(next()), shown?.at);
  useRefreshSource("failed", () => reasonsRead.wait(turn + 1));
  useEffect(() => {
    if (!reading) answered(failure === undefined);
  }, [reading, failure, answered]);

  const showOlder = async () => {
    if (!shown) return;
    const before = olderCursor(shown);
    if (!before) return;
    const mine = run.current;
    setOlder(true);
    const r = await read(before, SHOW);
    if (mine !== run.current) return;
    setOlder(false);
    if (lookup && r.body?.enabled === false) return setOff(true);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined || !r.body) {
      setFailure({ error: why ?? "", retry: "showOlder" });
      return;
    }
    setFailure(undefined);
    const body = r.body;
    setList((l) => {
      if (l?.key !== key || olderCursor(l) !== before) return l;
      const next = l.gap
        ? nearbyPage(l, { rows: body.events, more: body.more, before })
        : { rows: [...l.rows, ...body.events], more: body.more };
      return { ...l, ...next, older: true, at: Date.now() };
    });
  };

  const save = async () => {
    setSaving(true);
    setSaveFailed(false);
    saved.clear();
    const r = await readNewest((before, limit) => api.usageEventsBefore(coreFilter(), before, limit));
    if ("unauthorized" in r) {
      setSaving(false);
      return unauthorized();
    }
    if ("error" in r) {
      setSaveFailed(true);
      setSaving(false);
      return;
    }
    setCapped(r.capped);
    const download = r.capped ? t("downloadCapped", { count: SAVE_LIMIT.toLocaleString() }) : t("download");
    await saved.save(csvName(), csvOf(r.events), "text/csv;charset=utf-8", download);
    setSaving(false);
  };

  const recordOff = off || summary.data?.enabled === false;
  const accountList = accounts.data?.accounts ?? [];
  const providers = [...new Set(accountList.flatMap((a) => (a.extension ? [a.extension] : [])))]
    .map((value) => ({
      value,
      label: providerName(value),
      mark: <ProviderMark extension={value} size="small" />,
    }))
    .sort((a, b) => a.label.localeCompare(b.label));
  const accountOptions = accountList
    .map((a) => ({
      value: a.id,
      label: naming.of(a),
      mark: <ProviderMark extension={a.extension} size="small" />,
    }))
    .sort((a, b) => a.label.localeCompare(b.label));
  const models = [...new Set((summary.data?.models ?? []).map((m) => m.name))]
    .sort((a, b) => a.localeCompare(b))
    .map((value) => ({ value, label: value }));
  const keyOptions = (keys.data?.keys ?? [])
    .map((k) => {
      const label = requestKeyName(k.id, keys.data?.keys, undefined, p.id) ?? k.id;
      return {
        value: k.id,
        label,
        mark: k.label?.trim() && !p.on ? <ToolMark id={slug(k.label)} name={k.label} /> : undefined,
      };
    })
    .sort((a, b) => a.label.localeCompare(b.label));
  const deviceOptions = Array.from(deviceNames, ([value, label]) => ({ value, label }))
    .filter((d) => d.value !== here)
    .sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true }));
  if (here) deviceOptions.unshift({ value: here, label: restName("device") });
  const counted = (options: FilterOption[], groups: UsageGroup[] | undefined, idsOf = (id: string) => [id]) =>
    options.map((o) => {
      const ids = idsOf(o.value);
      const count = groups?.find((g) => ids.includes(g.name))?.total_requests;
      return count ? { ...o, hint: t("inMonth", { count: count.toLocaleString() }) } : o;
    });
  const accountIds = (id: string) => {
    const known = accountList.find((a) => a.id === id)?.public_id;
    return known ? [id, known] : [id];
  };
  const used = summary.data;
  const selects: Omit<FilterChoice<Picked>, "value">[] = [
    { filter: "provider", kind: t("provider"), icon: "layers", options: counted(providers, used?.providers) },
    {
      filter: "account",
      kind: t("account"),
      icon: "user",
      options: counted(accountOptions, used?.accounts, accountIds),
    },
    { filter: "model", kind: t("model"), icon: "cpu", options: counted(models, used?.models) },
    { filter: "key", kind: t("keyKind"), icon: "key", options: counted(keyOptions, used?.keys) },
    { filter: "device", kind: t("device"), icon: "computer", options: counted(deviceOptions, used?.devices) },
  ];
  const valueFor = (filter: Picked) =>
    filter === "account" ? accountValue(filters.account, accountList) : filters[filter];
  const offered: FilterChoice<Picked>[] = selects
    .filter(
      (s) =>
        filters[s.filter] !== "" || (s.filter === "device" ? deviceNames.size > 0 : s.options.length >= 2),
    )
    .map((s) => {
      const value = valueFor(s.filter);
      const known = s.options.some((o) => o.value === value);
      const label = s.filter === "device" ? p.id(value) : value;
      const options = value && !known ? [...s.options, { value, label }] : s.options;
      return { ...s, options, value };
    });
  const applied = offered.filter((s) => s.value !== "");
  const span = windowName(filters);
  const optionOf = (s: FilterChoice<Picked>) => s.options.find((o) => o.value === s.value);
  const nameOf = (s: FilterChoice<Picked>) =>
    optionOf(s)?.label ?? (s.filter === "provider" ? providerName(s.value) : s.value);
  const markOf = (s: FilterChoice<Picked>) =>
    s.filter === "provider" ? <ProviderMark extension={s.value} size="small" /> : optionOf(s)?.mark;
  const lost = (summary.data?.dropped ?? 0) + (summary.data?.write_errors ?? 0);
  const accountFor = (id: string) => accountList.find((a) => a.id === id || a.public_id === id);
  const idOf = (id: string) => accountFor(id)?.id ?? id;
  const editable = (id: string) => accountFor(id)?.source === "login";
  const signIn = (id: string) => {
    const account = accountFor(id);
    const status = account && accountStatus(account, { now: Date.now() });
    return status?.condition.kind === "needs_login" && status.fix?.kind === "link" ? status.fix : undefined;
  };
  const choiceName = (id: string) => {
    const account = accountFor(id);
    const name = naming.byId(id);
    if (!account?.extension || !accountList.some((a) => a.id !== account.id && naming.of(a) === name))
      return name;
    return t("accountProvider", { account: name, provider: providerName(account.extension) });
  };
  const last = shown?.rows[shown.rows.length - 1];
  const oldest = summary.data?.kept_since ? Date.parse(summary.data.kept_since) : Number.NaN;
  const usageOlder =
    !!last && !hasFilters(filters) && !Number.isNaN(oldest) && oldest + DAY_MS < Date.parse(last.timestamp);
  usePageFrame({ width: opened ? "full" : undefined });
  const seen = failedSeen && failedSeen.key === everyFailed ? failedSeen.events : undefined;
  const causes = useMemo(() => {
    const groups = causesOf(seen ?? []);
    if (filters.reason && !groups.some((c) => c.group === filters.reason))
      groups.push({ group: filters.reason, count: 0, pinned: 0, accounts: [], models: [] });
    return groups;
  }, [seen, filters.reason]);
  const recordedName = (id: string, stored?: string) => p.id(stored) || naming.byId(id);
  const found = (e: UsageEvent) =>
    matchesSearch(
      e,
      search,
      {
        model: p.text(e.model),
        computer: computerName(e),
        account: e.account ? recordedName(e.account, e.account_name) : undefined,
        source: requestSource({
          event: e,
          keys: keys.data?.keys,
          packages: packages.data?.packages,
          mask: p.id,
        })?.name,
      },
      providerName,
    );
  const searching = search.trim() !== "";
  if ((atTop && !restoring.current) || newest.current?.key !== key)
    newest.current = shown && { key, top: shown.rows[0]?.seq ?? 0 };
  const held = atTop || lookup ? undefined : newest.current;
  const matches = shown ? shown.rows.filter(found) : [];
  const heldTop = held?.top;
  const matching = heldTop === undefined ? matches : matches.filter((e) => e.seq <= heldTop);
  const newer = matches.length - matching.length;
  const priced = matching.some(isPriced);

  if (nearby) matching.sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp));
  const days = dayRuns(matching, undefined, !!nearby || !!lookup);
  const listed = days.flatMap((d) => d.runs.flatMap((r) => r.events));
  const isExpanded = (run: Run) => run.events.some((e) => e.seq === open || expanded.has(e.seq));
  const expand = (run: Run, now: boolean) => {
    const seqs = new Set(run.events.map((e) => e.seq));
    if (!now && open !== undefined && seqs.has(open)) closePane();
    setExpanded((all) => new Set([...all].filter((seq) => !seqs.has(seq)).concat(now ? run.key : [])));
  };

  const step = (by: -1 | 1, from: "row" | "pane") => {
    const here = root.current;
    if (from === "row") {
      const buttons = [...(here?.querySelectorAll<HTMLElement>(".req-open") ?? [])];
      const next = buttons[buttons.indexOf(document.activeElement as HTMLElement) + by];
      if (!next) return;
      next.focus();
      next.scrollIntoView?.({ block: "nearest" });
      const seq = next.closest("[data-seq]")?.getAttribute("data-seq");
      if (open !== undefined && seq) pick(Number(seq), false);
      return;
    }
    const next = listed[listed.findIndex((e) => e.seq === open) + by];
    if (next) pick(next.seq, true);
  };

  const names = { account: naming.byId, keys: keys.data?.keys, packages: packages.data?.packages };
  const backToOriginal = () => {
    clearTimeout(leave.current);
    history.go(visit.pushed ? -2 : -1);
  };
  const nearbyHeader = nearby && (
    <div class="req-nearby">
      <Button icon="arrowLeft" size="small" onClick={backToOriginal}>
        {t("original")}
      </Button>
      <span>{filters.device === here ? restName("device") : deviceNames.get(filters.device)}</span>
      <span>{t("around", { time: formatTime(nearby.at, "moment") })}</span>
    </div>
  );
  const table = (
    <TableFrame>
      <RequestsTable
        days={days}
        names={{ ...names, account: recordedName, computer: computerName }}
        priced={priced}
        open={open}
        isExpanded={isExpanded}
        keys={{
          nearby,
          onStep: (by) => step(by, "row"),
          onEnter: focusPane,
          onEscape: opened ? closePane : nearby ? backToOriginal : undefined,
        }}
        onOpen={(seq, now) => (now ? pick(seq, listHides()) : closePane())}
        onExpand={expand}
      />
    </TableFrame>
  );

  const body = () => {
    if (recordOff) return <RecordOff />;
    if (!shown && failure === undefined) {
      return (
        <div class="req-split-grid req-loading" data-part="requests-loading" aria-busy="true">
          <div class="req-list">
            <div class="requests-table req-skeleton-table" data-cost="">
              <div class="req-head-row" aria-hidden="true">
                <RequestHeads as="span" priced />
              </div>
              <div class="req-skeleton">
                <SkeletonRows rows={8} height="24px" label={t("loading")} />
              </div>
            </div>
          </div>
        </div>
      );
    }
    if (!shown) {
      return (
        <StatePane
          kind="failed"
          title={t("failedTitle")}
          details={failure?.error}
          primary={{ label: tryAgainWord(), onClick: refresh }}
        />
      );
    }
    const stale = failure !== undefined && (
      <StaleNotice
        of={[{ what: "requests" }]}
        at={shown.at}
        error={failure.error}
        onRetry={{ refresh, catchUp: sync, showOlder }[failure.retry]}
      />
    );
    if (shown.rows.length === 0 && !trace) {
      if (lookup) {
        const unsupported = shown.limited && visit.fromSearch;
        return (
          <>
            {stale}
            <StatePane
              kind="empty"
              title={t(unsupported ? "unsupported" : shown.limited ? "gone" : "missing")}
            >
              {t(unsupported ? "searchOlder" : shown.limited ? "limited" : "checkComputer")}
            </StatePane>
          </>
        );
      }
      if (hasFilters(filters))
        return (
          <>
            {stale}
            <div class="req-empty-card">
              <Empty
                variant="filter"
                icon="filter"
                question={t("noMatch")}
                sentence={t("noMatchText")}
                actions={
                  <Button size="small" onClick={() => setQuery("")}>
                    {t("clearFilters")}
                  </Button>
                }
              />
            </div>
          </>
        );
      const counted = (summary.data?.total_requests ?? 0) > 0;
      return (
        <>
          {stale}
          <StatePane
            kind="empty"
            title={t(gone ? "gone" : "noRecent")}
            secondary={counted || gone ? undefined : { label: t("connect"), href: "#/tools" }}
          >
            {gone
              ? t("checkComputer")
              : counted
                ? rich(t("olderCounted"), { usage: <a href="#/usage">{t("usage")}</a> })
                : t("noRecentText")}
          </StatePane>
        </>
      );
    }
    if (matching.length === 0 && searching) {
      return (
        <>
          {stale}
          <div class="req-empty-card">
            <Empty
              variant="filter"
              icon="search"
              question={t(trace ? "noLoaded" : "noFoundTitle")}
              sentence={trace ? t("findFurther") : t("noFound", { search: search.trim() })}
              actions={
                <>
                  {shown.more && (
                    <Button
                      size="small"
                      variant={trace ? "secondary" : "primary"}
                      onClick={showOlder}
                      busy={older}
                    >
                      {t("showOlder")}
                    </Button>
                  )}
                  <Button size="small" onClick={() => setSearch("")}>
                    {t("clearSearch")}
                  </Button>
                </>
              }
            />
          </div>
        </>
      );
    }
    return (
      <>
        {stale}
        {shown.limited && <Notice tone="muted">{t("limited")}</Notice>}
        {gone && <Notice tone="muted">{t("gone")}</Notice>}
        <div class="req-split" data-part="requests-split">
          <div ref={setListTop} class="req-top" />
          {newer > 0 && (
            <div class="req-new" data-part="requests-new">
              <Button size="small" onClick={() => listTop?.scrollIntoView({ block: "center" })}>
                {t("newer", { count: newer })}
              </Button>
            </div>
          )}
          <div class="req-split-grid" data-open={opened ? "" : undefined}>
            <div class="activity-list req-list">
              {nearbyHeader}
              <div class="req-card">{table}</div>
              {searching && shown.more && (
                <p class="req-cost-note">{t("searchLoaded", { count: shown.rows.length })}</p>
              )}
              <div class="activity-end">
                {shown.gap || shown.more ? (
                  <Button size="small" variant="ghost" onClick={showOlder} busy={older}>
                    {t(shown.gap ? "fillGap" : "showOlder")}
                  </Button>
                ) : nearby && shown.rows.length === 1 && last?.seq === nearby.seq ? (
                  <p>{t("alone")}</p>
                ) : (
                  !lookup &&
                  last &&
                  !delayed.length && (
                    <p>
                      {t(hasFilters(filters) || searching ? "endMatching" : "end", {
                        when: endWhen(last.timestamp),
                      })}
                      {usageOlder && (
                        <>
                          {" "}
                          <a href="#/usage">{t("endUsage")}</a>
                        </>
                      )}
                    </p>
                  )
                )}
              </div>
            </div>
            {opened && (
              <RequestPane
                key={opened.seq}
                event={opened}
                linked={linked}
                recordedComputer={computerName(opened)}
                localName={link?.name}
                name={naming.byId}
                choiceName={choiceName}
                idOf={idOf}
                editable={editable}
                signIn={signIn}
                identities={accounts.data?.accounts.flatMap(accountIdentities)}
                keys={keys.data?.keys}
                packages={packages.data?.packages}
                trace={traceMode(opened, requestLog)}
                grab={grab.current}
                leaving={leaving}
                onNearby={computer && !nearby ? () => seeNearby(computer, opened) : undefined}
                onClose={closePane}
                onStep={(by) => step(by, "pane")}
              />
            )}
          </div>
        </div>
      </>
    );
  };

  return (
    <div
      ref={root}
      class="activity"
      data-part="activity"
      data-open={opened && !recordOff && !(searching && matching.length === 0) ? "" : undefined}
      onFocusOut={noteSettingsOpened}
      onClickCapture={noteLogOpened}
    >
      <PageHead
        title={pageTitle("requests")}
        actions={
          !lookup && (
            <span title={recordOff ? recordOffReason() : undefined}>
              <Button
                size="small"
                onClick={save}
                disabled={recordOff || saving || (reading && !shown) || shown?.rows.length === 0}
                busy={saving}
                icon="download"
              >
                {t("save")}
              </Button>
            </span>
          )
        }
      />
      <ActivityScope
        filtered={
          !!(searching || lookup || nearby || applied.length || span || filters.failed || filters.slow)
        }
      />
      {!recordOff && lost > 0 && (
        <Notice tone="warn">
          {t("lost", { count: lost })} <a href="#/logs">{t("logs")}</a>
        </Notice>
      )}
      {saved.notice}
      {saveFailed && <Notice tone="danger">{t("saveFailed")}</Notice>}
      {saved.outcome === "saved" && capped && (
        <Notice tone="muted">{t("savedCapped", { count: SAVE_LIMIT.toLocaleString() })}</Notice>
      )}
      {saved.namesNotice}
      {lookup && (
        <div class="request-actions">
          <Button
            size="small"
            icon="arrowLeft"
            buttonRef={backButton}
            onClick={() => (visit.fromSearch ? backToOriginal() : setQuery(""))}
          >
            {t(visit.fromSearch ? "back" : "allRequests")}
          </Button>
          <span>{t("trace", { id: lookup })}</span>
        </div>
      )}
      {!lookup && !nearby && <Running names={names} devices={currentDevices} />}
      {(recordOff || !shown?.rows.length) && nearbyHeader}
      {!lookup && !nearby && !recordOff && (
        <Kept
          by={[
            visit,
            p,
            accounts.data,
            keys.data,
            summary.data,
            ...Array.from(deviceNames).flat(),
            here,
            span,
            !!shown && shown.rows.length === 0,
          ]}
        >
          {() => (
            <div class="activity-toolbar">
              <div class="activity-filters" data-part="activity-filters">
                <span class="activity-find" data-part="requests-search" data-lookup={trace ? "" : undefined}>
                  <Search
                    label={t("find")}
                    value={search}
                    onInput={setSearch}
                    onKeyDown={(event) => {
                      if (trace && !event.isComposing && event.key === "Enter") {
                        event.preventDefault();
                        findTrace();
                      }
                    }}
                  />
                </span>
                {trace && (
                  <Button size="small" variant="primary" onClick={findTrace}>
                    {t("findTrace")}
                  </Button>
                )}
                <SegmentedControl
                  label={t("which")}
                  value={filters.failed ? "failed" : filters.slow ? "slow" : "all"}
                  choices={[
                    { value: "all", label: t("all") },
                    { value: "failed", label: t("failed") },
                    { value: "slow", label: t("slow") },
                  ]}
                  onChange={(v) => setFilters({ ...filters, failed: v === "failed", slow: v === "slow" })}
                />
                <SegmentedControl
                  label={t("whenPick")}
                  value={hasWindow(filters) ? filters.within : "any"}
                  choices={[
                    { value: "any", label: t("anyTime") },
                    { value: "today", label: t("today") },
                    { value: "7d", label: t("days7") },
                    { value: "30d", label: t("days30") },
                  ]}
                  onChange={(v) =>
                    setFilters({ ...filters, ...NO_WINDOW, within: v === "any" ? undefined : v })
                  }
                />
                {offered.map((s) => (
                  <FilterMenu
                    key={s.filter}
                    only={s.filter}
                    choices={[s]}
                    onPick={(filter, value) => setFilters({ ...filters, [filter]: value })}
                  />
                ))}
                <FilterMenu
                  choices={offered}
                  onPick={(filter, value) => setFilters({ ...filters, [filter]: value })}
                />
                {applied.map((s) => (
                  <FilterChip
                    key={s.filter}
                    kind={s.kind}
                    name={nameOf(s)}
                    mark={markOf(s)}
                    icon={s.icon}
                    onRemove={() => setFilters({ ...filters, [s.filter]: "" })}
                  />
                ))}
                {span && (
                  <FilterChip
                    kind={t("when")}
                    name={span}
                    icon="clock"
                    onRemove={() => setFilters({ ...filters, ...NO_WINDOW })}
                  />
                )}
                {(applied.length > 0 || span) && !(shown && shown.rows.length === 0) && (
                  <Button size="small" variant="ghost" onClick={() => setQuery(withSearch("", search))}>
                    {t("clearFilters")}
                  </Button>
                )}
              </div>
            </div>
          )}
        </Kept>
      )}
      {!lookup && !recordOff && !nearby && (
        <UsageDelay delayed={delayed} nameOf={(id) => deviceNames.get(id) ?? p.id(id)} />
      )}
      {!recordOff && filters.slow && (
        <p class="req-cost-note">{t("slowNote", { seconds: SLOW_MS / 1_000 })}</p>
      )}
      {!lookup && !nearby && !recordOff && !filters.slow && (
        <Kept key={end} by={[visit, accounts.data, here]}>
          {() => (
            <RequestsChart
              searching={searching}
              here={here}
              filters={filters}
              account={accountValue(filters.account, accounts.data?.accounts)}
              hrefOf={(next) => `#/requests?${withSearch(queryOf(next), search)}`}
            />
          )}
        </Kept>
      )}
      {!recordOff && filters.failed && causes.length > 0 && (
        <RequestCauses
          causes={causes}
          linked={linked}
          picked={filters.reason}
          counted={seen?.length ?? 0}
          capped={(seen?.length ?? 0) >= FIND_PAGE}
          now={Date.now()}
          accountName={naming.byId}
          modelName={p.text}
          idOf={idOf}
          onPick={(reason) => setFilters({ ...filters, reason })}
        />
      )}
      {body()}
    </div>
  );
}
