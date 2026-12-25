import { useCallback, useEffect, useId, useRef, useState } from "preact/hooks";
import { type ClientKey, problem, type UsageGroup, type UsageSummary } from "../api";
import { usePageFrame } from "../appFrame";
import { Button, Empty, LinkButton, SegmentedControl, Skeleton } from "../base";
import { Slot } from "../extensions/slot";
import { Icon } from "../icons";
import { keyName, Phases, ProviderMark, providerColour, providerName, timeTaken, useNaming } from "../parts";
import { exactMoney, money } from "../parts/cost";
import { usePrivacy } from "../privacy";
import { useNewestRead, usePageRefresh, useRefreshSource } from "../refresh";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { daysFrom, formatTime } from "../time";
import { type Loaded, PageHead, TableFrame, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import {
  type Bar,
  dayFrom,
  daySpan,
  dayValue,
  figuresOf,
  hotspotOf,
  hourBars,
  localDays,
  NO_FILTERS,
  PICKED,
  type Picked,
  queryOf,
  type Range,
  rangeDays,
  shortCount,
  succeededPercent,
  usageSince,
  useAddressQuery,
} from "./activity";
import { FilterChip } from "./activityChips";
import { RecordOff } from "./activityParts";
import { groupNames } from "./computers";
import { ToolMark } from "./tools";
import { type Metric, UsageChart } from "./usageChart";
import { UsageHistory } from "./usageHistory";
import { UsagePrices } from "./usagePrices";

const t = strings("usage", {
  fromExtensions: "From extensions",
  title: "Usage",
  range: "Range",
  refresh: "Refresh",
  h24: "24 hours",
  d7: "7 days",
  d30: "30 days",
  loading: "Adding up requests…",
  failed: "Could not add up the requests.",
  inLast: "in the last {range}",
  day: "Day",
  today: "Today",
  yesterday: "Yesterday",
  onToday: "today",
  onYesterday: "yesterday",
  onDay: "on {day}",
  none: "No requests {when}.",
  noneText: "Send a request through pluxy to see token counts and costs here.",
  connect: "Connect a tool",
  by: "By",
  provider: "Provider",
  model: "Model",
  account: "Account",
  key: "Tool",
  device: "Device",
  thisPluxy: "This pluxy",
  noKey: "Extensions",
  keyElsewhere: "A key not on this pluxy ({id})",
  keyUnread: "Key {id}",
  noAccount: "No account took them",
  requests: "Requests",
  paid: "Paid",
  covered: "Covered by subscriptions",
  noPrice: "No price",
  failedCol: "Failed",
  tokens: "Tokens",
  time: "Avg time",
  showAll: "Show all {count}",
  showTop: "Show the top 10",
  seeThem: "See them",
  seeThese: "See these requests",
  share: "Share",
  chartShows: "What the chart shows",
  tileRequests: "Requests",
  tileThrough: "Went through",
  tileTokens: "Tokens",
  tileFailed: "{count} failed",
  tileNoneFailed: "None failed",
  tileOf: "{ok} of {total}",
  tileCached: "{tokens} from cache",
  tileSpent: "Paid",
  tileOnKeys: "on API keys",
  tileSubscription: "{amount} covered by subscriptions",
  tileNoPrice: "No model prices",
  first: "Avg time to first word",
  costNote:
    "Covered amounts show what subscription requests would cost at API rates. Those requests have no extra charge.",
  unpriced: {
    one: "1 request excluded from costs",
    other: "{count} requests excluded from costs",
  },
  noRates: "Missing model prices",
  notCharged: "{amount} at API prices, covered by your subscriptions",
  breakdown: "Breakdown",
});

const TOP = 10;

type By = "providers" | "models" | "accounts" | "keys" | "devices";
const filterBy: Record<By, Picked> = {
  keys: "key",
  accounts: "account",
  models: "model",
  providers: "provider",
  devices: "device",
};

export function breakdowns(devices: readonly UsageGroup[]): { value: By; label: string }[] {
  const bys: { value: By; label: string }[] = [
    { value: "keys", label: t("key") },
    { value: "accounts", label: t("account") },
    { value: "models", label: t("model") },
    { value: "providers", label: t("provider") },
  ];
  return devices.length > 0 ? [...bys, { value: "devices", label: t("device") }] : bys;
}

const restWord = (by: By) =>
  by === "keys" ? t("noKey") : by === "devices" ? t("thisPluxy") : t("noAccount");

const sharePercent = (part: number, total: number) => {
  const percent = (part / Math.max(1, total)) * 100;
  return percent > 0 && percent < 0.5 ? "<1%" : `${Math.round(percent)}%`;
};

const rangeWord = (range: Range) => (range === "24h" ? t("h24") : range === "7d" ? t("d7") : t("d30"));

function dayWords(day: Date): { name: string; when: string } {
  const ago = daysFrom(day, Date.now());
  if (ago === 0) return { name: t("today"), when: t("onToday") };
  if (ago === -1) return { name: t("yesterday"), when: t("onYesterday") };
  const name = formatTime(day, "day");
  return { name, when: t("onDay", { day: name }) };
}

const kindWord = (filter: Picked) =>
  filter === "provider"
    ? t("provider")
    : filter === "model"
      ? t("model")
      : filter === "account"
        ? t("account")
        : filter === "device"
          ? t("device")
          : t("key");

export const USAGE_AFTER_MS = 10_000;

function useSummary(query: string): Loaded<UsageSummary> & { updated?: number } {
  const { api, unauthorized } = useKit();
  const [state, setState] = useState<{
    query: string;
    phase: "ready" | "failed";
    data?: UsageSummary;
    updated?: number;
    error?: string;
  }>();
  const [loading, setLoading] = useState(true);
  const queryRef = useRef(query);
  queryRef.current = query;
  const newest = useNewestRead();
  const read = async (isNewest: () => boolean): Promise<boolean> => {
    const asked = queryRef.current;
    setLoading(true);
    const r = await api.usage(asked);
    if (!isNewest()) return false;
    setLoading(false);
    if (r.status === 401) {
      unauthorized();
      return false;
    }
    const error = problem(r);
    setState((s) =>
      error === undefined
        ? { query: asked, phase: "ready", data: r.body, updated: Date.now() }
        : { query: asked, phase: "failed", data: s?.query === asked ? s.data : undefined, error },
    );
    return error === undefined;
  };
  const load = useCallback(async (): Promise<boolean> => {
    const ok = await newest.start(read);
    answered(ok);
    return ok;
  }, [api, unauthorized, newest]);
  const answered = useRefreshSource("usage", load);
  useEffect(() => {
    void load();
    return newest.drop;
  }, [query]);
  usePoll(load, 60_000);
  const due = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(due.current), []);
  useCoreEvents(["request.finished"], (signal) => {
    if (signal.kind !== "event" || due.current !== undefined || document.visibilityState !== "visible")
      return;
    due.current = setTimeout(() => {
      due.current = undefined;
      void load();
    }, USAGE_AFTER_MS);
  });
  const mine = state && state.query === query ? state : undefined;
  const reload = useCallback(() => void load(), [load]);
  const what = "usage";
  if (!mine) return { phase: "loading", what, loading: true, reload };
  if (mine.phase === "failed")
    return { phase: "failed", what, data: mine.data, error: mine.error ?? "", loading, reload };
  return { phase: "ready", what, data: mine.data, updated: mine.updated, loading, reload };
}

function UsageTiles(props: {
  bars: Bar[];
  oldest?: Date;
  u: UsageSummary;
  metric: Metric;
  onMetric: (m: Metric) => void;
}) {
  const { u } = props;
  const name = useId();
  const tokens = u.tokens?.total_tokens ?? 0;
  const cached = u.tokens?.cached_tokens ?? 0;
  const subscription = u.subscription_cost_usd ?? 0;
  const tile = (metric: Metric, label: string, value: string, sub: string | undefined) => (
    <label class="usage-tile" data-metric={metric}>
      <input
        type="radio"
        name={name}
        value={metric}
        checked={props.metric === metric}
        onChange={() => props.onMetric(metric)}
      />
      <span class="usage-tile-label">
        {label}
        {props.metric === metric && <Icon name="checkCircle" size={14} />}
      </span>
      <span class="usage-value-line">
        <span class="usage-tile-value">{value}</span>
      </span>
      <span
        class="usage-tile-sub"
        data-covered={metric === "spend" && subscription > 0 ? "" : undefined}
        data-failed={metric === "requests" && u.failure_count > 0 ? "" : undefined}
      >
        {sub ?? "\u00a0"}
      </span>
    </label>
  );
  return (
    <fieldset class="usage-tiles" data-part="usage-tiles">
      <legend class="sr-only">{t("chartShows")}</legend>
      {tile(
        "requests",
        t("tileRequests"),
        u.total_requests.toLocaleString(),
        u.failure_count > 0
          ? t("tileFailed", { count: u.failure_count.toLocaleString() })
          : t("tileNoneFailed"),
      )}
      {tile(
        "through",
        t("tileThrough"),
        succeededPercent(u.success_count, Math.max(1, u.total_requests)),
        t("tileOf", { ok: u.success_count.toLocaleString(), total: u.total_requests.toLocaleString() }),
      )}
      {tile(
        "tokens",
        t("tileTokens"),
        tokens > 0 ? shortCount(tokens) : "—",
        cached > 0 ? t("tileCached", { tokens: shortCount(cached) }) : undefined,
      )}
      {unpricedOnly(u)
        ? tile("spend", t("tileSpent"), "—", t("tileNoPrice"))
        : tile(
            "spend",
            t("tileSpent"),
            money(u.cost_usd ?? 0),
            subscription > 0 ? t("tileSubscription", { amount: money(subscription) }) : t("tileOnKeys"),
          )}
    </fieldset>
  );
}

const unpricedOnly = (g: Pick<UsageGroup, "cost_usd" | "subscription_cost_usd" | "unpriced_requests">) =>
  (g.cost_usd ?? 0) === 0 && (g.subscription_cost_usd ?? 0) === 0 && (g.unpriced_requests ?? 0) > 0;

export function remainderOf(u: UsageSummary, groups: readonly UsageGroup[]): UsageGroup | undefined {
  const sum = (pick: (g: UsageGroup) => number | undefined) => groups.reduce((n, g) => n + (pick(g) ?? 0), 0);
  const requests = u.total_requests - sum((g) => g.total_requests);
  if (requests <= 0) return undefined;
  const failed = Math.max(0, u.failure_count - sum((g) => g.failure_count));
  const tokens = Math.max(0, (u.tokens?.total_tokens ?? 0) - sum((g) => g.tokens?.total_tokens));
  const cents = (v: number) => Math.max(0, Math.round(v * 1e9) / 1e9);
  return {
    name: "",
    total_requests: requests,
    success_count: requests - failed,
    failure_count: failed,
    success_rate: (requests - failed) / requests,
    tokens: {
      input_tokens: 0,
      output_tokens: 0,
      reasoning_tokens: 0,
      cached_tokens: 0,
      cache_creation_tokens: 0,
      total_tokens: tokens,
    },
    cost_usd: cents((u.cost_usd ?? 0) - sum((g) => g.cost_usd)),
    subscription_cost_usd: cents((u.subscription_cost_usd ?? 0) - sum((g) => g.subscription_cost_usd)),
    unpriced_requests: Math.max(0, (u.unpriced_requests ?? 0) - sum((g) => g.unpriced_requests)),
  };
}

function PaidCell(props: { group: UsageGroup }) {
  const paid = props.group.cost_usd ?? 0;
  if (paid > 0) return <span title={exactMoney(paid)}>{money(paid)}</span>;
  return unpricedOnly(props.group) ? <span class="usage-cost-sub">{t("noPrice")}</span> : <>—</>;
}

function CoveredCell(props: { group: UsageGroup }) {
  const covered = props.group.subscription_cost_usd ?? 0;
  if (covered === 0) return <>—</>;
  return (
    <span class="usage-cost-sub" title={t("notCharged", { amount: exactMoney(covered) })}>
      {money(covered)}
    </span>
  );
}

function UsageFacts({ u }: { u: UsageSummary }) {
  const missing = u.unpriced_requests ?? 0;
  if (!u.average_latency_ms && !u.average_ttft_ms && !missing) return null;
  return (
    <div class="usage-facts">
      {!!u.average_latency_ms && (
        <span>
          <Icon name="clock" size={14} />
          {t("time")} <strong>{timeTaken(u.average_latency_ms)}</strong>
        </span>
      )}
      {!!u.average_ttft_ms && (
        <span>
          <Icon name="zap" size={14} />
          {t("first")} <strong>{timeTaken(u.average_ttft_ms)}</strong>
        </span>
      )}
      {missing > 0 && (
        <span data-part="usage-unpriced">
          <Icon name="info" size={14} />
          {t("noRates")} · {t("unpriced", { count: missing })}
        </span>
      )}
    </div>
  );
}

function GroupMark({ by, group, name }: { by: By; group: UsageGroup; name: string }) {
  if (!group.name)
    return <Icon name={by === "keys" ? "extensions" : by === "devices" ? "computer" : "user"} />;
  if (by === "keys") return <ToolMark id={name.toLowerCase().replaceAll(" ", "-")} name={name} />;
  if (by === "providers" || group.provider)
    return <ProviderMark extension={by === "providers" ? group.name : group.provider} />;
  return <Icon name={by === "models" ? "cpu" : by === "devices" ? "computer" : "user"} />;
}

export const usageKeyName = (id: string, keys?: ClientKey[], label?: string): string =>
  keyName(id, keys, label) ?? t(keys ? "keyElsewhere" : "keyUnread", { id: id.slice(0, 6) });

function EmptyDeviceFilter(props: { id: string; onRemove: () => void }) {
  const { api } = useKit();
  const p = usePrivacy();
  const linked = useLoad("devices", api.devices);
  const device = linked.data?.devices.find((d) => d.id === props.id);
  return (
    <FilterChip
      part="usage-chip"
      kind={t("device")}
      name={p.id(device?.name) || props.id}
      onRemove={props.onRemove}
    />
  );
}

function Breakdown(props: {
  u: UsageSummary;
  by: By;
  all: boolean;
  nameOf: (filter: Picked, name: string, label?: string) => string;
  filterTo: (filter: Picked, name: string) => void;
  onBy: (value: By) => void;
  onToggleAll: () => void;
}) {
  const { u, by, all, nameOf, filterTo, onBy, onToggleAll } = props;
  const devices = u.devices ?? [];
  const filter = filterBy[by];
  const groups = [...(u[by] ?? [])]
    .filter((g) => g.total_requests > 0)
    .sort((a, b) => b.total_requests - a.total_requests);
  const rest = by !== "models" ? remainderOf(u, groups) : undefined;
  const rows = [
    ...(all ? groups : groups.slice(0, TOP)),
    ...(rest && (all || groups.length <= TOP) ? [rest] : []),
  ];
  const total = Math.max(1, u.total_requests);

  return (
    <section class="usage-by" aria-label={t("breakdown")}>
      <div class="usage-by-head">
        <h2>{t("breakdown")}</h2>
        <SegmentedControl label={t("by")} value={by} choices={breakdowns(devices)} onChange={onBy} />
      </div>
      <div class="usage-breakdown">
        <TableFrame>
          <table class="table" data-part="usage-breakdown">
            <thead>
              <tr>
                <th scope="col">{kindWord(filter)}</th>
                <th scope="col" class="num">
                  {t("requests")}
                </th>
                <th scope="col" class="usage-bar-col">
                  {t("share")}
                </th>
                <th scope="col" class="num">
                  {t("failedCol")}
                </th>
                <th scope="col" class="num">
                  {t("tokens")}
                </th>
                <th scope="col" class="num">
                  {t("paid")}
                </th>
                <th scope="col" class="num usage-covered-col" title={t("costNote")}>
                  {t("covered")}
                </th>
                <th scope="col" class="num usage-time-col">
                  {t("time")}
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((g) => {
                const name = g.name ? nameOf(filter, g.name, g.label) : restWord(by);
                const identity = (
                  <>
                    <GroupMark by={by} group={g} name={name} />
                    <span>{name}</span>
                  </>
                );
                const provider = by === "providers" ? g.name : g.provider;
                return (
                  <tr
                    key={g.name}
                    data-rest={g.name === "" ? "" : undefined}
                    style={provider ? { "--usage-provider": providerColour(provider) } : undefined}
                  >
                    <th scope="row">
                      {g.name === "" ? (
                        <span class="usage-name usage-rest">{identity}</span>
                      ) : (
                        <button
                          type="button"
                          class="usage-name"
                          title={name}
                          onClick={() => filterTo(filter, g.name)}
                        >
                          {identity}
                          <Icon name="chevron" size={14} />
                        </button>
                      )}
                    </th>
                    <td class="num usage-count" data-label={t("requests")}>
                      {g.total_requests.toLocaleString()}
                    </td>
                    <td class="usage-bar-col">
                      <span class="usage-share">
                        <span class="usage-bar" aria-hidden="true">
                          {g.success_count > 0 && (
                            <i
                              data-outcome="success"
                              style={{ width: `${(g.success_count / total) * 100}%` }}
                            />
                          )}
                          {g.failure_count > 0 && (
                            <i
                              data-outcome="failure"
                              style={{ width: `${(g.failure_count / total) * 100}%` }}
                            />
                          )}
                        </span>
                        <span class="usage-percent">{sharePercent(g.total_requests, total)}</span>
                      </span>
                    </td>
                    <td
                      class="num"
                      data-label={t("failedCol")}
                      data-failed={g.failure_count > 0 ? "" : undefined}
                    >
                      {g.failure_count.toLocaleString()}
                    </td>
                    <td class="num" data-label={t("tokens")} title={g.tokens?.total_tokens.toLocaleString()}>
                      {g.tokens?.total_tokens ? shortCount(g.tokens.total_tokens) : "—"}
                    </td>
                    <td class="num" data-label={t("paid")}>
                      <PaidCell group={g} />
                    </td>
                    <td class="num usage-covered-col" data-label={t("covered")}>
                      <CoveredCell group={g} />
                    </td>
                    <td class="num usage-time-col" data-label={t("time")}>
                      {g.average_latency_ms ? timeTaken(g.average_latency_ms) : "—"}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableFrame>
      </div>
      {groups.length > TOP && (
        <Button variant="ghost" onClick={onToggleAll}>
          {all ? t("showTop") : t("showAll", { count: groups.length })}
        </Button>
      )}
    </section>
  );
}

export function UsagePage() {
  const { api } = useKit();
  usePageRefresh();
  const [address, setAddress] = useAddressQuery("usage");
  const [range, setRange] = useState<Range>("7d");
  const [chosenBy, setBy] = useState<By>();
  const [all, setAll] = useState(false);
  const [metric, setMetric] = useState<Metric>("requests");
  const accounts = useLoad("accounts", api.accounts);
  const keys = useLoad("keys", api.clientKeys);
  const naming = useNaming(accounts.data?.accounts);
  const picked = PICKED.find((k) => address.get(k));
  const value = picked ? (address.get(picked) ?? "") : "";
  const filterQuery = picked ? `&${picked}=${encodeURIComponent(value)}` : "";
  const day = dayFrom(address.get("day"));
  const span = day ? daySpan(day) : { since: usageSince(range) };
  const summary = useSummary(`${new URLSearchParams(span)}&bucket=1h${filterQuery}`);
  const words = day ? dayWords(day) : undefined;
  const when = words?.when ?? t("inLast", { range: rangeWord(range) });
  const dayChip = useRef<HTMLSpanElement>(null);
  const shownDay = day?.getTime();
  const dayBefore = useRef(shownDay);
  useEffect(() => {
    if (shownDay !== undefined && shownDay !== dayBefore.current)
      dayChip.current?.querySelector("button")?.focus({ preventScroll: true });
    dayBefore.current = shownDay;
  }, [shownDay]);
  const historyShown = useRef(false);
  if (summary.phase !== "loading") historyShown.current = true;
  const u = summary.data;
  const devices = u?.devices ?? [];
  const deviceNames = groupNames(devices, usePrivacy());
  const by =
    breakdowns(devices).find((b) => b.value === chosenBy)?.value ?? (picked === "key" ? "accounts" : "keys");

  const nameOf = (filter: Picked, name: string, label?: string) =>
    filter === "provider"
      ? providerName(name)
      : filter === "account"
        ? naming.byId(name, label)
        : filter === "key"
          ? usageKeyName(name, keys.data?.keys, label)
          : filter === "device"
            ? (deviceNames.get(name) ?? name)
            : name;
  const refresh = () => {
    summary.reload();
    accounts.reload();
    keys.reload();
  };
  const addressOf = (filter: string, shown = day) =>
    [filter, shown && `day=${dayValue(shown)}`].filter(Boolean).join("&");
  const picking = picked ? queryOf({ ...NO_FILTERS, [picked]: value }) : "";
  const filterTo = (filter: Picked, name: string) => {
    setAddress(addressOf(queryOf({ ...NO_FILTERS, [filter]: name })));
    setBy(undefined);
  };
  const clearFilter = () => setAddress(addressOf(""));

  const hourly = day !== undefined || range === "24h";
  const bars: Bar[] = u ? (hourly ? hourBars(u.series) : localDays(u.series, rangeDays(range))) : [];
  const figures = u?.enabled ? figuresOf(u, timeTaken) : "";
  const oldest = u?.oldest ? new Date(u.oldest) : undefined;
  const hotspot = u ? hotspotOf(u) : undefined;

  const recordingOff = u && !u.enabled;
  usePageFrame({
    view: !recordingOff && (
      <div class="usage-range">
        <SegmentedControl<Range>
          label={t("range")}
          value={day ? undefined : range}
          choices={[
            { value: "24h", label: t("h24") },
            { value: "7d", label: t("d7") },
            { value: "30d", label: t("d30") },
          ]}
          onChange={(next) => {
            setRange(next);
            setAddress(picking);
          }}
        />
      </div>
    ),
  });
  const head = <PageHead title={t("title")} />;
  if (recordingOff) {
    return (
      <div class="activity usage" data-part="activity">
        {head}
        <RecordOff />
      </div>
    );
  }
  return (
    <div class="activity usage" data-part="activity">
      {head}
      {(picked || words) && (
        <div class="usage-filter">
          {words && (
            <span ref={dayChip}>
              <FilterChip
                part="usage-chip"
                kind={t("day")}
                name={words.name}
                onRemove={() => setAddress(picking)}
              />
            </span>
          )}
          {picked && (
            <>
              {picked === "device" && u && devices.length === 0 ? (
                <EmptyDeviceFilter id={value} onRemove={clearFilter} />
              ) : (
                <FilterChip
                  part="usage-chip"
                  kind={kindWord(picked)}
                  name={nameOf(picked, value)}
                  onRemove={clearFilter}
                />
              )}
              {!day && (
                <LinkButton size="small" variant="ghost" icon="arrowUpRight" href={`#/requests?${picking}`}>
                  {t("seeThese")}
                </LinkButton>
              )}
            </>
          )}
        </div>
      )}
      <p class="usage-figures sr-only" aria-live="polite">
        {figures}
      </p>
      {summary.phase === "loading" ? (
        <div class="usage-loading" role="status" aria-label={t("loading")}>
          <Skeleton height="110px" shape="card" />
          <Skeleton height="260px" shape="card" />
        </div>
      ) : (
        <Phases
          load={summary}
          loading={t("loading")}
          failed={{ title: t("failed") }}
          isEmpty={(d) => d.total_requests === 0}
          empty={
            <Empty
              icon="usage"
              question={t("none", { when })}
              sentence={t("noneText")}
              actions={
                <LinkButton icon="plug" href="#/tools" size="small">
                  {t("connect")}
                </LinkButton>
              }
            />
          }
        >
          {(data) => (
            <>
              <section class="usage-panel" data-part="usage-panel">
                <UsageTiles bars={bars} oldest={oldest} u={data} metric={metric} onMetric={setMetric} />
                <UsageChart
                  key={shownDay ?? "range"}
                  bars={bars}
                  unit={hourly ? "hour" : "day"}
                  when={when}
                  dayHref={hourly ? undefined : (to) => `#/usage?${addressOf(picking, to)}`}
                  metric={metric}
                  noPrice={unpricedOnly(data)}
                />
                <UsageFacts u={data} />
              </section>
              <Slot slot="usage.chart" title={t("fromExtensions")} />
              {hotspot && picked !== "model" && (
                <div class="usage-hotspot">
                  <Icon name="alertCircle" size={16} />
                  <p>{hotspot.text}</p>
                  {!day && (
                    <LinkButton
                      size="small"
                      variant="ghost"
                      icon="arrowUpRight"
                      href={`#/requests?${queryOf({ ...NO_FILTERS, failed: true, model: hotspot.model })}`}
                    >
                      {t("seeThem")}
                    </LinkButton>
                  )}
                </div>
              )}
              <Breakdown
                u={data}
                by={by}
                all={all}
                nameOf={nameOf}
                filterTo={filterTo}
                onBy={(v) => {
                  setBy(v);
                  setAll(false);
                }}
                onToggleAll={() => setAll(!all)}
              />
            </>
          )}
        </Phases>
      )}
      {historyShown.current && (
        <UsagePrices
          unpriced={(u?.models ?? []).filter((g) => (g.unpriced_requests ?? 0) > 0).map((g) => g.name)}
          onSaved={refresh}
        />
      )}
      {historyShown.current && <UsageHistory onImported={refresh} />}
    </div>
  );
}

export const usageTabPage = (): PageDef => ({
  id: "usage",
  title: t("title"),
  label: t("title"),
  render: () => <UsagePage />,
});
