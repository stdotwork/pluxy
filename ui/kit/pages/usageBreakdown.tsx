import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { UsageGroup, UsageSummary } from "../api";
import { Button } from "../base";
import { Icon } from "../icons";
import { timeTaken } from "../parts";
import { exactMoney, money } from "../parts/cost";
import { keepPlace, scrollParent } from "../scroll";
import { strings } from "../strings";
import { TableFrame, useKit } from "../ui";
import { type Picked, requestsHref, shortCount } from "./activity";
import {
  changeWord,
  exactFigure,
  figure,
  KindMark,
  kindName,
  measureName,
  type NameOf,
  restName,
} from "./usageNames";
import type { UsageRead } from "./usageRead";
import { amountOf, groupsOf, type Measure, spanFilters } from "./usageView";
import { newView, viewCache } from "./visits";

const t = strings("usage.breakdown", {
  title: "All of them",
  change: "Change",
  share: "Share",
  charges: "Estimated charges by account",
  noCharges: "No pay-per-use charges recorded.",
  known: "Known prices only",
  requests: "See saved requests for {name} · {share} · {amount}",
  fewer: "Show fewer",
  failureShare: "Share of failures",
  failedRate: "Failed · Rate",
  failures: "Failed requests for {name} · {failed}",
  rate: {
    one: "{failed} of 1 recorded request ({percent})",
    other: "{failed} of {total} recorded requests ({percent})",
  },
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
  if (!Number.isFinite(percent)) return "—";
  if (percent > 0 && percent < 1) return "<1%";
  if (percent > 99 && percent < 100) return ">99%";
  return `${Math.round(percent)}%`;
};

const CHARGES_SHOWN = 3;

export function PaidAccounts({ read, nameOf }: { read: UsageRead; nameOf: NameOf }) {
  const [all, setAll] = useState(false);
  const { now, view, span } = read;
  const total = now.cost_usd ?? 0;
  const missing = (now.unpriced_requests ?? 0) > (now.unpriced_subscription_requests ?? 0);
  if (!total) return missing ? null : <p class="usage-driver usage-quiet">{t("noCharges")}</p>;
  if (view.picks.account) return null;
  const rows = now.accounts
    .filter((g) => g.name && (g.cost_usd ?? 0) > 0)
    .sort((a, b) => (b.cost_usd ?? 0) - (a.cost_usd ?? 0));
  if (!rows.length) return null;
  const filters = spanFilters(view, span);
  return (
    <section class="usage-driver" aria-labelledby="usage-charges">
      <div class="usage-section-head">
        <h2 id="usage-charges">{t("charges")}</h2>
        {missing && <span>{t("known")}</span>}
      </div>
      <ul class="usage-paid-rows usage-charges">
        {(all ? rows : rows.slice(0, CHARGES_SHOWN)).map((g) => {
          const name = nameOf("account", g.name, g.label);
          const amount = g.cost_usd ?? 0;
          const share = percentOf(amount, total);
          const cost = figure(amount, "perUse");
          const label = t("requests", { name, share, amount: cost });
          return (
            <li key={g.name}>
              <a href={requestsHref({ ...filters, account: g.name })} aria-label={label} title={label}>
                <KindMark by="account" id={g.name} name={name} provider={g.provider} />
                <span class="usage-paid-name">{name}</span>
                <span class="usage-share">
                  <span class="usage-bar" data-paid="use" aria-hidden="true">
                    <i style={{ width: `${(amount / total) * 100}%` }} />
                  </span>
                  <span class="usage-percent">{share}</span>
                </span>
                <span class="usage-paid-amount">{cost}</span>
                <Icon name="arrowUpRight" size={14} />
              </a>
            </li>
          );
        })}
      </ul>
      {rows.length > CHARGES_SHOWN && (
        <Button size="small" variant="ghost" onClick={() => setAll(!all)}>
          {all ? t("fewer") : t("showAll", { count: rows.length })}
        </Button>
      )}
    </section>
  );
}

const complete = (g: Pick<UsageGroup, "total_requests" | "success_count" | "failure_count">) =>
  g.success_count >= 0 && g.failure_count >= 0 && g.success_count + g.failure_count === g.total_requests;

function Failures({
  group,
  name,
  href,
  onClick,
  rates,
}: {
  group: UsageGroup;
  name: string;
  href?: string;
  onClick: (event: MouseEvent) => void;
  rates: boolean;
}) {
  const { failure_count: failed, total_requests: total } = group;
  const count = failed?.toLocaleString() ?? "—";
  if (!href || !(failed > 0))
    return (
      <>
        {count}
        {rates && <span class="usage-rate" />}
      </>
    );
  const percent = rates ? percentOf(failed, total) : undefined;
  const label = t("failures", {
    name,
    failed: percent
      ? t("rate", { count: total, failed: count, total: total.toLocaleString(), percent })
      : count,
  });
  return (
    <a class="usage-failures" href={href} onClick={onClick} aria-label={label} title={label}>
      <span>{count}</span>
      {percent && (
        <span class="usage-rate" style={{ "--rate": `${(failed / total) * 100}%` }}>
          {percent}
        </span>
      )}
    </a>
  );
}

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

interface Origin {
  id: string;
  failures: boolean;
  top: number;
  tableTop: number;
  left: number;
}

const kept = viewCache<{ origin?: Origin }>(() => ({}));

function useBreakdown(by: Picked, groups: UsageGroup[], here?: string) {
  const { host } = useKit();
  const body = useRef<HTMLTableSectionElement>(null);
  const expanding = useRef(false);
  const [visit] = useState(() => {
    const mark = globalThis.history?.state?.usage;
    if (mark?.by !== by || typeof mark.view !== "string") return;
    return { view: mark.view, origin: kept(host, mark.view).origin, all: mark.all === true };
  });
  const origin = visit?.origin;
  const index = () => groups.findIndex((g) => g.name === origin?.id);
  const [all, setAll] = useState(() => visit?.all === true || index() >= TOP);
  const waiting = origin?.id === "" && !here;
  useLayoutEffect(() => {
    if (!visit || history.state?.usage?.view !== visit.view || !body.current) return;
    const row = origin && !waiting ? body.current.rows[index()] : undefined;
    const link = row?.querySelector<HTMLElement>(origin?.failures ? ".usage-failures" : ".usage-open");
    const frame = body.current.closest<HTMLElement>(".table-wrap");
    if (!frame) return;
    return keepPlace({
      row: link ?? undefined,
      page: frame.closest(".usage"),
      restore: (at) => {
        if (!origin) return;
        const y = () => at.getBoundingClientRect().top;
        frame.scrollLeft = origin.left;
        frame.scrollTop += y() - frame.getBoundingClientRect().top - origin.tableTop;
        scrollParent(frame)?.scrollBy(0, y() - origin.top);
        at.scrollIntoView({ block: "nearest", inline: "nearest" });
      },
      forget: () => {
        if (history.state?.usage?.view !== visit.view) return;
        const { usage: _, ...rest } = history.state;
        history.replaceState(rest, "");
      },
    });
  }, [waiting]);
  useLayoutEffect(() => {
    if (!expanding.current) return;
    expanding.current = false;
    const first = body.current?.querySelector<HTMLElement>(`tr:nth-child(n + ${TOP + 1}) :is(button,a)`);
    first?.focus({ preventScroll: true });
    first?.scrollIntoView({ block: "center", inline: "nearest" });
  }, [all]);
  const toggle = () => {
    expanding.current = !all;
    setAll(!all);
  };
  const leave = (e: MouseEvent, id: string, failures: boolean) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.defaultPrevented) return;
    if (!(e.currentTarget instanceof HTMLAnchorElement)) return;
    const frame = e.currentTarget.closest<HTMLElement>(".table-wrap");
    if (!frame) return;
    const view = newView();
    const top = e.currentTarget.getBoundingClientRect().top;
    kept(host, view).origin = {
      id,
      failures,
      top,
      tableTop: top - frame.getBoundingClientRect().top,
      left: frame.scrollLeft,
    };
    history.replaceState({ ...history.state, usage: { by, view, all } }, "");
  };
  return { body, all, toggle, leave };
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
  const u = read.now;
  const groups = groupsOf(u, by).filter((g) => g.total_requests > 0);
  const rest = by === "model" ? undefined : remainderOf(u, groups);
  if (rest) groups.push(rest);
  groups.sort((a, b) => amountOf(b, measure) - amountOf(a, measure) || b.total_requests - a.total_requests);
  const { body, all, toggle, leave } = useBreakdown(by, groups, props.here);
  const rows = all ? groups : groups.slice(0, TOP);
  const idOf = (g: UsageGroup) => g.name || (by === "device" ? props.here : undefined);
  const rates =
    !u.dropped &&
    !u.write_errors &&
    complete(u) &&
    groups.every(complete) &&
    rows.some((g) => g.failure_count > 0 && idOf(g));
  const failed = rates ? t("failedRate") : measureName("failed");
  const share = t(measure === "failed" ? "failureShare" : "share");
  const filters = spanFilters(read.view, read.span);
  const whole = amountOf(u, measure);
  const then = new Map((read.before ? groupsOf(read.before, by) : []).map((g) => [g.name, g]));
  const heads = [
    { name: measureName("requests"), measure: "requests" },
    { name: failed, measure: "failed" },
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
                  {share}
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
            <tbody ref={body}>
              {rows.map((g) => {
                const name = g.name ? nameOf(by, g.name, g.label) : restName(by);
                const value = amountOf(g, measure);
                const was = then.get(g.name);
                const id = idOf(g);
                const row = { ...filters, [by]: id };
                return (
                  <tr
                    key={g.name}
                    data-rest={g.name === "" ? "" : undefined}
                    data-large={g.total_requests >= 1_000_000 ? "" : undefined}
                  >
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
                        {id && measure !== "failed" && (
                          <a
                            class="usage-open"
                            onClick={(e) => leave(e, g.name, false)}
                            href={requestsHref(row)}
                            aria-label={t("open", { name })}
                            title={t("open", { name })}
                          >
                            <Icon name="arrowUpRight" size={14} />
                          </a>
                        )}
                      </span>
                    </th>
                    <td class="usage-bar-col" data-label={measure === "failed" ? share : undefined}>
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
                    <td class="num" data-label={failed} data-failed={g.failure_count > 0 ? "" : undefined}>
                      <Failures
                        group={g}
                        name={name}
                        onClick={(e) => leave(e, g.name, true)}
                        rates={rates}
                        href={id && requestsHref({ ...row, failed: true })}
                      />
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
        <Button variant="ghost" onClick={toggle}>
          {all ? t("showTop") : t("showAll", { count: groups.length })}
        </Button>
      )}
    </section>
  );
}
