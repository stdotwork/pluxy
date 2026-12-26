import { useState } from "preact/hooks";
import type { UsageGroup, UsageSummary } from "../api";
import { Button } from "../base";
import { Icon } from "../icons";
import { timeTaken } from "../parts";
import { exactMoney, money } from "../parts/cost";
import { strings } from "../strings";
import { TableFrame } from "../ui";
import { type Picked, requestsHref, shortCount } from "./activity";
import {
  changeWord,
  exactFigure,
  KindMark,
  kindName,
  measureName,
  type NameOf,
  restName,
} from "./usageNames";
import type { UsageRead } from "./usageRead";
import { amountOf, groupsOf, type Measure, spanFilters } from "./usageView";

const t = strings("usage.breakdown", {
  title: "All of them",
  change: "Change",
  share: "Share",
  time: "Avg time",
  noPrice: "No price",
  showAll: "Show all {count}",
  showTop: "Show the top 10",
  only: "Show only {name}",
  open: "Requests of {name}",
  covered: "{amount} at API prices. Your subscriptions cover it, so you do not pay this.",
});

const TOP = 10;

export const unpricedOnly = (
  g: Pick<UsageGroup, "cost_usd" | "subscription_cost_usd" | "unpriced_requests">,
) => (g.cost_usd ?? 0) === 0 && (g.subscription_cost_usd ?? 0) === 0 && (g.unpriced_requests ?? 0) > 0;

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

const percentOf = (part: number, total: number) => {
  const percent = (part / Math.max(total, 1e-9)) * 100;
  return percent > 0 && percent < 0.5 ? "<1%" : `${Math.round(percent)}%`;
};

function PerUse({ group }: { group: UsageGroup }) {
  const paid = group.cost_usd ?? 0;
  if (paid > 0) return <span title={exactMoney(paid)}>{money(paid)}</span>;
  return unpricedOnly(group) ? <span class="usage-soft">{t("noPrice")}</span> : <>—</>;
}

function InPlan({ group }: { group: UsageGroup }) {
  const covered = group.subscription_cost_usd ?? 0;
  if (covered === 0) return <>—</>;
  return <span title={t("covered", { amount: exactMoney(covered) })}>{money(covered)}</span>;
}

export function UsageBreakdown(props: {
  here?: string;
  read: UsageRead;
  measure: Measure;
  compared: boolean;
  nameOf: NameOf;
  colourOf: (id: string) => string;
  onPick: (by: Picked, id: string) => void;
}) {
  const { read, measure, nameOf, compared } = props;
  const { by, picks } = read.view;
  const [all, setAll] = useState(false);
  const u = read.now;
  const groups = groupsOf(u, by)
    .filter((g) => g.total_requests > 0)
    .sort((a, b) => amountOf(b, measure) - amountOf(a, measure) || b.total_requests - a.total_requests);
  const rest = by === "model" ? undefined : remainderOf(u, groups);
  const rows = [
    ...(all ? groups : groups.slice(0, TOP)),
    ...(rest && (all || groups.length <= TOP) ? [rest] : []),
  ];
  const whole = amountOf(u, measure);
  const then = new Map((read.before ? groupsOf(read.before, by) : []).map((g) => [g.name, g]));
  const heads = [
    { name: measureName("requests"), measure: "requests" },
    { name: measureName("failed"), measure: "failed" },
    { name: measureName("tokens"), measure: "tokens" },
    { name: measureName("perUse"), measure: "perUse" },
    { name: measureName("inPlan"), measure: "inPlan" },
  ] as const;
  return (
    <section class="usage-by" aria-label={t("title")}>
      <div class="usage-breakdown">
        <TableFrame>
          <table class="table" data-part="usage-breakdown">
            <thead>
              <tr>
                <th scope="col">{kindName(by)}</th>
                <th scope="col" class="usage-bar-col">
                  {t("share")}
                </th>
                {compared && (
                  <th scope="col" class="num">
                    {t("change")}
                  </th>
                )}
                {heads.map((h) => (
                  <th
                    scope="col"
                    class="num"
                    key={h.measure}
                    aria-sort={h.measure === measure ? "descending" : undefined}
                  >
                    {h.name}
                  </th>
                ))}
                <th scope="col" class="num">
                  {t("time")}
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((g) => {
                const name = g.name ? nameOf(by, g.name, g.label) : restName(by);
                const value = amountOf(g, measure);
                const was = then.get(g.name);
                const id = g.name || (by === "device" ? props.here : undefined);
                const href = requestsHref({ ...spanFilters(read.view, read.span), [by]: id });
                return (
                  <tr key={g.name} data-rest={g.name === "" ? "" : undefined}>
                    <th scope="row">
                      <span class="usage-name">
                        <KindMark
                          by={by}
                          id={g.name}
                          name={nameOf.unmasked(by, g.name, g.label)}
                          provider={g.provider}
                        />
                        {!id || picks[by] === id ? (
                          <span class="usage-name-text">{name}</span>
                        ) : (
                          <button
                            type="button"
                            class="usage-name-text"
                            title={t("only", { name })}
                            onClick={() => props.onPick(by, id)}
                          >
                            {name}
                          </button>
                        )}
                        {id && (
                          <a
                            class="usage-open"
                            href={href}
                            aria-label={t("open", { name })}
                            title={t("open", { name })}
                          >
                            <Icon name="arrowUpRight" size={14} />
                          </a>
                        )}
                      </span>
                    </th>
                    <td class="usage-bar-col">
                      <span class="usage-share">
                        <span class="usage-bar" aria-hidden="true">
                          <i
                            style={{
                              "--ch-colour": props.colourOf(g.name),
                              width: `${(value / Math.max(whole, 1e-9)) * 100}%`,
                            }}
                          />
                        </span>
                        <span class="usage-percent">{percentOf(value, whole)}</span>
                      </span>
                    </td>
                    {compared && (
                      <td class="num usage-soft" data-label={t("change")}>
                        {g.name === "" ? "—" : changeWord(value, was ? amountOf(was, measure) : 0)}
                      </td>
                    )}
                    <td class="num" data-label={measureName("requests")}>
                      {g.total_requests.toLocaleString()}
                    </td>
                    <td
                      class="num"
                      data-label={measureName("failed")}
                      data-failed={g.failure_count > 0 ? "" : undefined}
                    >
                      {g.failure_count.toLocaleString()}
                    </td>
                    <td
                      class="num"
                      data-label={measureName("tokens")}
                      title={exactFigure(amountOf(g, "tokens"), "tokens")}
                    >
                      {g.tokens?.total_tokens ? shortCount(g.tokens.total_tokens) : "—"}
                    </td>
                    <td class="num" data-label={measureName("perUse")}>
                      <PerUse group={g} />
                    </td>
                    <td class="num" data-label={measureName("inPlan")}>
                      <InPlan group={g} />
                    </td>
                    <td class="num usage-time" data-label={t("time")}>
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
        <Button variant="ghost" onClick={() => setAll(!all)}>
          {all ? t("showTop") : t("showAll", { count: groups.length })}
        </Button>
      )}
    </section>
  );
}
