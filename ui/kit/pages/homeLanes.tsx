import type { ComponentChildren } from "preact";
import type { UsageSummary } from "../api/usage";
import { ProviderMark } from "../parts";
import { strings } from "../strings";
import { formatTime, relativeTime, shortDuration } from "../time";
import {
  type Comeback,
  type Counts,
  comebacks,
  glanceOf,
  type Pool,
  type PoolWindow,
  type Provider,
  type ProviderGlance,
  successPercent,
  type Verdict,
  windowGlance,
} from "./home.helpers";
import { DayBars } from "./homeActivity";
import { StatusShape, type Tone, toneOf, WindowCell } from "./homeMeter";
import { OutBand } from "./homeOut";
import { colour, Plans, PoolFallback, poolWord, StandingBy, servingText, Watched } from "./homeQuota";
import { WeekLine } from "./homeRows";

const t = strings("home.lanes", {
  serving: "Serving",
  waiting: "Waiting",
  until: "until {when}",
  needs: "Need you",
  aside: "Kept aside",
  quotaOnly: "Quota only",
  unchecked: "Not checked",
  off: "Turned off",
  lastRequest: "Last request",
  noneYet: "None yet",
  week: "Last 7 days",
  requests: { one: "request", other: "requests" },
  through: "{n} went through",
  now: "Now",
  axis: "Next 7 days",
  comesBack: "Comes back",
  resetItem: "{window} limit resets for {names} {when}, +{gain}% across the pool",
  resetItemNoGain: "{window} limit resets for {names} {when}",
  backItem: "{names} back {when}",
  gain: "+{n}%",
  inDuration: "in {duration}",
  andOthers: { one: "{first} and 1 other", other: "{first} and {count} others" },
});

const WEEK_MS = 7 * 86_400_000;

const xOf = (at: number, now: number) => Math.sqrt(Math.min(1, Math.max(0, (at - now) / WEEK_MS)));

const pct = (x: number) => `${(x * 100).toFixed(2)}%`;

interface Tick {
  at: number;
  x: number;
  label: string;
}

function ticksOf(now: number): Tick[] {
  const today = new Date(now);
  const out: Tick[] = [];
  for (let i = 1; i <= 7; i++) {
    const at = new Date(today.getFullYear(), today.getMonth(), today.getDate() + i).getTime();
    if (at - now >= WEEK_MS) break;
    out.push({ at, x: xOf(at, now), label: formatTime(at, "weekday") });
  }
  return out;
}

function namesOf(names: string[]): string {
  const first = names[0] ?? "";
  if (names.length <= 1) return first;
  return t("andOthers", { first, count: names.length - 1 });
}

function itemText(item: Comeback, now: number): string {
  const when = `${formatTime(item.at, "clock")}, ${t("inDuration", { duration: shortDuration((item.at - now) / 1000) })}`;
  if (item.what === "back") return t("backItem", { names: namesOf(item.names), when });
  const gain = item.gain === undefined ? 0 : Math.round(item.gain);
  return gain > 0
    ? t("resetItem", { window: item.window ?? "", names: namesOf(item.names), when, gain })
    : t("resetItemNoGain", { window: item.window ?? "", names: namesOf(item.names), when });
}

interface Step {
  at: number;
  gain: number;
}

function stepsOf(w: PoolWindow, now: number): { left?: number; steps: Step[] } {
  const known = w.members.filter((m) => m.usedPercent !== undefined);
  if (known.length === 0) return { steps: [] };
  const left = known.reduce((sum, m) => sum + (100 - (m.usedPercent ?? 0)), 0) / known.length;
  const steps = known
    .filter((m) => (m.usedPercent ?? 0) > 0 && m.resetsAt !== undefined && m.resetsAt > now)
    .map((m) => ({ at: m.resetsAt ?? now, gain: (m.usedPercent ?? 0) / known.length }))
    .sort((a, b) => a.at - b.at);
  return { left, steps };
}

const H = 100;
const MERGE_X = 0.05;
const LABEL_FROM_X = 0.14;
const LABEL_TO_X = 0.97;
const NARROW_FROM_X = 0.22;

function StepArea(props: { window: PoolWindow; now: number }) {
  const { left, steps } = stepsOf(props.window, props.now);
  if (left === undefined) return <span class="hl-area" data-empty="" aria-hidden="true" />;
  let level = left;
  const y = (v: number) => (H - Math.min(100, Math.max(0, v))).toFixed(2);
  let line = `M0 ${y(level)}`;
  for (const s of steps) {
    const x = (xOf(s.at, props.now) * 1000).toFixed(2);
    line += ` H${x}`;
    level += s.gain;
    line += ` V${y(level)}`;
  }
  line += " H1000";
  const area = `${line} V${H} H0 Z`;
  let running = left;
  const labels: { x: number; gain: number; level: number }[] = [];
  for (const s of steps) {
    running += s.gain;
    const x = xOf(s.at, props.now);
    const prev = labels[labels.length - 1];
    if (prev && x - prev.x < MERGE_X) {
      prev.gain += s.gain;
      prev.level = running;
    } else labels.push({ x, gain: s.gain, level: running });
  }
  return (
    <span class="hl-area" aria-hidden="true">
      <svg viewBox={`0 0 1000 ${H}`} preserveAspectRatio="none" focusable="false" aria-hidden="true">
        <path class="hl-area-fill" d={area} />
        <path class="hl-area-line" d={line} vector-effect="non-scaling-stroke" />
      </svg>
      {labels
        .filter((l) => Math.round(l.gain) > 0)
        .map((l, i) => (
          <span
            key={`${l.x}${i}`}
            class="hl-step"
            data-pos={l.level < 40 ? "above" : "below"}
            style={{ left: pct(l.x), "--hl-level": `${Math.min(100, l.level)}%` }}
          >
            {t("gain", { n: Math.round(l.gain) })}
          </span>
        ))}
    </span>
  );
}

function Grid(props: { ticks: Tick[] }) {
  return (
    <span class="hl-grid" aria-hidden="true">
      {props.ticks.map((k) => (
        <span key={k.at} class="hl-grid-line" style={{ left: pct(k.x) }} />
      ))}
    </span>
  );
}

function Axis(props: { ticks: Tick[]; lane?: boolean }) {
  return (
    <div class="hl-axis" data-lane={props.lane ? "" : undefined} aria-hidden="true">
      <span class="hl-axis-now">{t("now")}</span>
      {props.ticks
        .filter((k) => k.x >= LABEL_FROM_X && k.x <= LABEL_TO_X)
        .map((k) => (
          <span
            key={k.at}
            class="hl-axis-tick"
            data-near={k.x < NARROW_FROM_X ? "" : undefined}
            style={{ left: pct(k.x) }}
          >
            {k.label}
          </span>
        ))}
    </div>
  );
}

function BackMarks(props: { items: Comeback[]; now: number }) {
  const backs = props.items.filter((i) => i.what === "back");
  if (backs.length === 0) return null;
  return (
    <span class="hl-backs" aria-hidden="true">
      {backs.map((b) => (
        <span
          key={`${b.at}${b.names.join()}`}
          class="hl-back"
          style={{ left: pct(xOf(b.at, props.now)) }}
          title={itemText(b, props.now)}
        >
          <StatusShape tone="good" size={8} />
          <span class="hl-back-name">{namesOf(b.names)}</span>
        </span>
      ))}
    </span>
  );
}

function PoolTracks(props: {
  glance: ProviderGlance;
  pool: Pool;
  now: number;
  ticks: Tick[];
  items: Comeback[];
  requests?: ReadonlyMap<string, number>;
  labelled: boolean;
}) {
  const { pool, now } = props;
  const p = props.glance.provider;
  const live = pool.members.some((m) => m.condition.group !== "off");
  if (pool.windows.length === 0 || !live)
    return (
      <div class="hl-pool" data-access={pool.access} data-plain="">
        {props.labelled && (
          <p class="hl-pool-label">
            {poolWord(pool)} <Plans members={pool.members} />
          </p>
        )}
        <PoolFallback provider={p} pool={pool} requests={props.requests} />
      </div>
    );
  return (
    <div class="hl-pool" data-access={pool.access}>
      {props.labelled && (
        <p class="hl-pool-label">
          {poolWord(pool)} <Plans members={pool.members} />
        </p>
      )}
      {pool.windows.map((w, i) => (
        <div key={w.seconds} class="hl-window">
          <WindowCell window={windowGlance(w, now)} now={now} colour={colour(p.extension)} size="thin" />
          <div class="hl-track">
            <Grid ticks={props.ticks} />
            <StepArea window={w} now={now} />
            {i === pool.windows.length - 1 && <BackMarks items={props.items} now={now} />}
          </div>
        </div>
      ))}
    </div>
  );
}

function Lane(props: {
  glance: ProviderGlance;
  now: number;
  ticks: Tick[];
  items: Comeback[];
  requests?: ReadonlyMap<string, number>;
}) {
  const { glance: g, now, items } = props;
  const p = g.provider;
  const servingAccess = g.main[0]?.access;
  const planned = g.main.length === 1 ? (g.main[0]?.members ?? []) : [];
  const shown = items.filter((i) => i.at - now < WEEK_MS);
  return (
    <section
      class="hl-lane hq-provider"
      data-part="home-provider"
      data-state={g.state}
      data-out={p.out ? "" : undefined}
      aria-label={p.name}
      style={{ "--b-colour": colour(p.extension) }}
    >
      <header class="hl-id">
        <span class="hl-mark">
          <ProviderMark extension={p.extension || undefined} />
        </span>
        <div class="hl-id-text">
          <h3 class="hq-provider-name">{p.name}</h3>
          {planned.length > 0 && <Plans members={planned} />}
          <span class="hl-count">
            <StatusShape tone={toneOf(g.state)} size={10} />
            <span class="hq-provider-count num">{servingText(g)}</span>
          </span>
          <WeekLine week={g.week} />
        </div>
      </header>
      <div class="hl-body">
        <OutBand glance={g} now={now} />
        {g.main.map((pool) => (
          <PoolTracks
            key={pool.access}
            glance={g}
            pool={pool}
            now={now}
            ticks={props.ticks}
            items={items}
            requests={props.requests}
            labelled={g.main.length > 1}
          />
        ))}
        {g.main.some((pool) => pool.windows.length > 0) && <Axis ticks={props.ticks} lane />}
        {shown.length > 0 && (
          <ol class="sr-only" aria-label={t("comesBack")}>
            {shown.map((i) => (
              <li key={`${i.what}${i.window}${i.at}${i.names.join()}`}>{itemText(i, now)}</li>
            ))}
          </ol>
        )}
        {g.aside.map((pool) => (
          <StandingBy key={pool.access} provider={p} pool={pool} serving={servingAccess} />
        ))}
        {g.watched.map((pool) => (
          <Watched
            key="quota-only"
            provider={p}
            pool={pool}
            serving={servingAccess}
            now={now}
            requests={props.requests}
          />
        ))}
      </div>
    </section>
  );
}

export function ProviderLanes(props: {
  providers: Provider[];
  now: number;
  requests?: ReadonlyMap<string, number>;
  week?: ReadonlyMap<string, { requests: number; failed: number }>;
}) {
  const { now } = props;
  const ticks = ticksOf(now);
  const items = comebacks(props.providers, now);
  return (
    <div class="hl-lanes">
      <div class="hl-head" aria-hidden="true">
        <span class="hl-head-word">{t("axis")}</span>
        <Axis ticks={ticks} />
      </div>
      {props.providers.map((p) => (
        <Lane
          key={p.extension}
          glance={glanceOf(p, now, props.week)}
          now={now}
          ticks={ticks}
          items={items.filter((i) => i.extension === p.extension)}
          requests={props.requests}
        />
      ))}
    </div>
  );
}

interface Counter {
  key: string;
  n: number;
  label: string;
  tone: Tone;
  sub?: string;
}

function countersOf(counts: Counts, back?: string): Counter[] {
  const out: Counter[] = [{ key: "serving", n: counts.serving, label: t("serving"), tone: "good" }];
  if (counts.waiting > 0)
    out.push({
      key: "waiting",
      n: counts.waiting,
      label: t("waiting"),
      tone: "warn",
      sub: back ? t("until", { when: back.replaceAll(" ", "\u00a0") }) : undefined,
    });
  if (counts.needs > 0) out.push({ key: "needs", n: counts.needs, label: t("needs"), tone: "bad" });
  if (counts.unchecked)
    out.push({ key: "unchecked", n: counts.unchecked, label: t("unchecked"), tone: "muted" });
  if (counts.aside) out.push({ key: "aside", n: counts.aside, label: t("aside"), tone: "muted" });
  if (counts.quotaOnly) out.push({ key: "quota", n: counts.quotaOnly, label: t("quotaOnly"), tone: "muted" });
  if (counts.off > 0) out.push({ key: "off", n: counts.off, label: t("off"), tone: "muted" });
  return out;
}

export function PulseHero(props: {
  verdict: Verdict;
  facts: string;
  counts: Counts;
  lastAt?: string;
  now: number;
  week?: UsageSummary;
  back?: string;
  children?: ComponentChildren;
}) {
  const { verdict, week, now } = props;
  const last = props.lastAt
    ? relativeTime(new Date(props.lastAt), Math.max(now, Date.parse(props.lastAt)))
    : week?.enabled && week.total_requests === 0
      ? t("noneYet")
      : undefined;
  const through = week?.enabled ? successPercent(week.success_count, week.total_requests) : undefined;
  const counters = countersOf(props.counts, props.back);
  return (
    <header class="hl-hero" data-part="home-status" data-verdict={verdict.kind} data-tone={verdict.tone}>
      <div class="hl-hero-main">
        <div class="hl-verdict">
          <span class="hl-verdict-icon" aria-hidden="true">
            <StatusShape tone={verdict.tone} size={18} />
          </span>
          <div class="hl-verdict-text">
            <h2 class="home-headline">{verdict.headline}</h2>
            {verdict.note && <p class="home-note">{verdict.note}</p>}
            <p class="home-facts sr-only">{props.facts}</p>
          </div>
        </div>
        <div class="hl-counters-box">
          <ul class="hl-counters" data-many={counters.length > 5 ? "" : undefined} aria-hidden="true">
            {counters.map((c) => (
              <li key={c.key} class="hl-counter" data-key={c.key} data-tone={c.tone}>
                <span class="hl-counter-n num">{c.n.toLocaleString()}</span>
                <span class="hl-counter-label">
                  <StatusShape tone={c.tone} size={9} />
                  {c.label}
                </span>
                {c.sub && <span class="hl-counter-sub num">{c.sub}</span>}
              </li>
            ))}
          </ul>
        </div>
      </div>
      <div class="hl-hero-side">
        {week?.enabled && week.total_requests > 0 && (
          <div class="hl-pulse">
            <div class="hl-pulse-figures">
              <span class="hl-pulse-word">{t("week")}</span>
              <span class="hl-pulse-n num">{week.total_requests.toLocaleString()}</span>
              <span class="hl-pulse-sub num">
                {t("requests", { count: week.total_requests })}
                {through && ` · ${t("through", { n: through })}`}
              </span>
            </div>
            <DayBars week={week} now={now} />
          </div>
        )}
        {(last || props.children) && (
          <div class="hl-live">
            {last && (
              <p class="hl-last" aria-hidden="true">
                {t("lastRequest")} <span class="hl-last-when num">{last}</span>
              </p>
            )}
            {props.children}
          </div>
        )}
      </div>
    </header>
  );
}
