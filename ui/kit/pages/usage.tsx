import { useCallback, useEffect, useId, useRef, useState } from "preact/hooks";
import { type ClientKey, problem, type UsageGroup, type UsageSummary } from "../api";
import { Slot } from "../extensions/slot";
import { keyName, Phases, providerName, StatePane, timeTaken, useNaming } from "../parts";
import { exactMoney, money } from "../parts/cost";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { formatTime } from "../time";
import { Button, Choices, type Loaded, PageHead, TableFrame, useKit, useLoad, usePoll } from "../ui";
import {
  type Bar,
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
  rangeStart,
  shortCount,
  succeededPercent,
  usageSince,
  useAddressQuery,
} from "./activity";
import { FilterChip } from "./activityChips";
import { RecordOff } from "./activityParts";
import { type Metric, UsageChart } from "./usageChart";
import { UsageHistory } from "./usageHistory";
import { UsagePrices } from "./usagePrices";

const t = strings("usage", {
  fromExtensions: "From extensions",
  title: "Usage",
  refresh: "Refresh",
  range: "Range",
  h24: "24 hours",
  d7: "7 days",
  d30: "30 days",
  loading: "Adding up requests…",
  failed: "Could not add up the requests.",
  none: "No requests in the last {range}.",
  starts: "pluxy's record starts {when}.",
  noneText: "Usage adds up what your coding tools send through pluxy: requests, tokens and what they cost.",
  connect: "Connect a tool",
  by: "By",
  provider: "Provider",
  model: "Model",
  account: "Account",
  key: "Tool",
  device: "Device",
  thisPluxy: "This pluxy",
  noKey: "Not from a tool (extensions)",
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
  tileSubscription: "+ {amount} covered by your subscriptions",
  tileNoPrice: "pluxy knows no price for these models",
  speed: "Requests took {time} on average; the first words came after {first}.",
  speedOnly: "Requests took {time} on average.",
  costNote:
    "Covered by subscriptions: what those requests would cost at API prices. Your subscriptions cover them, so you are not billed per request.",
  unpriced: {
    one: "1 request used a model pluxy has no price for. It is not in the costs.",
    other: "{count} requests used models pluxy has no price for. They are not in the costs.",
  },
  notCharged: "{amount} at API prices, covered by your subscriptions",
  breakdown: "Breakdown",
});

const TOP = 10;

type By = "providers" | "models" | "accounts" | "keys" | "devices";
const BYS: { value: By; filter: Picked }[] = [
  { value: "keys", filter: "key" },
  { value: "accounts", filter: "account" },
  { value: "models", filter: "model" },
  { value: "providers", filter: "provider" },
  { value: "devices", filter: "device" },
];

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

function useSummary(query: string): Loaded<UsageSummary> {
  const { api, unauthorized } = useKit();
  const [state, setState] = useState<{
    query: string;
    phase: "ready" | "failed";
    data?: UsageSummary;
    error?: string;
  }>();
  const [loading, setLoading] = useState(true);
  const run = useRef(0);
  const queryRef = useRef(query);
  queryRef.current = query;
  const load = useCallback(async () => {
    const mine = ++run.current;
    const asked = queryRef.current;
    setLoading(true);
    const r = await api.usage(asked);
    if (mine !== run.current) return;
    setLoading(false);
    if (r.status === 401) return unauthorized();
    const error = problem(r);
    setState((s) =>
      error === undefined
        ? { query: asked, phase: "ready", data: r.body }
        : { query: asked, phase: "failed", data: s?.query === asked ? s.data : undefined, error },
    );
  }, [api, unauthorized]);
  useEffect(() => {
    void load();
    return () => {
      run.current++;
    };
  }, [query]);
  usePoll(load, 60_000);
  const mine = state && state.query === query ? state : undefined;
  const reload = useCallback(() => void load(), [load]);
  if (!mine) return { phase: "loading", loading: true, reload };
  if (mine.phase === "failed")
    return { phase: "failed", data: mine.data, error: mine.error ?? "", loading, reload };
  return { phase: "ready", data: mine.data, loading, reload };
}

function UsageTiles(props: { u: UsageSummary; metric: Metric; onMetric: (m: Metric) => void }) {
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
      <span class="usage-tile-label">{label}</span>
      <span class="usage-tile-value">{value}</span>
      <span class="usage-tile-sub">{sub ?? "\u00a0"}</span>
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

export function speedText(
  u: Pick<UsageSummary, "average_latency_ms" | "average_ttft_ms">,
): string | undefined {
  if (!u.average_latency_ms) return undefined;
  const time = timeTaken(u.average_latency_ms);
  return u.average_ttft_ms
    ? t("speed", { time, first: timeTaken(u.average_ttft_ms) })
    : t("speedOnly", { time });
}

export const usageKeyName = (id: string, keys?: ClientKey[], label?: string): string =>
  keyName(id, keys, label) ?? t(keys ? "keyElsewhere" : "keyUnread", { id: id.slice(0, 6) });

function EmptyDeviceFilter(props: { id: string; onRemove: () => void }) {
  const { api } = useKit();
  const linked = useLoad(api.devices);
  const device = linked.data?.devices.find((d) => d.id === props.id);
  return (
    <FilterChip
      part="usage-chip"
      kind={t("device")}
      name={device?.name || props.id}
      onRemove={props.onRemove}
    />
  );
}

export function UsagePage() {
  const { api } = useKit();
  const [address, setAddress] = useAddressQuery();
  const [range, setRange] = useState<Range>("7d");
  const [chosenBy, setBy] = useState<By>("keys");
  const [all, setAll] = useState(false);
  const [metric, setMetric] = useState<Metric>("requests");
  const accounts = useLoad(api.accounts);
  const keys = useLoad(api.clientKeys);
  const naming = useNaming(accounts.data?.accounts);
  const picked = PICKED.find((k) => address.get(k));
  const value = picked ? (address.get(picked) ?? "") : "";
  const filterQuery = picked ? `&${picked}=${encodeURIComponent(value)}` : "";
  const summary = useSummary(`since=${encodeURIComponent(usageSince(range))}&bucket=1h${filterQuery}`);
  const historyShown = useRef(false);
  if (summary.phase !== "loading") historyShown.current = true;
  const u = summary.data;
  const devices = u?.devices ?? [];
  const by = breakdowns(devices).some((b) => b.value === chosenBy) ? chosenBy : "keys";

  const nameOf = (filter: Picked, name: string, label?: string) =>
    filter === "provider"
      ? providerName(name)
      : filter === "account"
        ? naming.byId(name, label)
        : filter === "key"
          ? usageKeyName(name, keys.data?.keys, label)
          : filter === "device"
            ? label || devices.find((d) => d.name === name)?.label || name
            : name;
  const refresh = () => {
    summary.reload();
    accounts.reload();
    keys.reload();
  };
  const filterTo = (filter: Picked, name: string) => setAddress(queryOf({ ...NO_FILTERS, [filter]: name }));

  const bars: Bar[] = u ? (range === "24h" ? hourBars(u.series) : localDays(u.series, rangeDays(range))) : [];
  const figures = u?.enabled ? figuresOf(u, timeTaken) : "";
  const oldest = u?.oldest ? new Date(u.oldest) : undefined;
  const starts = rangeStart(range);
  const record =
    oldest && !Number.isNaN(oldest.getTime()) && oldest.getTime() > starts.getTime()
      ? formatTime(oldest, "longDay")
      : undefined;
  const hotspot = u ? hotspotOf(u) : undefined;

  const group = BYS.find((b) => b.value === by) ?? (BYS[0] as (typeof BYS)[number]);
  const groups = u
    ? [...(u[by] ?? [])]
        .filter((g) => g.total_requests > 0)
        .sort((a, b) => b.total_requests - a.total_requests)
    : [];
  const rest = u && by !== "models" ? remainderOf(u, groups) : undefined;
  const rows = [
    ...(all ? groups : groups.slice(0, TOP)),
    ...(rest && (all || groups.length <= TOP) ? [rest] : []),
  ];
  const total = Math.max(1, u?.total_requests ?? 0);

  if (u && !u.enabled) {
    return (
      <div class="activity" data-part="activity">
        <PageHead
          title={t("title")}
          actions={
            <Button onClick={refresh} disabled={summary.loading}>
              {t("refresh")}
            </Button>
          }
        />
        <RecordOff />
      </div>
    );
  }
  return (
    <div class="activity" data-part="activity">
      <PageHead
        title={t("title")}
        actions={
          <Button onClick={refresh} disabled={summary.loading}>
            {t("refresh")}
          </Button>
        }
      />
      <div class="usage-top">
        <div class="usage-filter">
          {picked && (
            <>
              {picked === "device" && u && devices.length === 0 ? (
                <EmptyDeviceFilter id={value} onRemove={() => setAddress("")} />
              ) : (
                <FilterChip
                  part="usage-chip"
                  kind={kindWord(picked)}
                  name={nameOf(picked, value)}
                  onRemove={() => setAddress("")}
                />
              )}
              <a href={`#/requests?${queryOf({ ...NO_FILTERS, [picked]: value })}`}>{t("seeThese")}</a>
            </>
          )}
          {record && <p class="usage-note">{t("starts", { when: record })}</p>}
        </div>
        <div class="usage-range">
          <Choices
            label={t("range")}
            value={range}
            choices={[
              { value: "24h", label: t("h24") },
              { value: "7d", label: t("d7") },
              { value: "30d", label: t("d30") },
            ]}
            onChange={(v) => setRange(v)}
          />
        </div>
      </div>
      <p class="usage-figures sr-only" aria-live="polite">
        {figures}
      </p>
      <Phases
        load={summary}
        loading={t("loading")}
        failed={{ title: t("failed") }}
        isEmpty={(d) => d.total_requests === 0}
        empty={
          <StatePane
            kind="empty"
            title={t("none", { range: rangeWord(range) })}
            secondary={{ label: t("connect"), href: "#/tools" }}
          >
            {t("noneText")}
          </StatePane>
        }
      >
        {() => (
          <>
            <section class="usage-panel" data-part="usage-panel">
              {u && <UsageTiles u={u} metric={metric} onMetric={setMetric} />}
              <UsageChart
                bars={bars}
                unit={range === "24h" ? "hour" : "day"}
                range={rangeWord(range)}
                metric={metric}
                noPrice={!!u && unpricedOnly(u)}
              />
            </section>
            {u && (speedText(u) || (u.unpriced_requests ?? 0) > 0) && (
              <div class="usage-facts">
                {speedText(u) && <p class="usage-unpriced">{speedText(u)}</p>}
                {(u.unpriced_requests ?? 0) > 0 && (
                  <p class="usage-unpriced" data-part="usage-unpriced">
                    {t("unpriced", { count: u.unpriced_requests ?? 0 })}
                  </p>
                )}
              </div>
            )}
            <Slot slot="usage.chart" title={t("fromExtensions")} />
            {hotspot && picked !== "model" && (
              <p class="usage-hotspot">
                {hotspot.text}{" "}
                <a href={`#/requests?${queryOf({ ...NO_FILTERS, failed: true, model: hotspot.model })}`}>
                  {t("seeThem")}
                </a>
              </p>
            )}
            <section class="usage-by" aria-label={t("breakdown")}>
              <div class="usage-by-head">
                <Choices
                  label={t("by")}
                  value={by}
                  choices={breakdowns(devices)}
                  onChange={(v) => {
                    setBy(v);
                    setAll(false);
                  }}
                />
              </div>
              {rows.some((g) => (g.subscription_cost_usd ?? 0) > 0) && (
                <p class="usage-unpriced">{t("costNote")}</p>
              )}
              <div class="usage-breakdown">
                <TableFrame>
                  <table class="table" data-part="usage-breakdown">
                    <thead>
                      <tr>
                        <th scope="col">{kindWord(group.filter)}</th>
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
                        <th scope="col" class="num usage-covered-col">
                          {t("covered")}
                        </th>
                        <th scope="col" class="num usage-time-col">
                          {t("time")}
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {rows.map((g) => (
                        <tr key={g.name} data-rest={g.name === "" ? "" : undefined}>
                          <th scope="row">
                            {g.name === "" ? (
                              <span class="usage-name usage-rest">{restWord(by)}</span>
                            ) : (
                              <button
                                type="button"
                                class="usage-name"
                                title={nameOf(group.filter, g.name, g.label)}
                                onClick={() => filterTo(group.filter, g.name)}
                              >
                                {nameOf(group.filter, g.name, g.label)}
                              </button>
                            )}
                          </th>
                          <td class="num">{g.total_requests.toLocaleString()}</td>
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
                          <td class="num" data-failed={g.failure_count > 0 ? "" : undefined}>
                            {g.failure_count.toLocaleString()}
                          </td>
                          <td class="num">
                            {g.tokens?.total_tokens ? shortCount(g.tokens.total_tokens) : "—"}
                          </td>
                          <td class="num">
                            <PaidCell group={g} />
                          </td>
                          <td class="num usage-covered-col">
                            <CoveredCell group={g} />
                          </td>
                          <td class="num usage-time-col">
                            {g.average_latency_ms ? timeTaken(g.average_latency_ms) : "—"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableFrame>
              </div>
              {groups.length > TOP && (
                <Button variant="ghost" onClick={() => setAll(!all)}>
                  {all ? t("showTop") : t("showAll", { count: groups.length })}
                </Button>
              )}
            </section>
          </>
        )}
      </Phases>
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
