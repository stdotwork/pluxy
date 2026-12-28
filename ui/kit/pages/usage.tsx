import { useLayoutEffect, useRef } from "preact/hooks";
import type { Account, Device, UsageSummary } from "../api";
import { Button, Empty, LinkButton, SegmentedControl, Skeleton } from "../base";
import { OTHER_COLOUR, type Series, StackedBars } from "../charts";
import { Slot } from "../extensions/slot";
import { Icon } from "../icons";
import { Phases, timeTaken, useNaming } from "../parts";
import { usePrivacy } from "../privacy";
import { usePageRefresh, useSaidInHeader } from "../refresh";
import { strings } from "../strings";
import { dateText, daysFrom, formatTime } from "../time";
import { type Loaded, PageHead, useKit, useLoad, usePoll } from "../ui";
import {
  dayFrom,
  dayValue,
  figuresOf,
  hotspotOf,
  PICKED,
  type Picked,
  requestsHref,
  useAddressQuery,
} from "./activity";
import { FilterChip } from "./activityChips";
import { RecordOff } from "./activityParts";
import { shownNames } from "./computers";
import { CostDriver } from "./costDriver";
import { Spending } from "./spending";
import { pageTitle } from "./titles";
import { PaidAccounts, UsageBreakdown } from "./usageBreakdown";
import { UsageMovers, UsagePaid, UsageWeek } from "./usageCards";
import { ComputerFilter, delayedComputers, UsageDelay, useLocalComputer } from "./usageComputers";
import { UsageHistory } from "./usageHistory";
import {
  axisFigure,
  changeWord,
  exactFigure,
  figure,
  KIND_ORDER,
  KindMark,
  kindName,
  measureName,
  type NameOf,
  namesOf,
  restName,
  useSeriesColours,
} from "./usageNames";
import { UsagePace } from "./usagePace";
import { UsagePrices } from "./usagePrices";
import { type UsageRead, useUsage } from "./usageRead";
import {
  addressOf,
  amountOf,
  chartOf,
  columnFilters,
  comparable,
  computerByKey,
  groupsOf,
  hourName,
  MEASURES,
  type Measure,
  RANGES,
  readKey,
  shiftedStarts,
  spanFilters,
  type UsageRange,
  type UsageView,
  viewOf,
  withPick,
} from "./usageView";

const t = strings("usage", {
  fromExtensions: "From extensions",
  range: "Range",
  day: "Day",
  "7d": "7 days",
  "30d": "30 days",
  "90d": "90 days",
  loading: "Adding up requests…",
  failed: "Could not add up the requests.",
  today: "Today",
  yesterday: "Yesterday",
  dayBefore: "The day before",
  nextDay: "The day after",
  onDay: "on {day}",
  inLast: "in the last {range}",
  before7d: "the week before",
  before30d: "5 weeks earlier",
  before90d: "13 weeks earlier",
  beforeDay: "the day before",
  none: "No requests {when}.",
  notReported: "No requests reported {when}.",
  unknown: "Could not check computer connections. Refresh to try again.",
  checkLocal: "Check Usage on the computer that handled the request.",
  noneText: "Send a request through pluxy to see token counts and costs here.",
  noneMatch: "No request {when} fits these filters.",
  noneMatchText: "Clear the filters, or look at a longer time.",
  connect: "Connect a tool",
  clear: "Clear filters",
  measures: "What the page counts",
  by: "Break down by",
  chart: "{measure} by {by}, {when}",
  chartTitle: "{measure} by {by}",
  hour: "Hour",
  starts: "Daily totals start at {time} local time. Earlier requests count toward the previous day.",
  edges:
    "Days start at local midnight. Older cores and hourly totals can include requests from the previous or next day.",
  startsChange: "Daily totals start at {first} or {second} local time as the clocks change.",
  time: "Avg time",
  first: "Avg time to first word",
  seeThese: "See these requests",
  seeThem: "See them",
  share: "{percent}% of requests",
  noneFailed: "Every request went through",
  against: "Against {before}",
  cached: "{percent}% read from cache",
  noPrice: "No known price",
  perUseHelp: "Estimated charges for API accounts and paid extra usage.",
  inPlanHelp: "What your subscriptions covered, estimated at API prices. You do not pay this.",
  noRecord: "No full record from {before} to compare with",
  unpriced: {
    one: "1 request without a known price",
    other: "{shown} requests without a known price",
  },
});

const lower = (word: string) => word.charAt(0).toLowerCase() + word.slice(1);

function dayName(day: Date, now = Date.now()): string {
  const ago = daysFrom(day, now);
  if (ago === 0) return t("today");
  return ago === -1 ? t("yesterday") : formatTime(day, "day");
}

const shownDay = (view: UsageView) =>
  dayFrom(view.day ?? null) ?? dayFrom(dayValue(new Date())) ?? new Date();

const whenOf = (view: UsageView): string => {
  if (view.range !== "day") return t("inLast", { range: t(view.range) });
  const day = shownDay(view);
  return daysFrom(day, Date.now()) >= -1 ? lower(dayName(day)) : t("onDay", { day: dayName(day) });
};

const beforeOf = (range: UsageRange): string =>
  range === "day"
    ? t("beforeDay")
    : t(range === "7d" ? "before7d" : range === "30d" ? "before30d" : "before90d");

function noteOf(read: UsageRead, measure: Measure, compared: boolean): string {
  const u = read.now;
  const value = amountOf(u, measure);
  if (measure === "failed") {
    if (value === 0) return t("noneFailed");
    const percent = (value / Math.max(1, u.total_requests)) * 100;
    return t("share", { percent: percent < 10 ? percent.toFixed(1) : Math.round(percent) });
  }
  const unpriced = u.unpriced_requests ?? 0;
  const inPlan = u.unpriced_subscription_requests ?? 0;
  if (value === 0 && (measure === "perUse" ? unpriced - inPlan : measure === "inPlan" ? inPlan : 0) > 0)
    return t("noPrice");
  if (!compared || !read.before) return "";
  return changeWord(value, amountOf(read.before, measure));
}

function UsageTiles(props: {
  read: UsageRead;
  measure: Measure;
  compared: boolean;
  onMeasure: (measure: Measure) => void;
}) {
  const { read, measure, compared } = props;
  return (
    <fieldset class="usage-tiles" data-part="usage-tiles">
      <legend class="sr-only">{t("measures")}</legend>
      {MEASURES.map((m) => {
        const value = amountOf(read.now, m);
        return (
          <label
            key={m}
            class="usage-tile"
            data-metric={m}
            title={m === "perUse" ? t("perUseHelp") : m === "inPlan" ? t("inPlanHelp") : undefined}
          >
            <input
              type="radio"
              name="usage-measure"
              value={m}
              checked={measure === m}
              onChange={() => props.onMeasure(m)}
            />
            <span class="usage-tile-label">{measureName(m)}</span>
            <span class="usage-tile-value" title={exactFigure(value, m)}>
              {figure(value, m)}
            </span>
            <span class="usage-tile-sub" data-failed={m === "failed" && value > 0 ? "" : undefined}>
              {noteOf(read, m, compared)}
            </span>
          </label>
        );
      })}
    </fieldset>
  );
}

function showPrices() {
  const prices = document.querySelector<HTMLDetailsElement>('[data-part="usage-prices"] > details');
  if (!prices) return;
  prices.open = true;
  prices.scrollIntoView({ block: "start" });
  prices.querySelector("summary")?.focus({ preventScroll: true });
}

function UsageFacts({ u, missing: before }: { u: UsageSummary; missing?: string }) {
  const missing = u.unpriced_requests ?? 0;
  if (!u.average_latency_ms && !u.average_ttft_ms && !missing && !before) return null;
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
      {before && (
        <span>
          <Icon name="history" size={14} />
          {t("noRecord", { before })}
        </span>
      )}
      {missing > 0 && (
        <span data-part="usage-unpriced">
          <Icon name="info" size={14} />
          <button type="button" onClick={showPrices}>
            {t("unpriced", { count: missing, shown: missing.toLocaleString() })}
          </button>
        </span>
      )}
    </div>
  );
}

const OTHERS = "";

function UsageBody(props: {
  linked: boolean;
  here?: string;
  accounts?: Account[];
  read: UsageRead;
  view: UsageView;
  nameOf: NameOf;
  onView: (view: UsageView) => void;
  onPick: (by: Picked, id: string) => void;
}) {
  const { read, view, nameOf, onPick } = props;
  const { span } = read;
  const { by, range } = read.view;
  const { measure } = view;
  const u = read.now;
  const compared = comparable(u, read.before, span);
  const chart = chartOf(u, compared ? read.before : undefined, span, measure);
  const named = chart.series.map((s) => ({ ...s, name: nameOf(by, s.id, s.label) }));
  const colourOf = useSeriesColours(
    by,
    chart.series.map((s) => ({ id: s.id, name: nameOf.unmasked(by, s.id, s.label) })),
  );
  const restId = by === "device" && !chart.rest?.folded ? (props.here ?? OTHERS) : OTHERS;
  const series: Series[] = [
    ...named.map((s) => ({ id: s.id, name: s.name, colour: colourOf(s.id) })),
    ...(chart.rest ? [{ id: restId, name: restName(by, chart.rest.folded), colour: OTHER_COLOUR }] : []),
  ];
  const now = Date.now();
  const hrefOf = (column: number, id?: string) =>
    requestsHref({ ...columnFilters({ ...read.view, measure }, span, column), ...(id && { [by]: id }) });
  const columns = span.starts.map((at, i) => {
    const values = [
      ...chart.series.map((s) => s.values[i] ?? 0),
      ...(chart.rest ? [chart.rest.values[i] ?? 0] : []),
    ];
    const ahead = at.getTime() > now;
    const word =
      span.unit === "hour" ? hourName(at) : daysFrom(at, now) === 0 ? t("today") : formatTime(at, "day");
    const tick =
      span.unit === "hour"
        ? formatTime(at, at.getMinutes() ? "clock" : "hour")
        : daysFrom(at, now) === 0
          ? t("today")
          : range === "7d"
            ? formatTime(at, "weekday")
            : dateText(at, now);
    return {
      key: String(at.getTime()),
      name: word,
      tick,
      values,
      before: compared && !ahead ? (chart.before[i] ?? 0) : undefined,
      href: values.some((v) => v > 0) ? hrefOf(i) : undefined,
    };
  });
  const words = { measure: measureName(measure), by: lower(kindName(by)) };
  const beforeName = beforeOf(range);
  const devices = props.linked || groupsOf(u, "device").length > 0 || by === "device";
  const hotspot = measure === "failed" || measure === "requests" ? hotspotOf(u) : undefined;
  const same = { ...read, view: { ...read.view, measure } };
  return (
    <>
      <section class="usage-panel" data-part="usage-panel">
        <UsageTiles
          read={read}
          measure={measure}
          compared={compared}
          onMeasure={(next) => props.onView({ ...view, measure: next })}
        />
        {measure === "perUse" && read.key === readKey(view) && (
          <PaidAccounts key={read.key} read={same} nameOf={nameOf} />
        )}
        {read.view.day && measure === "perUse" && <CostDriver read={same} compared={compared} />}
        <div class="usage-main">
          <div class="usage-by-head">
            <h2>{t("chartTitle", words)}</h2>
            <SegmentedControl
              label={t("by")}
              value={view.by}
              choices={KIND_ORDER.filter((x) => x !== "device" || devices).map((value) => ({
                value,
                label: kindName(value),
              }))}
              onChange={(next) => props.onView({ ...view, by: next })}
            />
          </div>
          <StackedBars
            label={t("chart", { ...words, when: whenOf(read.view) })}
            step={span.unit === "hour" ? t("hour") : t("day")}
            series={series}
            columns={columns}
            format={(value) => figure(value, measure)}
            axis={(value) => axisFigure(value, measure)}
            whole={measure !== "perUse" && measure !== "inPlan"}
            height={260}
            beforeName={beforeName.charAt(0).toUpperCase() + beforeName.slice(1)}
            onPick={(id) => onPick(by, id)}
            canPick={(id) => id !== OTHERS && read.view.picks[by] !== id}
            partHref={(column, id) => hrefOf(column, id)}
          />
        </div>
        <UsageFacts u={u} missing={compared ? undefined : beforeName} />
      </section>
      {!read.view.day && <UsagePace accounts={props.accounts} groups={u.accounts} nameOf={nameOf} />}
      <UsageBreakdown
        here={props.here}
        key={by}
        read={same}
        measure={measure}
        compared={compared}
        nameOf={nameOf}
        colourOf={colourOf}
        onPick={onPick}
      />
      <Slot slot="usage.chart" title={t("fromExtensions")} />
      {hotspot && !read.view.picks.model && (
        <div class="usage-hotspot">
          <Icon name="alertCircle" size={16} />
          <p>{hotspot.text}</p>
          <LinkButton
            size="small"
            variant="ghost"
            icon="arrowUpRight"
            href={requestsHref({ ...spanFilters(read.view, span), failed: true, model: hotspot.model })}
          >
            {t("seeThem")}
          </LinkButton>
        </div>
      )}
      <div class="usage-pair" data-alone={compared ? undefined : ""}>
        {compared && <UsageMovers read={same} beforeName={beforeName} nameOf={nameOf} onPick={onPick} />}
        <UsagePaid read={same} nameOf={nameOf} />
      </div>
      {u.clock && <UsageWeek read={same} />}
    </>
  );
}

function DayStepper(props: { view: UsageView; onView: (view: UsageView) => void }) {
  const day = shownDay(props.view);
  const to = (by: number) => {
    const next = new Date(day.getFullYear(), day.getMonth(), day.getDate() + by);
    const today = dayValue(next) === dayValue(new Date());
    props.onView({ ...props.view, day: today ? undefined : dayValue(next) });
  };
  return (
    <fieldset class="usage-stepper" data-part="usage-day">
      <legend class="sr-only">{t("day")}</legend>
      <Button size="small" variant="ghost" icon="chevronLeft" label={t("dayBefore")} onClick={() => to(-1)} />
      <span class="usage-day-name" aria-live="polite">
        {dayName(day)}
      </span>
      <Button
        size="small"
        variant="ghost"
        icon="chevron"
        label={t("nextDay")}
        disabled={props.view.day === undefined}
        onClick={() => to(1)}
      />
    </fieldset>
  );
}

function UsageFilters(props: {
  view: UsageView;
  read?: UsageRead;
  devices: readonly Device[];
  here?: string;
  showingDelay: boolean;
  nameOf: NameOf;
  onView: (view: UsageView) => void;
}) {
  const { view, nameOf, onView, read } = props;
  const picked = PICKED.filter((by) => view.picks[by]);
  const [first, second] = read
    ? shiftedStarts(read.span, comparable(read.now, read.before, read.span)).map((at) =>
        formatTime(at, "clock"),
      )
    : [];
  const box = useRef<HTMLDivElement>(null);
  const count = useRef(picked.length);
  useLayoutEffect(() => {
    if (picked.length > count.current) {
      box.current?.scrollIntoView({ block: "nearest" });
      box.current?.querySelector<HTMLElement>(".filter-chip:last-of-type")?.focus({ preventScroll: true });
    }
    count.current = picked.length;
  }, [picked.length]);
  return (
    <div class="usage-filter" ref={box}>
      <SegmentedControl<UsageRange>
        label={t("range")}
        value={view.range}
        choices={RANGES.map((value) => ({ value, label: t(value) }))}
        onChange={(range) => onView({ ...view, range, day: undefined })}
      />
      {view.range === "day" && <DayStepper view={view} onView={onView} />}
      {first && (
        <span class="usage-quiet">
          {view.range === "day"
            ? t("edges")
            : second
              ? t("startsChange", { first, second })
              : t("starts", { time: first })}
        </span>
      )}
      {picked.map((by) => {
        const id = view.picks[by] ?? "";
        const group = props.read && groupsOf(props.read.now, by).find((g) => g.name === id);
        const name = nameOf(by, id, group?.label);
        return (
          <FilterChip
            key={by}
            part="usage-chip"
            kind={kindName(by)}
            name={name}
            mark={
              <KindMark
                by={by}
                id={id}
                name={nameOf.unmasked(by, id, group?.label)}
                provider={group?.provider}
              />
            }
            onRemove={() => onView(withPick(view, by))}
          />
        );
      })}
      {!(view.picks.device && props.showingDelay) && (
        <ComputerFilter
          here={props.here}
          devices={props.devices}
          selected={view.picks.device}
          nameOf={nameOf}
          onPick={(id) => onView(withPick(view, "device", id))}
        />
      )}
      {picked.length > 0 && props.read && (
        <LinkButton
          size="small"
          variant="ghost"
          icon="arrowUpRight"
          href={requestsHref(spanFilters(view, props.read.span))}
        >
          {t("seeThese")}
        </LinkButton>
      )}
    </div>
  );
}

export function UsagePage() {
  const { api } = useKit();
  usePageRefresh();
  const [address, setAddress] = useAddressQuery("usage");
  const view = viewOf(address);
  const accounts = useLoad("accounts", api.accounts);
  usePoll(accounts.reload, 60_000);
  const keys = useLoad("keys", api.clientKeys);
  const devices = useLoad("devices", api.devices);
  const usage = useUsage(view, devices.reload);
  const devicesInHeader = useSaidInHeader(["devices"]);
  const here = useLocalComputer(
    !!devices.data?.devices.length || !!view.picks.device || view.by === "device",
  );
  const naming = useNaming(accounts.data?.accounts);
  const p = usePrivacy();
  const computers = new Map(devices.data?.devices.map((d) => [d.id, d.name]));
  for (const g of usage.read?.now.devices ?? [])
    if (g.label && !computers.has(g.name)) computers.set(g.name, g.label);
  const computerNames = shownNames(
    [...computers].map(([id, name]) => ({ id, name })),
    p,
  );
  const keyComputers = usage.read && computerByKey(usage.read.now);
  const nameOf = namesOf({
    keys: keys.data?.keys,
    account: naming.byId,
    mask: p.id,
    device: (id, stored) =>
      id === here ? restName("device") : (computerNames.get(id) ?? p.id(stored || id)),
    computerOf: (key) => computerNames.get(keyComputers?.get(key) ?? ""),
  });
  const { read } = usage;
  const shown = useRef(false);
  if (read || usage.failed) shown.current = true;
  const onView = (next: UsageView) => setAddress(addressOf(next));
  const onPick = (by: Picked, id: string) => onView(withPick(view, by, id));
  const refresh = () => {
    usage.reload();
    accounts.reload();
    keys.reload();
  };
  const recordingOff = read && !read.now.enabled;
  const isShown = read?.key === readKey(view);
  const failed = usage.failed;
  const load: Loaded<UsageRead> = failed
    ? {
        phase: "failed",
        what: "usage",
        data: isShown ? read : undefined,
        error: failed.error,
        loading: usage.loading,
        reload: usage.reload,
      }
    : read
      ? { phase: "ready", what: "usage", data: read, loading: usage.loading, reload: usage.reload }
      : { phase: "loading", what: "usage", loading: true, reload: usage.reload };
  const head = <PageHead title={pageTitle("usage")} />;
  const spending = <Spending accounts={accounts.data?.accounts} keys={keys.data?.keys} nameOf={nameOf} />;
  if (recordingOff)
    return (
      <div class="activity usage" data-part="activity">
        {head}
        <RecordOff />
        {spending}
      </div>
    );
  const picked = Object.values(view.picks).some(Boolean);
  const when = whenOf(view);
  const linked = devices.phase === "ready" ? (devices.data?.devices ?? []) : [];
  const current = read && isShown && !failed;
  const delayed = current ? delayedComputers(linked, read) : [];
  const unknown =
    current &&
    devices.phase === "failed" &&
    !devicesInHeader &&
    (devices.data?.devices.length || read.now.devices?.length || view.picks.device);
  return (
    <div class="activity usage" data-part="activity">
      {head}
      <UsageFilters
        here={here}
        view={view}
        read={read}
        devices={linked}
        showingDelay={delayed.length > 0}
        nameOf={nameOf}
        onView={onView}
      />
      <p class="usage-figures sr-only" aria-live="polite">
        {read?.now.enabled ? figuresOf(read.now, timeTaken) : ""}
      </p>
      {load.phase === "loading" ? (
        <div class="usage-loading" role="status" aria-label={t("loading")}>
          <Skeleton height="420px" shape="card" />
          <Skeleton height="260px" shape="card" />
        </div>
      ) : (
        <div class="usage-body" data-old={read && !isShown && !failed ? "" : undefined}>
          {unknown ? (
            <p class="usage-soft" role="status">
              {t("unknown")}
            </p>
          ) : (
            <UsageDelay delayed={delayed} nameOf={nameOf} />
          )}
          <Phases
            load={load}
            loading={t("loading")}
            failed={{ title: t("failed") }}
            isEmpty={(d) => d.now.total_requests === 0}
            empty={
              <Empty
                icon="usage"
                question={t(delayed.length ? "notReported" : picked ? "noneMatch" : "none", { when })}
                sentence={t(delayed.length ? "checkLocal" : picked ? "noneMatchText" : "noneText")}
                actions={
                  delayed.length && !picked ? undefined : picked ? (
                    <Button size="small" onClick={() => onView({ ...view, picks: {} })}>
                      {t("clear")}
                    </Button>
                  ) : (
                    <LinkButton icon="plug" href="#/tools" size="small">
                      {t("connect")}
                    </LinkButton>
                  )
                }
              />
            }
          >
            {(data) => (
              <UsageBody
                here={here}
                linked={linked.length > 0}
                accounts={accounts.data?.accounts}
                read={data}
                view={view}
                nameOf={nameOf}
                onView={onView}
                onPick={onPick}
              />
            )}
          </Phases>
        </div>
      )}
      {shown.current && spending}
      {shown.current && (
        <UsagePrices
          unpriced={(read?.now.models ?? []).filter((g) => (g.unpriced_requests ?? 0) > 0).map((g) => g.name)}
          onSaved={refresh}
        />
      )}
      {shown.current && <UsageHistory onImported={refresh} />}
    </div>
  );
}
