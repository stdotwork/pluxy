import { useState } from "preact/hooks";
import { Button } from "../base";
import { type HeatAxis, Heatmap } from "../charts";
import { strings } from "../strings";
import { formatTime, hourRange } from "../time";
import {
  bucketHourName,
  bucketMinute,
  type Picked,
  requestsHref,
  type WeekHour,
  weekOffsets,
} from "./activity";
import { missingPricesLabel, priceLabel, UsageCost, unpricedNote } from "./usageCost";
import { changeWord, figure, KindMark, kindName, measureName, type NameOf } from "./usageNames";
import type { UsageRead } from "./usageRead";
import {
  type Measure,
  moversOf,
  paidBy,
  pricesIncomplete,
  spanFilters,
  unpricedCount,
  WEEKDAYS,
  weekOf,
  yesterdayCosts,
} from "./usageView";

const t = strings("usage.cards", {
  changed: "What changed most",
  changedFrom: "{measure}, against {before}",
  incomplete: "Groups with missing prices are excluded from this comparison.",
  noChange: "Nothing moved against {before}.",
  only: "Show only {name}",
  fromTo: "{before} to {now}",
  more: "+{amount}",
  less: "−{amount}",
  paid: "Paid and included",
  yesterday: "Yesterday’s costs",
  perUse: "Paid per use",
  inPlan: "Covered by plans",
  perUseAbout: "Estimated charges for API accounts and paid extra usage.",
  inPlanAbout: "What your subscriptions covered, at API prices. You do not pay this.",
  noCost: "No costs recorded in this period.",
  showAll: "Show all {count} accounts",
  fewer: "Show fewer",
  week: "When you work",
  weekAbout: "{measure} by hour of the week",
  weekDay: "Day",
  approximate: "About {hours}",
  shiftedHours:
    "Cells open one hour starting {time} minutes past the hour. Counts can differ for unsaved requests or missing details.",
  mixedHours:
    "The clocks changed during this period. Select a cell for the exact local hour in Requests. Counts may differ.",
  bucketHours:
    "The clocks changed during this period. Select a cell to see the requests counted in it. Counts can differ for unsaved requests or missing details.",
  weekHour: "Hour",
});

const PAID_SHOWN = 5;

const signed = (value: number, measure: Measure) =>
  t(value > 0 ? "more" : "less", { amount: figure(Math.abs(value), measure).replace("≈ ", "") });

export function UsageMovers(props: {
  read: UsageRead;
  beforeName: string;
  nameOf: NameOf;
  onPick: (by: Picked, id: string) => void;
}) {
  const { read, nameOf, beforeName } = props;
  const { measure, picks } = read.view;
  const movers = read.before ? moversOf(read.now, read.before, measure, picks) : [];
  const incomplete = pricesIncomplete(read.now, read.before, measure);
  const most = Math.max(1e-9, ...movers.map((m) => Math.abs(m.now - m.before)));
  return (
    <section class="usage-card" data-part="usage-movers" aria-labelledby="usage-movers-title">
      <header>
        <h2 id="usage-movers-title">{t("changed")}</h2>
        {movers.length > 0 && (
          <p>{t("changedFrom", { measure: measureName(measure), before: beforeName })}</p>
        )}
      </header>
      {incomplete && <p class="usage-quiet">{t("incomplete")}</p>}
      {!incomplete && !movers.length && <p class="usage-quiet">{t("noChange", { before: beforeName })}</p>}
      {movers.length > 0 && (
        <ul class="usage-movers">
          {movers.map((m) => {
            const name = nameOf(m.by, m.id, m.label);
            const change = m.now - m.before;
            return (
              <li key={`${m.by} ${m.id}`}>
                <button type="button" title={t("only", { name })} onClick={() => props.onPick(m.by, m.id)}>
                  <KindMark
                    by={m.by}
                    id={m.id}
                    name={nameOf.unmasked(m.by, m.id, m.label)}
                    provider={m.provider}
                  />
                  <span class="usage-mover-name">
                    <strong>{name}</strong>
                    <span>{kindName(m.by)}</span>
                  </span>
                  <span
                    class="usage-swing"
                    aria-hidden="true"
                    data-up={change > 0 ? "" : undefined}
                    data-bad={measure === "failed" && change > 0 ? "" : undefined}
                  >
                    <i style={{ width: `${(Math.abs(change) / most) * 50}%` }} />
                  </span>
                  <span
                    class="usage-mover-percent"
                    title={t("fromTo", { before: figure(m.before, measure), now: figure(m.now, measure) })}
                  >
                    <strong>{signed(change, measure)}</strong>
                    <span>{changeWord(m.now, m.before)}</span>
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

export function UsagePaid(props: { read: UsageRead; nameOf: NameOf }) {
  const { read, nameOf } = props;
  const [all, setAll] = useState(false);
  const rows = paidBy(read.now);
  const noCost =
    read.now.cost_usd === undefined &&
    read.now.subscription_cost_usd === undefined &&
    !read.now.unpriced_requests;
  const most = Math.max(1e-9, ...rows.map((r) => r.perUse + r.inPlan));
  const filters = { ...spanFilters(read.view, read.span), failed: false };
  return (
    <section class="usage-card" data-part="usage-paid" aria-labelledby="usage-paid-title">
      <header>
        <h2 id="usage-paid-title">{t("paid")}</h2>
        {read.view.range !== "day" && (
          <a class="usage-quiet" href={yesterdayCosts(new Date(), read.view.picks)}>
            {t("yesterday")}
          </a>
        )}
      </header>
      {noCost ? (
        <p class="usage-quiet">{t("noCost")}</p>
      ) : (
        <>
          <dl class="usage-paid-sums">
            <div data-paid="use" title={t("perUseAbout")}>
              <dt>
                <i class="ch-swatch" />
                {t("perUse")}
              </dt>
              <dd>
                <UsageCost group={read.now} measure="perUse" showZero />
              </dd>
            </div>
            <div data-paid="plan" title={t("inPlanAbout")}>
              <dt>
                <i class="ch-swatch" />
                {t("inPlan")}
              </dt>
              <dd>
                <UsageCost group={read.now} measure="inPlan" showZero />
              </dd>
            </div>
          </dl>
          <ul class="usage-paid-rows" id="usage-paid-accounts">
            {(all ? rows : rows.slice(0, PAID_SHOWN)).map((r) => {
              const name = nameOf("account", r.group.name, r.group.label);
              return (
                <li key={r.group.name}>
                  <a href={requestsHref({ ...filters, account: r.group.name })}>
                    <KindMark by="account" id={r.group.name} name={name} provider={r.group.provider} />
                    <span class="usage-paid-name">{name}</span>
                    <span class="usage-paid-bar" aria-hidden="true">
                      {r.perUse > 0 && <i data-paid="use" style={{ width: `${(r.perUse / most) * 100}%` }} />}
                      {r.inPlan > 0 && (
                        <i data-paid="plan" style={{ width: `${(r.inPlan / most) * 100}%` }} />
                      )}
                    </span>
                    <span class="usage-paid-amount">
                      {(r.perUse > 0 || unpricedNote(r.group, "perUse")) && (
                        <span data-paid="use">
                          <i class="ch-swatch" />
                          <UsageCost group={r.group} measure="perUse" />
                          <span class="sr-only">{t("perUse")}</span>
                        </span>
                      )}
                      {(r.inPlan > 0 || unpricedNote(r.group, "inPlan")) && (
                        <span data-paid="plan">
                          <i class="ch-swatch" />
                          <UsageCost group={r.group} measure="inPlan" />
                          <span class="sr-only">{t("inPlan")}</span>
                        </span>
                      )}
                    </span>
                  </a>
                </li>
              );
            })}
          </ul>
          {rows.length > PAID_SHOWN && (
            <Button
              size="small"
              variant="ghost"
              expanded={all}
              controls="usage-paid-accounts"
              onClick={() => setAll(!all)}
            >
              {all ? t("fewer") : t("showAll", { count: rows.length })}
            </Button>
          )}
        </>
      )}
    </section>
  );
}

const dayAt = (weekday: number, hour = 0, minutes = 0) => new Date(2026, 1, 1 + weekday, hour, minutes);

function clockHour(weekday: number, hour: number, offset?: number): WeekHour {
  if (!offset) return { weekday, hour };
  const start = new Date(Date.UTC(2026, 1, 1 + weekday, hour + Math.ceil(offset / 60)));
  return { weekday: start.getUTCDay(), hour: start.getUTCHours(), basis: "utc" };
}

function weekHours(read: UsageRead): {
  note?: string;
  name: (hour: number) => string;
  at: (weekday: number, hour: number) => WeekHour;
} {
  const offsets = weekOffsets(read.span.since.getTime(), read.span.asOf.getTime());
  const shifted = offsets.some((offset) => offset % 60 !== 0);
  if (shifted && offsets.length > 1) {
    if (read.now.clock_basis === "utc_hour") {
      return {
        note: t("bucketHours"),
        name: (hour) => bucketHourName(hour, offsets),
        at: (weekday, hour) => ({ weekday, hour, basis: "bucket" }),
      };
    }
    return {
      note: t("mixedHours"),
      name: (hour) => t("approximate", { hours: hourRange(dayAt(0, hour)) }),
      at: (weekday, hour) => ({ weekday, hour }),
    };
  }
  const minutes = bucketMinute(offsets[0] ?? 0);
  return {
    note: shifted ? t("shiftedHours", { time: minutes }) : undefined,
    name: (hour) => hourRange(dayAt(0, hour, minutes)),
    at: (weekday, hour) => clockHour(weekday, hour, shifted ? offsets[0] : undefined),
  };
}

export function UsageWeek({ read }: { read: UsageRead }) {
  const { measure } = read.view;
  const hours = weekHours(read);
  const partial = unpricedCount(read.now, measure) > 0;
  const missing =
    partial && read.now.clock?.some((c) => unpricedCount(c, measure))
      ? weekOf(read.now, measure, unpricedCount)
      : undefined;
  const rows: HeatAxis[] = WEEKDAYS.map((day) => ({
    key: String(day),
    name: formatTime(dayAt(day), "weekday"),
  }));
  const columns: HeatAxis[] = Array.from({ length: 24 }, (_, hour) => ({
    key: String(hour),
    name: hours.name(hour),
    tick: hour % 3 === 0 ? formatTime(dayAt(0, hour), "hour") : undefined,
  }));
  return (
    <section class="usage-card" data-part="usage-week" aria-labelledby="usage-week-title">
      <header>
        <h2 id="usage-week-title">{t("week")}</h2>
        <p>{t("weekAbout", { measure: measureName(measure) })}</p>
      </header>
      {hours.note && <p class="usage-quiet">{hours.note}</p>}
      <Heatmap
        label={measureName(measure)}
        corner={t("weekHour")}
        rows={rows}
        columns={columns}
        values={weekOf(read.now, measure)}
        incomplete={missing ? { label: missingPricesLabel(), counts: missing } : undefined}
        format={(value, row, column) =>
          priceLabel(value, measure, missing?.[row]?.[column] ?? 0) ??
          (value === 0 && partial && !missing ? "—" : figure(value, measure))
        }
        hrefOf={(row, column) =>
          requestsHref({
            ...spanFilters(read.view, read.span),
            at: hours.at(WEEKDAYS[row] ?? 0, column),
          })
        }
      />
    </section>
  );
}
