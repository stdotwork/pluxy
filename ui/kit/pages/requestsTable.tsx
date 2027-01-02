import type { ComponentChildren } from "preact";
import type { ClientKey, Package, UsageEvent } from "../api";
import { Icon } from "../icons";
import { ProviderMark, ResultMark, requestSource, timeTaken } from "../parts";
import { estimatedCost, exactMoney, money, noTokens, type RequestCost, requestCost } from "../parts/cost";
import { usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { formatRange, formatTime, fullTime, parseTime } from "../time";
import { byDay, detourOf, shortCount, whyOf } from "./activity";
import { figuresFor, type Run, runsOf } from "./requestRuns";
import { SourceMark } from "./requestsRunning";
import type { Visit } from "./requestsVisit";

const t = strings("requests.table", {
  list: "Requests",
  time: "Time",
  tool: "Tool",
  model: "Model",
  account: "Account",
  took: "Took",
  tokens: "Tokens",
  cost: "Cost",
  costNote:
    "Grey means covered by your subscription at API prices. ≈ marks estimates, ? an unknown cost source and — a missing cost.",
  none: "None",
  noneTook: "No account took it",
  noValue: "—",
  noPrice: "No price: pluxy knows no price for this model",
  noTokens: "No tokens reported",
  covered: "{amount} at API prices, covered by your subscription",
  reported: "{amount}, reported by the provider",
  unknownSource: "{amount}, cost source unknown",
  estimated: "{amount}, includes estimates",
  missingCost: "Cost not recorded",
  unknown: "? {amount}",
  about: "≈ {amount}",
  firstToken: "First token after {time}",
  average: "avg {time}",
  times: "×{count}",
  requests: { one: "{count} request", other: "{count} requests" },
  dayFailed: "{count} failed",
  failed: "Failed",
  original: "Original",
  succeeded: "Succeeded",
});

export const stepKey = (key: string): -1 | 1 | undefined =>
  key === "ArrowDown" || key === "j" ? 1 : key === "ArrowUp" || key === "k" ? -1 : undefined;

export const isPriced = (e: UsageEvent) => {
  const { kind } = requestCost(e);
  return kind === "charged" || kind === "subscription";
};

export interface DayRuns {
  day: string;
  count: number;
  failed: number;
  runs: Run[];
}

export const dayRuns = (events: UsageEvent[], now?: number, separate = false): DayRuns[] =>
  byDay(events, now).map((d) => ({
    day: d.day,
    count: d.events.length,
    failed: d.events.filter((e) => e.failed).length,
    runs: runsOf(d.events, separate),
  }));

export interface RequestNames {
  computer?: (event: UsageEvent) => string | undefined;
  account: (id: string, stored?: string) => string;
  keys?: ClientKey[];
  packages?: Package[];
}

const COLUMNS = ["time", "tool", "model", "account", "took", "tokens", "cost"] as const;
const FIGURES: readonly string[] = ["took", "tokens", "cost"];

export function RequestHeads(props: { as: "th" | "span"; priced: boolean }) {
  const As = props.as;
  return (
    <>
      {COLUMNS.filter((c) => c !== "cost" || props.priced).map((c) => (
        <As
          key={c}
          scope={props.as === "th" ? "col" : undefined}
          class={FIGURES.includes(c) ? `num req-${c}` : `req-${c}`}
          title={c === "cost" ? t("costNote") : undefined}
        >
          {t(c)}
        </As>
      ))}
    </>
  );
}

function AskedCells(props: {
  event: UsageEvent;
  names: RequestNames;
  count?: number;
  detour?: string;
  note?: string;
}) {
  const p = usePrivacy();
  const { event: e, names } = props;
  const source = requestSource({ event: e, keys: names.keys, packages: names.packages, mask: p.id });
  const account = e.account ? names.account(e.account, e.account_name) : undefined;
  const model = p.text(e.model);
  const computer = names.computer?.(e) ?? p.id(e.device_name);
  return (
    <>
      <td class="req-tool" title={[source?.name, computer].filter(Boolean).join(" · ")}>
        {source ? (
          <>
            <SourceMark event={e} keys={names.keys} name={source.name} kind={source.kind} />
            <span class="req-source" data-part="request-source">
              {source.name}
              {computer && <span class="on-computer"> {computer}</span>}
            </span>
          </>
        ) : (
          computer && <span class="req-source">{computer}</span>
        )}
      </td>
      <td class="req-model">
        <span class="req-model-name" title={model}>
          {model}
        </span>
        {props.count !== undefined && (
          <span class="req-count" title={t("requests", { count: props.count })}>
            {t("times", { count: props.count.toLocaleString() })}
            <Icon name="chevron" size={12} />
          </span>
        )}
      </td>
      <td class="req-account">
        {(account || e.provider) && <ProviderMark extension={e.provider} size="small" />}
        <span class="req-account-copy">
          {account ? (
            <span class="req-account-name" title={account}>
              {account}
            </span>
          ) : (
            <span class="req-none" title={t("noneTook")}>
              <span class="req-none-short">{t("none")}</span>
              <span class="req-none-full">{t("noneTook")}</span>
            </span>
          )}
          {props.detour && (
            <span class="req-detour" title={props.note}>
              {props.detour}
            </span>
          )}
        </span>
      </td>
    </>
  );
}

function CostCell({ cost, events }: { cost: RequestCost; events: readonly UsageEvent[] }) {
  let label: string;
  let value: ComponentChildren;
  switch (cost.kind) {
    case "charged": {
      const unknown = events.some((e) => e.cost_usd !== undefined && !e.cost_source && !estimatedCost(e));
      const estimated = events.some(estimatedCost);
      const amount = money(cost.usd);
      label = t(unknown ? "unknownSource" : estimated ? "estimated" : "reported", {
        amount: exactMoney(cost.usd),
      });
      value = unknown ? t("unknown", { amount }) : estimated ? t("about", { amount }) : amount;
      break;
    }
    case "subscription":
      label = t("covered", { amount: exactMoney(cost.usd) });
      value = (
        <span class="req-cost-covered" data-cost="subscription">
          {money(cost.usd)}
        </span>
      );
      break;
    case "unpriced":
    case "none":
      label = t(cost.kind === "unpriced" ? "noPrice" : events.every(noTokens) ? "noTokens" : "missingCost");
      value = <span class="req-none">{t("noValue")}</span>;
      break;
    default: {
      const _exhaustive: never = cost;
      return _exhaustive;
    }
  }
  return (
    <td class="num req-cost" title={label} aria-label={label}>
      {value}
    </td>
  );
}

function FigureCells(props: { events: readonly UsageEvent[]; priced: boolean }) {
  const { events } = props;
  const { took, tokens, cost } = figuresFor(events);
  const first = events.length === 1 ? events[0]?.ttft_ms : undefined;
  return (
    <>
      <td
        class="num req-took"
        title={first === undefined ? undefined : t("firstToken", { time: timeTaken(first) })}
      >
        {events.length > 1 ? t("average", { time: timeTaken(took) }) : timeTaken(took)}
      </td>
      <td class="num req-tokens">
        {tokens === undefined ? (
          <span class="req-none" title={t("noTokens")}>
            {t("noValue")}
          </span>
        ) : (
          shortCount(tokens)
        )}
      </td>
      {props.priced && <CostCell cost={cost} events={events} />}
    </>
  );
}

function FailureCell(props: { event: UsageEvent; priced: boolean }) {
  const word = failureWord(props.event);
  return (
    <td class="req-failed" colSpan={props.priced ? 3 : 2} title={word}>
      <ResultMark failed label={t("failed")} size={14} />
      <span class="req-reason" data-result="failed">
        {word}
      </span>
    </td>
  );
}

interface LineKeys {
  nearby?: Visit["nearby"];
  onStep: (by: -1 | 1) => void;
  onEnter: () => void;
  onEscape?: () => void;
}

function Line(props: {
  event: UsageEvent;
  part: "request-row" | "request-run" | "request-row-in-run";
  time: string;
  title: string;
  open: boolean;
  keys: LineKeys;
  onToggle: (open: boolean) => void;
  children: ComponentChildren;
}) {
  const { event: e, open, keys } = props;
  const run = props.part === "request-run";
  const offset = keys.nearby && Date.parse(e.timestamp) - keys.nearby.at;
  const original = keys.nearby?.seq === e.seq;
  return (
    <tbody
      class="activity-request"
      data-seq={run ? undefined : e.seq}
      data-trace={run ? undefined : e.id}
      data-original={original ? "" : undefined}
      data-in-run={props.part === "request-row-in-run" ? "" : undefined}
    >
      <tr
        class="req-row"
        data-part={run ? "request-run" : "request-row"}
        data-failed={e.failed ? "" : undefined}
        data-open={open ? "" : undefined}
        onClick={(ev) => {
          if (ev.target instanceof Element && ev.target.closest("a, button")) return;
          ev.currentTarget.querySelector<HTMLElement>(".req-open")?.focus({ preventScroll: true });
          props.onToggle(!open);
        }}
      >
        <td class="req-time">
          <button
            type="button"
            class="req-open"
            aria-expanded={open}
            onClick={() => props.onToggle(!open)}
            onKeyDown={(ev) => {
              if (ev.ctrlKey || ev.metaKey || ev.altKey) return;
              const by = stepKey(ev.key);
              if (by !== undefined) {
                ev.preventDefault();
                keys.onStep(by);
              } else if (ev.key === "Enter" && open && !run) {
                ev.preventDefault();
                keys.onEnter();
              } else if (ev.key === "Escape" && keys.onEscape) {
                ev.preventDefault();
                keys.onEscape();
              }
            }}
          >
            {keys.nearby && !e.failed && <ResultMark failed={false} size={13} label={t("succeeded")} />}
            <time dateTime={e.timestamp} title={props.title}>
              {props.time}
            </time>
            {original ? (
              <strong>{t("original")}</strong>
            ) : offset ? (
              <span>
                {offset > 0 ? "+" : "−"}
                {timeTaken(Math.abs(offset))}
              </span>
            ) : null}
          </button>
        </td>
        {props.children}
      </tr>
    </tbody>
  );
}

const clockOf = (e: UsageEvent, how: "clock" | "clockSeconds") => {
  const at = parseTime(e.timestamp);
  return at ? formatTime(at, how) : e.timestamp;
};

const fullOf = (e: UsageEvent) => {
  const at = parseTime(e.timestamp);
  return at ? fullTime(at) : e.timestamp;
};

function RunLines(props: {
  run: Run;
  names: RequestNames;
  priced: boolean;
  open?: number;
  expanded: boolean;
  keys: LineKeys;
  onOpen: (seq: number, open: boolean) => void;
  onExpand: (run: Run, open: boolean) => void;
}) {
  const { run, names, priced, keys } = props;
  const e = run.newest;
  const many = run.events.length > 1;
  const from = parseTime(run.oldest.timestamp);
  const to = parseTime(e.timestamp);
  const line = (event: UsageEvent, inRun: boolean, children: ComponentChildren) => (
    <Line
      key={inRun ? `in-${event.seq}` : "run"}
      event={event}
      part={inRun ? "request-row-in-run" : "request-row"}
      time={clockOf(event, inRun || keys.nearby ? "clockSeconds" : "clock")}
      title={fullOf(event)}
      open={props.open === event.seq}
      keys={keys}
      onToggle={(open) => props.onOpen(event.seq, open)}
    >
      {children}
    </Line>
  );
  const asked = (
    <AskedCells
      event={e}
      names={names}
      count={many ? run.events.length : undefined}
      detour={detourOf(e)}
      note={whyOf(e, names.account).note}
    />
  );
  const figures = e.failed ? (
    <FailureCell event={e} priced={priced} />
  ) : (
    <FigureCells events={run.events} priced={priced} />
  );
  if (!many)
    return line(
      e,
      false,
      <>
        {asked}
        {figures}
      </>,
    );
  return (
    <>
      <Line
        key="run"
        event={e}
        part="request-run"
        time={from && to ? formatRange(from, to) : clockOf(e, "clock")}
        title={`${fullOf(run.oldest)} – ${fullOf(e)}`}
        open={props.expanded}
        keys={keys}
        onToggle={(open) => props.onExpand(run, open)}
      >
        {asked}
        {figures}
      </Line>
      {props.expanded &&
        run.events.map((event) =>
          line(
            event,
            true,
            <>
              <td class="req-in-run" colSpan={3} />
              <FigureCells events={[event]} priced={priced} />
            </>,
          ),
        )}
    </>
  );
}

function DayLine(props: { title: string; columns: number; children?: ComponentChildren }) {
  return (
    <tbody class="activity-day">
      <tr class="activity-day-row">
        <th scope="colgroup" colSpan={props.columns}>
          <div class="activity-day-line">
            <h2 class="activity-day-heading">{props.title}</h2>
            {props.children}
          </div>
        </th>
      </tr>
    </tbody>
  );
}

export function RequestsTable(props: {
  days: DayRuns[];
  names: RequestNames;
  priced: boolean;
  open?: number;
  isExpanded: (run: Run) => boolean;
  keys: LineKeys;
  onOpen: (seq: number, open: boolean) => void;
  onExpand: (run: Run, open: boolean) => void;
}) {
  const { names, priced } = props;
  return (
    <table
      class="requests-table"
      data-part="requests-table"
      aria-label={t("list")}
      data-cost={priced ? "" : undefined}
    >
      <thead>
        <tr class="req-head-row">
          <RequestHeads as="th" priced={priced} />
        </tr>
      </thead>
      {props.days.flatMap((d) => [
        <DayLine key={`day-${d.day}`} title={d.day} columns={priced ? 7 : 6}>
          <span class="activity-day-meta">
            {d.failed < d.count && <span>{t("requests", { count: d.count })}</span>}
            {d.failed > 0 && <span class="activity-day-failed">{t("dayFailed", { count: d.failed })}</span>}
          </span>
        </DayLine>,
        ...d.runs.map((run) => (
          <RunLines
            key={run.key}
            run={run}
            names={names}
            priced={priced}
            open={props.open}
            expanded={props.isExpanded(run)}
            keys={props.keys}
            onOpen={props.onOpen}
            onExpand={props.onExpand}
          />
        )),
      ])}
    </table>
  );
}
