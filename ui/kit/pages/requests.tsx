import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { type ActiveRequest, type ClientKey, type Package, problem, type UsageEvent } from "../api";
import { usePageFrame } from "../appFrame";
import { Button, Empty, Search, SegmentedControl, SkeletonRows } from "../base";
import { Icon } from "../icons";
import {
  keyName,
  ProviderMark,
  providerName,
  ResultMark,
  requestSource,
  StaleNotice,
  StatePane,
  timeTaken,
  tryAgainWord,
  useNaming,
} from "../parts";
import { exactMoney, money, requestCost } from "../parts/cost";
import { usePrivacy } from "../privacy";
import { useSave } from "../save";
import { isInView } from "../scroll";
import type { PageDef } from "../shell";
import { FAILURE_GROUPS, type FailureGroup, failureGroupOf, failureGroupWord, failureWord } from "../states";
import { rich, strings } from "../strings";
import { clockText, daysFrom, formatTime, fullTime, parseTime } from "../time";
import { Notice, PageHead, TableFrame, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import {
  accountValue,
  byDay,
  coreFilters,
  csvName,
  csvOf,
  detourOf,
  FIND_PAGE,
  type Filters,
  filtersOf,
  hasFilters,
  matchesSearch,
  type Picked,
  queryOf,
  readDownTo,
  readNewest,
  SAVE_LIMIT,
  searchOf,
  shortCount,
  traceMode,
  useAddressQuery,
  whyOf,
  withSearch,
} from "./activity";
import { FilterChip, type FilterChoice, FilterMenu, WordChip } from "./activityChips";
import { RecordOff, recordOffReason } from "./activityParts";
import { RequestPane } from "./requestPane";
import {
  caughtUp,
  FOLLOW_POLL_MS,
  finishedEvent,
  matchesFilters,
  trimmed,
  useInView,
  useRunning,
  withNewer,
} from "./requestsLive";
import { RunningRows, SourceMark, slug } from "./requestsRunning";
import { ToolMark } from "./tools";

const t = strings("requests", {
  title: "Requests",
  save: "Save as spreadsheet",
  showOlder: "Show older",
  clearFilters: "Clear filters",
  find: "Search requests",
  clearSearch: "Clear search",
  noFoundTitle: "No matching requests",
  noFound: "No loaded request matches “{search}”.",
  searchLoaded: "Searching the {count} newest requests loaded. Show older to search further.",
  which: "Which requests",
  all: "All",
  failed: "Failed",
  loading: "Reading requests…",
  failedTitle: "Could not read the requests.",
  noRecent: "No recent requests.",
  noRecentText: "Requests from your coding tools show here once a tool uses pluxy.",
  connect: "Connect a tool",
  olderCounted: "pluxy keeps the details of recent requests only. {usage} counts older ones.",
  usage: "Usage",
  noMatch: "No requests match.",
  noMatchText: "No request pluxy keeps fits these filters.",
  end: "That is every request pluxy keeps, back to {when}.",
  endMatching: "That is every matching request pluxy keeps, back to {when}.",
  endToday: "{time} today",
  endUsage: "Usage counts older ones.",
  gone: "That request is no longer kept.",
  lost: {
    one: "pluxy could not save {count} request to disk since it started. They show here until pluxy restarts.",
    other:
      "pluxy could not save {count} requests to disk since it started. They show here until pluxy restarts.",
  },
  logs: "Logs",
  hidden: "Names are hidden on screen only. The saved file has them.",
  savedCapped: "Saved the newest {count} matching requests. pluxy keeps more.",
  saveFailed: "Could not read the requests to save. Try again.",
  list: "Requests",
  colTime: "Time",
  colRequest: "Request",
  accountProvider: "{account} · {provider}",
  colTokens: "Tokens",
  colCost: "Cost",
  colCostNote: "— means pluxy knows no price for that model.",
  colTaken: "Took",
  extension: "Extension",
  noAccount: "No account took it",
  noAccountAt: "{provider}: no account took it",
  noPrice: "No price: pluxy knows no price for this model",
  noValue: "—",
  noTokens: "No tokens reported",
  newer: { one: "{count} new", other: "{count} new" },
  notCharged: "{amount} at API prices, covered by your subscription",
  charged: "{amount}, charged to an API key",
  costNote:
    "Grey costs are covered by your subscriptions: what the request would cost at API prices. You are not billed per request for them.",
  firstToken: "First token after {time}",
  reasons: "Why they failed",
  everyReason: "Every reason",
  auth: "Sign-in or key refused",
  reasonsFrom: "Counted over the last {count} failed requests pluxy keeps.",
  succeeded: "Succeeded",
  failedMark: "Failed",
  dayCount: { one: "{count} request", other: "{count} requests" },
  dayFailed: "{count} failed",
  provider: "Provider",
  account: "Account",
  model: "Model",
  keyKind: "Tool or key",
  device: "Device",
});

const reasonLabel = (group: FailureGroup) => (group === "auth" ? t("auth") : failureGroupWord(group));

export function reasonCounts(events: UsageEvent[]): { group: FailureGroup; count: number }[] {
  const counts = new Map<FailureGroup, number>();
  for (const e of events) {
    const group = e.failed ? failureGroupOf(e.error_code) : undefined;
    if (group) counts.set(group, (counts.get(group) ?? 0) + 1);
  }
  return FAILURE_GROUPS.flatMap((group) => {
    const count = counts.get(group) ?? 0;
    return count > 0 ? [{ group, count }] : [];
  }).sort((a, b) => b.count - a.count);
}

const SHOW = 50;
const PANE_ALONE = 760;
const PANE_MOTION_MS = 160;

export function endWhen(time: string, now: number = Date.now(), locale?: string): string {
  const at = Date.parse(time);
  if (Number.isNaN(at)) return time;
  return daysFrom(at, now) === 0
    ? t("endToday", { time: formatTime(at, "clock", locale) })
    : clockText(at, now, locale);
}

export const isPriced = (e: UsageEvent) => {
  const kind = requestCost(e).kind;
  return kind === "charged" || kind === "subscription";
};

export const stepKey = (key: string): -1 | 1 | undefined =>
  key === "ArrowDown" || key === "j" ? 1 : key === "ArrowUp" || key === "k" ? -1 : undefined;

interface List {
  key: string;
  rows: UsageEvent[];
  more: boolean;
  at: number;
  found?: boolean;
  older?: boolean;
}

function focusFirst(targets: readonly (HTMLElement | null | undefined)[], block: ScrollLogicalPosition) {
  for (const target of targets) {
    if (!target) continue;
    target.focus({ preventScroll: true });
    if (document.activeElement !== target) continue;
    target.scrollIntoView?.({ block });
    return;
  }
}

export function RequestsPage() {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [query, setQuery] = useAddressQuery();
  const filters = filtersOf(query);
  const trace = query.get("trace") ?? "";
  const search = searchOf(query);
  const key = queryOf(filters, trace);
  const accounts = useLoad(api.accounts);
  const keys = useLoad(api.clientKeys);
  const packages = useLoad(api.packages);
  const settings = useLoad(api.coreSettings);
  const summary = useLoad(() => api.usage("since=30d&bucket=24h"));
  const naming = useNaming(accounts.data?.accounts);
  const requestLog = settings.data?.logs.request_log;
  const [list, setList] = useState<List>();
  const [failure, setFailure] = useState<string>();
  const [reading, setReading] = useState(true);
  const [older, setOlder] = useState(false);
  const [off, setOff] = useState(false);
  const [open, setOpen] = useState<number>();
  const [revision, setRevision] = useState(0);
  const [stamp, setStamp] = useState(0);
  const run = useRef(0);
  const arrived = useRef<UsageEvent[] | undefined>(undefined);
  const root = useRef<HTMLDivElement>(null);
  const [listTop, setListTop] = useState<HTMLDivElement | null>(null);
  const grab = useRef(false);
  const leave = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const [leaving, setLeaving] = useState(false);
  const returnTo = useRef<number | undefined>(undefined);
  const saved = useSave();
  const [saving, setSaving] = useState(false);
  const [saveFailed, setSaveFailed] = useState(false);
  const [capped, setCapped] = useState(false);
  const [wasSaved, setWasSaved] = useState(false);

  const coreFilter = () => coreFilters(filters, accounts.data?.accounts);
  const everyFailed = filters.failed ? queryOf({ ...filters, reason: undefined }) : "";
  const [failedSeen, setFailedSeen] = useState<{ key: string; events: UsageEvent[] }>();

  useEffect(() => {
    if (!everyFailed || accounts.phase === "loading") return;
    let live = true;
    const all = coreFilters({ ...filters, reason: undefined }, accounts.data?.accounts);
    void api.usageEventsBefore(all, 0, FIND_PAGE).then((r) => {
      if (live && r.body) setFailedSeen({ key: everyFailed, events: r.body.events });
    });
    return () => {
      live = false;
    };
  }, [everyFailed, revision, accounts.phase]);

  useEffect(() => {
    if (accounts.phase === "loading") return;
    const mine = ++run.current;
    arrived.current = [];
    setReading(true);
    setFailure(undefined);
    const read = (before: number, limit: number) => api.usageEventsBefore(coreFilter(), before, limit);
    void (async () => {
      let rows: UsageEvent[];
      let more: boolean;
      let found: boolean | undefined;
      let enabled: boolean | undefined;
      if (trace) {
        const r = await readDownTo(trace, SHOW, async (before, limit) => {
          const reply = await read(before, limit);
          if (reply.body?.enabled === false) enabled = false;
          return reply;
        });
        if (mine !== run.current) return;
        if ("unauthorized" in r) return unauthorized();
        if ("error" in r) {
          setFailure(r.error);
          setReading(false);
          return;
        }
        ({ rows, more, found } = r);
      } else {
        const r = await read(0, SHOW);
        if (mine !== run.current) return;
        if (r.status === 401) return unauthorized();
        const why = problem(r);
        if (why !== undefined || !r.body) {
          setFailure(why ?? "");
          setReading(false);
          return;
        }
        enabled = r.body.enabled;
        rows = r.body.events;
        more = r.body.more;
      }
      setOff(enabled === false);
      rows = withNewer(rows, arrived.current ?? []);
      arrived.current = undefined;
      setList({ key, rows, more, at: Date.now(), found });
      grab.current = !!found;
      setOpen(found ? rows[rows.length - 1]?.seq : undefined);
      setStamp((n) => n + 1);
      setReading(false);
    })();
    return () => {
      run.current++;
    };
  }, [key, revision, accounts.phase]);

  useEffect(() => () => clearTimeout(leave.current), []);

  const atTop = useInView(listTop);
  const catchUp = async () => {
    if (arrived.current || list?.key !== key) return;
    const mine = run.current;
    const r = await api.usageEventsBefore(coreFilter(), 0, SHOW);
    if (mine !== run.current) return;
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    const { body } = r;
    if (why !== undefined || !body) return setFailure(why ?? "");
    setFailure(undefined);
    setOff(body.enabled === false);
    setList((l) => (l?.key === key ? { ...l, ...caughtUp(l, body), at: Date.now() } : l));
  };
  const following = useCoreEvents(["request.finished"], (signal) => {
    if (signal.kind === "resync") return void catchUp();
    const event = finishedEvent(signal.event);
    if (!event) return;
    if (
      everyFailed &&
      matchesFilters(event, coreFilters({ ...filters, reason: undefined }, accounts.data?.accounts))
    )
      setFailedSeen((s) => (s?.key === everyFailed ? { ...s, events: withNewer(s.events, [event]) } : s));
    if (!matchesFilters(event, coreFilter())) return;
    arrived.current?.push(event);
    const free = isInView(listTop) && open === undefined;
    setList((l) => {
      if (l?.key !== key) return l;
      const next = { ...l, rows: withNewer(l.rows, [event]), at: Date.now() };
      return free && !l.older && !l.found ? trimmed(next) : next;
    });
  });
  usePoll(catchUp, FOLLOW_POLL_MS, !following);
  useCoreEvents(["config.changed"], (signal) => {
    if (signal.kind !== "event") return;
    settings.reload();
    keys.reload();
  });

  useLayoutEffect(() => {
    const seq = returnTo.current;
    if (seq === undefined || open !== undefined) return;
    returnTo.current = undefined;
    const here = root.current;
    focusFirst(
      [
        here?.querySelector<HTMLElement>(`[data-seq="${seq}"] .req-open`),
        here?.querySelector<HTMLElement>(".req-open"),
        document.querySelector<HTMLElement>('[data-part="page-title"]'),
      ],
      "nearest",
    );
  }, [open]);

  useEffect(() => {
    if (!list?.found || !trace) return;
    const here = root.current;
    focusFirst(
      [
        here?.querySelector<HTMLElement>(`[data-trace="${CSS.escape(trace)}"] .req-open`),
        here?.querySelector<HTMLElement>('[data-part="detail"]'),
      ],
      "center",
    );
  }, [stamp]);

  const shown = list && list.key === key ? list : undefined;
  const pick = (seq: number | undefined, take: boolean) => {
    clearTimeout(leave.current);
    setLeaving(false);
    grab.current = take;
    setOpen(seq);
  };
  const closePane = () => {
    const seq = open;
    const done = () => {
      setLeaving(false);
      returnTo.current = seq;
      setOpen(undefined);
    };
    const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? true;
    if (still || listHides()) return done();
    clearTimeout(leave.current);
    setLeaving(true);
    leave.current = setTimeout(done, PANE_MOTION_MS);
  };
  const setFilters = (next: Filters) => setQuery(withSearch(queryOf(next), search));
  const setSearch = (next: string) => setQuery(withSearch(queryOf(filters), next));
  const refresh = () => {
    setRevision((n) => n + 1);
    accounts.reload();
    keys.reload();
    settings.reload();
    summary.reload();
  };

  const showOlder = async () => {
    if (!shown) return;
    const last = shown.rows[shown.rows.length - 1];
    if (!last) return;
    const mine = run.current;
    setOlder(true);
    const r = await api.usageEventsBefore(coreFilter(), last.seq, SHOW);
    if (mine !== run.current) return;
    setOlder(false);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined || !r.body) {
      setFailure(why ?? "");
      return;
    }
    setFailure(undefined);
    const body = r.body;
    setList((l) =>
      l?.key === key && l.rows[l.rows.length - 1]?.seq === last.seq
        ? { ...l, rows: [...l.rows, ...body.events], more: body.more, older: true, at: Date.now() }
        : l,
    );
  };

  const save = async () => {
    setSaving(true);
    setSaveFailed(false);
    setCapped(false);
    setWasSaved(false);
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
    await saved.save(csvName(), csvOf(r.events), "text/csv;charset=utf-8");
    setCapped(r.capped);
    setWasSaved(true);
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
      const label = keyName(k.id, keys.data?.keys, undefined, p.id) ?? k.id;
      return {
        value: k.id,
        label,
        mark: k.label?.trim() && !p.on ? <ToolMark id={slug(label)} name={label} /> : undefined,
      };
    })
    .sort((a, b) => a.label.localeCompare(b.label));
  const deviceOptions = (summary.data?.devices ?? [])
    .map((d) => ({ value: d.name, label: d.label || d.name }))
    .sort((a, b) => a.label.localeCompare(b.label));
  const selects: Omit<FilterChoice<Picked>, "value">[] = [
    { filter: "provider", kind: t("provider"), icon: "layers", options: providers },
    { filter: "account", kind: t("account"), icon: "user", options: accountOptions },
    { filter: "model", kind: t("model"), icon: "cpu", options: models },
    { filter: "key", kind: t("keyKind"), icon: "key", options: keyOptions },
    { filter: "device", kind: t("device"), icon: "computer", options: deviceOptions },
  ];
  const valueFor = (filter: Picked) =>
    filter === "account" ? accountValue(filters.account, accountList) : filters[filter];
  const offered: FilterChoice<Picked>[] = selects
    .filter((s) => s.options.length >= 2 || filters[s.filter] !== "")
    .map((s) => {
      const value = valueFor(s.filter);
      const known = s.options.some((o) => o.value === value);
      const options = value && !known ? [...s.options, { value, label: value }] : s.options;
      return { ...s, options, value };
    });
  const applied = offered.filter((s) => s.value !== "");
  const optionOf = (s: FilterChoice<Picked>) => s.options.find((o) => o.value === s.value);
  const nameOf = (s: FilterChoice<Picked>) =>
    optionOf(s)?.label ?? (s.filter === "provider" ? providerName(s.value) : s.value);
  const markOf = (s: FilterChoice<Picked>) =>
    s.filter === "provider" ? <ProviderMark extension={s.value} size="small" /> : optionOf(s)?.mark;
  const lost = (summary.data?.dropped ?? 0) + (summary.data?.write_errors ?? 0);
  const accountFor = (id: string) => accountList.find((a) => a.id === id || a.public_id === id);
  const idOf = (id: string) => accountFor(id)?.id ?? id;
  const editable = (id: string) => accountFor(id)?.source !== "config";
  const choiceName = (id: string) => {
    const account = accountFor(id);
    const name = naming.byId(id);
    if (!account?.extension || !accountList.some((a) => a.id !== account.id && naming.of(a) === name))
      return name;
    return t("accountProvider", { account: name, provider: providerName(account.extension) });
  };
  const last = shown?.rows[shown.rows.length - 1];
  const oldest = summary.data?.oldest ? Date.parse(summary.data.oldest) : Number.NaN;
  const usageOlder = !!last && !Number.isNaN(oldest) && oldest < Date.parse(last.timestamp);
  const opened = shown?.rows.find((e) => e.seq === open);
  const seen = failedSeen && failedSeen.key === everyFailed ? failedSeen.events : undefined;
  const reasons = seen ? reasonCounts(seen) : [];
  if (filters.reason && !reasons.some((r) => r.group === filters.reason))
    reasons.push({ group: filters.reason, count: 0 });
  const found = (e: UsageEvent) =>
    matchesSearch(
      e,
      search,
      {
        model: p.text(e.model),
        account: e.account ? naming.byId(e.account, e.account_name) : undefined,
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
  const runningNow = useRunning(!recordOff && !trace && !searching && !hasFilters(filters));
  const newest = useRef<{ key: string; top: number; running: ActiveRequest[] } | undefined>(undefined);
  if (atTop || newest.current?.key !== key)
    newest.current = shown && { key, top: shown.rows[0]?.seq ?? 0, running: runningNow };
  const held = atTop ? undefined : newest.current;
  const running = held?.running ?? runningNow;
  const matches = shown ? shown.rows.filter(found) : [];
  const heldTop = held?.top;
  const matching = heldTop === undefined ? matches : matches.filter((e) => e.seq <= heldTop);
  const newer = matches.length - matching.length;
  const subscriptionCosts = matching.some((e) => requestCost(e).kind === "subscription");
  const priced = matching.some(isPriced);

  const step = (by: number, from: "row" | "pane") => {
    const at = matching.findIndex((e) => e.seq === open);
    const here = root.current;
    const buttons = [...(here?.querySelectorAll<HTMLElement>(".req-open") ?? [])];
    const focused =
      document.activeElement instanceof HTMLElement ? buttons.indexOf(document.activeElement) : -1;
    const index = from === "row" && focused >= 0 ? focused : at;
    const next = matching[index + by];
    if (!next) return;
    if (from === "row") {
      const button = here?.querySelector<HTMLElement>(`[data-seq="${next.seq}"] .req-open`);
      button?.focus();
      button?.scrollIntoView?.({ block: "nearest" });
      if (open !== undefined) pick(next.seq, false);
      return;
    }
    pick(next.seq, true);
    here
      ?.querySelector<HTMLElement>(`[data-seq="${next.seq}"] .req-open`)
      ?.scrollIntoView?.({ block: "nearest" });
  };
  const focusPane = () => root.current?.querySelector<HTMLElement>('[data-part="detail"]')?.focus();
  const listHides = () =>
    (root.current?.querySelector<HTMLElement>(".req-split")?.clientWidth ?? Number.POSITIVE_INFINITY) <=
    PANE_ALONE;

  const table = (rows: UsageEvent[]) => (
    <TableFrame>
      <table
        class="requests-table"
        data-part="requests-table"
        aria-label={t("list")}
        data-cost={priced ? "" : undefined}
      >
        <thead>
          <tr class="req-head-row">
            <th scope="col" class="req-col-time">
              {t("colTime")}
            </th>
            <th scope="col" class="req-col-what">
              {t("colRequest")}
            </th>
            <th scope="col" class="num req-taken">
              {t("colTaken")}
            </th>
            <th scope="col" class="num req-tokens">
              {t("colTokens")}
            </th>
            {priced && (
              <th scope="col" class="num req-cost" title={t("colCostNote")}>
                {t("colCost")}
              </th>
            )}
          </tr>
        </thead>
        {running.length > 0 && (
          <RunningRows
            requests={running}
            name={naming.byId}
            keys={keys.data?.keys}
            packages={packages.data?.packages}
            priced={priced}
          />
        )}
        {byDay(rows).flatMap((d) => {
          const failed = d.events.filter((e) => e.failed).length;
          return [
            <tbody class="activity-day" key={`day-${d.day}`}>
              <tr class="activity-day-row">
                <th scope="colgroup" colSpan={priced ? 5 : 4}>
                  <div class="activity-day-line">
                    <h2 class="activity-day-heading">{d.day}</h2>
                    <span class="activity-day-meta">
                      {t("dayCount", { count: d.events.length })}
                      {failed > 0 && (
                        <span class="activity-day-failed">{t("dayFailed", { count: failed })}</span>
                      )}
                    </span>
                  </div>
                </th>
              </tr>
            </tbody>,
            ...d.events.map((e) => (
              <RequestLine
                key={e.seq}
                event={e}
                name={naming.byId}
                keys={keys.data?.keys}
                packages={packages.data?.packages}
                priced={priced}
                open={open === e.seq}
                onToggle={(now) => (now ? pick(e.seq, listHides()) : closePane())}
                onStep={(by) => step(by, "row")}
                onEnter={focusPane}
                onEscape={open === undefined ? undefined : closePane}
              />
            )),
          ];
        })}
      </table>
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
                <span class="req-col-time">{t("colTime")}</span>
                <span class="req-col-what">{t("colRequest")}</span>
                <span class="num req-taken">{t("colTaken")}</span>
                <span class="num req-tokens">{t("colTokens")}</span>
                <span class="num req-cost">{t("colCost")}</span>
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
          details={failure}
          primary={{ label: tryAgainWord(), onClick: refresh }}
        />
      );
    }
    const stale = failure !== undefined && (
      <StaleNotice
        at={shown.at}
        error={failure}
        onRetry={older || shown.rows.length === 0 ? refresh : showOlder}
      />
    );
    if (shown.rows.length === 0 && running.length === 0) {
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
            title={t("noRecent")}
            secondary={counted ? undefined : { label: t("connect"), href: "#/tools" }}
          >
            {counted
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
              question={t("noFoundTitle")}
              sentence={t("noFound", { search: search.trim() })}
              actions={
                <>
                  {shown.more && (
                    <Button size="small" variant="primary" onClick={showOlder} busy={older}>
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
        {!shown.found && trace && <Notice tone="muted">{t("gone")}</Notice>}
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
              <div class="req-card">{table(matching)}</div>
              {searching && shown.more && (
                <p class="req-cost-note">{t("searchLoaded", { count: shown.rows.length })}</p>
              )}
              <div class="activity-end">
                {shown.more ? (
                  <Button size="small" variant="ghost" onClick={showOlder} busy={older}>
                    {t("showOlder")}
                  </Button>
                ) : (
                  last && (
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
                {subscriptionCosts && <p class="req-cost-note req-subscription-note">{t("costNote")}</p>}
              </div>
            </div>
            {opened && (
              <RequestPane
                key={opened.seq}
                event={opened}
                name={naming.byId}
                choiceName={choiceName}
                idOf={idOf}
                editable={editable}
                keys={keys.data?.keys}
                packages={packages.data?.packages}
                trace={traceMode(opened, requestLog)}
                grab={grab.current}
                leaving={leaving}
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
    <div ref={root} class="activity" data-part="activity">
      <PageHead
        title={t("title")}
        actions={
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
        }
      />
      <PageFreshness at={shown?.at} wide={opened !== undefined} />
      {!recordOff && lost > 0 && (
        <Notice tone="warn">
          {t("lost", { count: lost })} <a href="#/settings/logging/log">{t("logs")}</a>
        </Notice>
      )}
      {saved.notice}
      {saveFailed && <Notice tone="danger">{t("saveFailed")}</Notice>}
      {capped && <Notice tone="muted">{t("savedCapped", { count: SAVE_LIMIT.toLocaleString() })}</Notice>}
      {wasSaved && p.on && <Notice tone="muted">{t("hidden")}</Notice>}
      {!recordOff && (
        <div class="activity-toolbar">
          <div class="activity-filters" data-part="activity-filters">
            <span class="activity-find" data-part="requests-search">
              <Search label={t("find")} value={search} onInput={setSearch} />
            </span>
            <SegmentedControl
              label={t("which")}
              value={filters.failed ? "failed" : "all"}
              choices={[
                { value: "all", label: t("all") },
                { value: "failed", label: t("failed") },
              ]}
              onChange={(v) => setFilters({ ...filters, failed: v === "failed" })}
            />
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
            {applied.length > 0 && !(shown && shown.rows.length === 0) && (
              <Button size="small" variant="ghost" onClick={() => setQuery(withSearch("", search))}>
                {t("clearFilters")}
              </Button>
            )}
          </div>
          {filters.failed && reasons.length > 0 && (
            // biome-ignore lint/a11y/useSemanticElements: a row of toggle buttons, not a form field set
            <div class="reason-chips" role="group" aria-label={t("reasons")} data-part="failure-reasons">
              <span class="reason-chips-label" aria-hidden="true">
                {t("reasons")}
              </span>
              <button
                type="button"
                class="reason-chip"
                aria-pressed={!filters.reason}
                onClick={() => setFilters({ ...filters, reason: undefined })}
              >
                {t("everyReason")}
              </button>
              {reasons.map((r) => (
                <button
                  type="button"
                  key={r.group}
                  class="reason-chip"
                  data-reason={r.group}
                  aria-pressed={filters.reason === r.group}
                  onClick={() => setFilters({ ...filters, reason: r.group })}
                >
                  {reasonLabel(r.group)}
                  {r.count > 0 && <span class="reason-count">{r.count.toLocaleString()}</span>}
                </button>
              ))}
              {seen && seen.length >= FIND_PAGE && (
                <span class="reason-chips-note">
                  {t("reasonsFrom", { count: seen.length.toLocaleString() })}
                </span>
              )}
            </div>
          )}
        </div>
      )}
      {body()}
    </div>
  );
}

function PageFreshness(props: { at?: number; wide: boolean }) {
  usePageFrame({ width: props.wide ? "full" : undefined });
  return null;
}

function Nothing(props: { title: string }) {
  return (
    <span class="req-none" title={props.title}>
      {t("noValue")}
    </span>
  );
}

function CostCell(props: { event: UsageEvent }) {
  const cost = requestCost(props.event);
  switch (cost.kind) {
    case "charged":
      return <span title={t("charged", { amount: exactMoney(cost.usd) })}>{money(cost.usd)}</span>;
    case "subscription":
      return (
        <span
          class="req-cost-sub"
          data-cost="subscription"
          title={t("notCharged", { amount: exactMoney(cost.usd) })}
        >
          {money(cost.usd)}
        </span>
      );
    case "unpriced":
      return <Nothing title={t("noPrice")} />;
    case "none":
      return <Nothing title={t("noTokens")} />;
    default: {
      const _exhaustive: never = cost;
      return _exhaustive;
    }
  }
}

function RequestLine(props: {
  event: UsageEvent;
  name: (account: string, stored?: string) => string;
  keys?: ClientKey[];
  packages?: Package[];
  priced: boolean;
  open: boolean;
  onToggle: (open: boolean) => void;
  onStep: (by: -1 | 1) => void;
  onEnter: () => void;
  onEscape?: () => void;
}) {
  const p = usePrivacy();
  const e = props.event;
  const account = e.account ? props.name(e.account, e.account_name) : undefined;
  const model = p.text(e.model);
  const source = requestSource({ event: e, keys: props.keys, packages: props.packages, mask: p.id });
  const detour = detourOf(e);
  const note = whyOf(e, props.name).note;
  const when = parseTime(e.timestamp);
  const full = when ? fullTime(when) : e.timestamp;
  const clock = when ? formatTime(when, "clockSeconds") : e.timestamp;
  const total = e.tokens?.total_tokens;
  const took = timeTaken(e.latency_ms);
  return (
    <tbody class="activity-request" data-trace={e.id} data-seq={e.seq}>
      <tr
        class="req-row"
        data-part="request-row"
        data-failed={e.failed ? "" : undefined}
        data-open={props.open ? "" : undefined}
        onClick={(ev) => {
          if (ev.target instanceof Element && ev.target.closest("a, button")) return;
          ev.currentTarget.querySelector<HTMLElement>(".req-open")?.focus({ preventScroll: true });
          props.onToggle(!props.open);
        }}
      >
        <td class="req-time-cell">
          <button
            type="button"
            class="req-open"
            aria-expanded={props.open}
            onClick={() => props.onToggle(!props.open)}
            onKeyDown={(ev) => {
              if (ev.ctrlKey || ev.metaKey || ev.altKey) return;
              const by = stepKey(ev.key);
              if (by !== undefined) {
                ev.preventDefault();
                props.onStep(by);
              } else if (ev.key === "Enter" && props.open) {
                ev.preventDefault();
                props.onEnter();
              } else if (ev.key === "Escape" && props.onEscape) {
                ev.preventDefault();
                props.onEscape();
              }
            }}
          >
            <span class="req-status">
              {e.failed ? (
                <ResultMark failed label={t("failedMark")} size={14} />
              ) : (
                <span class="req-dot" role="img" aria-label={t("succeeded")} />
              )}
            </span>
            <time class="req-time" dateTime={e.timestamp} title={full}>
              {clock}
            </time>
          </button>
        </td>
        <td class="req-what">
          <span class="req-from">
            {source && (
              <>
                <SourceMark event={e} keys={props.keys} name={source.name} kind={source.kind} />
                <span class="req-source" data-part="request-source" title={source.name}>
                  {source.name}
                </span>
                {source.kind === "package" && <WordChip>{t("extension")}</WordChip>}
                <span class="req-arrow" aria-hidden="true">
                  <Icon name="chevron" size={12} />
                </span>
              </>
            )}
          </span>
          <span class="req-model" title={model}>
            {model}
          </span>
          <span class="req-line req-sub">
            {account ? (
              <>
                <ProviderMark extension={e.provider} size="small" />
                <span class="req-account-name" title={account}>
                  {account}
                </span>
                {detour && <WordChip title={note}>{detour}</WordChip>}
              </>
            ) : e.provider ? (
              <>
                <ProviderMark extension={e.provider} size="small" />
                <span class="req-account-none">
                  {t("noAccountAt", { provider: providerName(e.provider) })}
                </span>
              </>
            ) : (
              <span class="req-account-none">{t("noAccount")}</span>
            )}
            {e.failed && (
              <span class="req-reason" data-result="failed">
                {failureWord(e)}
              </span>
            )}
          </span>
        </td>
        <td
          class="num req-taken"
          title={e.ttft_ms !== undefined ? t("firstToken", { time: timeTaken(e.ttft_ms) }) : undefined}
        >
          {took}
        </td>
        <td class="num req-tokens">
          {total === undefined ? <Nothing title={t("noTokens")} /> : shortCount(total)}
        </td>
        {props.priced && (
          <td class="num req-cost">
            <CostCell event={e} />
          </td>
        )}
      </tr>
    </tbody>
  );
}

export const requestsPage = (): PageDef => ({
  id: "requests",
  title: t("title"),
  label: t("title"),
  render: () => <RequestsPage />,
});
