import { poolMaths } from "../base/pool";
import { ProviderMark } from "../parts";
import { strings } from "../strings";
import {
  glanceOf,
  LOW_LEFT,
  type Provider,
  type ProviderGlance,
  type WindowGlance,
  windowGlance,
} from "./home.helpers";
import { acrossText, PaceChip, SplitMeter, whenText } from "./homeMeter";
import { OutBand } from "./homeOut";
import { colour, Plans, PoolFallback, poolWord, StandingBy, servingText, Watched } from "./homeQuota";
import { AccountDots } from "./homeRows";

const t = strings("home.cards", {
  left: "left",
  notRead: "Not read",
  week: { one: "1 request in 7 days", other: "{n} requests in 7 days" },
  failed: "{n} failed",
  noWeek: "No requests in 7 days",
});

const R = 42;
const CARD = '[data-part="home-provider"]';

function RingArc(props: { from: number; length: number; kind: "fill" | "back" }) {
  if (props.length <= 0) return null;
  return (
    <circle
      class="hc-arc"
      data-kind={props.kind}
      cx="50"
      cy="50"
      r={R}
      pathLength={100}
      stroke-dasharray={`${props.length} 100`}
      stroke-dashoffset={-props.from}
    />
  );
}

function Ring(props: { window: WindowGlance; now: number }) {
  const { window: w, now } = props;
  const left = w.left ?? 0;
  const known = w.left !== undefined;
  const back = !known
    ? 0
    : w.refill
      ? Math.min(100 - left, w.refill.gain)
      : w.resetsAt !== undefined
        ? 100 - left
        : 0;
  const paceAt = known ? poolMaths(w.members, now).paceAt : undefined;
  const angle = paceAt === undefined ? undefined : (paceAt / 100) * 360;
  return (
    <svg class="hc-ring" viewBox="0 0 100 100" aria-hidden="true" focusable="false">
      <circle class="hc-track" data-unread={known ? undefined : ""} cx="50" cy="50" r={R} />
      <g transform="rotate(-90 50 50)">
        <RingArc from={left} length={back} kind="back" />
        <RingArc from={0} length={left} kind="fill" />
      </g>
      {angle !== undefined && (
        <g transform={`rotate(${angle} 50 50)`}>
          <line class="hc-tick-cut" x1="50" y1="1.5" x2="50" y2="14.5" />
          <line class="hc-tick" x1="50" y1="2.5" x2="50" y2="13.5" />
        </g>
      )}
    </svg>
  );
}

function WindowRing(props: { window: WindowGlance; now: number }) {
  const { window: w, now } = props;
  const when = whenText(w, now);
  const across = acrossText(w);
  const unread = w.left === undefined;
  return (
    <div
      class="hc-win"
      data-part="home-window"
      data-low={w.left !== undefined && w.left <= LOW_LEFT ? "" : undefined}
      data-unread={unread ? "" : undefined}
    >
      <div class="hc-dial">
        <Ring window={w} now={now} />
        <div class="hc-dial-text">
          {unread ? (
            <span class="hc-unread">{t("notRead")}</span>
          ) : (
            <>
              <span class="hc-num num">{w.left}%</span>
              <span class="hc-left hm-win-left">{t("left")}</span>
            </>
          )}
        </div>
      </div>
      {w.members.length > 1 && (
        <SplitMeter label={w.label} members={w.members} now={now} size="thin" clear={CARD} />
      )}
      <div class="hc-win-text">
        <span class="hc-label hm-win-label">{w.label}</span>
        {across && !unread && <span class="hc-across num">{across}</span>}
        {when && (
          <span class="hc-when hm-win-when num" title={when.full}>
            {when.short}
          </span>
        )}
        {w.pace === "ahead" && <PaceChip />}
      </div>
    </div>
  );
}

function Week(props: { week?: { requests: number; failed: number } }) {
  const { week } = props;
  if (!week) return null;
  return (
    <span class="hc-week num">
      {week.requests === 0
        ? t("noWeek")
        : t("week", { count: week.requests, n: week.requests.toLocaleString() })}
      {week.failed > 0 && (
        <span class="hc-week-failed"> · {t("failed", { n: week.failed.toLocaleString() })}</span>
      )}
    </span>
  );
}

function Card(props: {
  glance: ProviderGlance;
  now: number;
  requests?: ReadonlyMap<string, number>;
  counted: boolean;
}) {
  const { glance: g, now } = props;
  const p = g.provider;
  const servingAccess = g.main[0]?.access;
  const counted = g.main.flatMap((x) => x.members);
  const planned = g.main.length === 1 ? (g.main[0]?.members ?? []) : [];
  const week = g.week ?? (props.counted ? { requests: 0, failed: 0 } : undefined);
  return (
    <section
      class="hc-card hq-provider"
      data-part="home-provider"
      data-state={g.state}
      data-out={p.out ? "" : undefined}
      aria-label={p.name}
      style={{ "--b-colour": colour(p.extension) }}
    >
      <header class="hc-head">
        <span class="hc-mark">
          <ProviderMark extension={p.extension || undefined} />
        </span>
        <div class="hc-id">
          <h3 class="hq-provider-name">{p.name}</h3>
          {planned.length > 0 && <Plans members={planned} />}
        </div>
        <div class="hc-count">
          <span class="hq-provider-count num">{servingText(g)}</span>
          <AccountDots members={counted} />
        </div>
      </header>
      <div class="hc-body">
        <OutBand glance={g} now={now} />
        {g.main.map((pool) => (
          <div key={pool.access} class="hc-pool" data-access={pool.access}>
            {g.main.length > 1 && (
              <p class="hc-pool-label">
                {poolWord(pool)} <Plans members={pool.members} />
              </p>
            )}
            {pool.windows.length > 0 && pool.members.some((m) => m.condition.group !== "off") ? (
              <div class="hc-wins" data-count={pool.windows.length}>
                {pool.windows.map((w) => (
                  <WindowRing key={w.seconds} window={windowGlance(w, now)} now={now} />
                ))}
              </div>
            ) : (
              <PoolFallback provider={p} pool={pool} requests={props.requests} />
            )}
          </div>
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
      {(week || g.aside.length > 0) && (
        <footer class="hc-foot">
          {g.aside.map((pool) => (
            <StandingBy key={pool.access} provider={p} pool={pool} serving={servingAccess} />
          ))}
          <Week week={week} />
        </footer>
      )}
    </section>
  );
}

export function ProviderCards(props: {
  providers: Provider[];
  now: number;
  requests?: ReadonlyMap<string, number>;
  week?: ReadonlyMap<string, { requests: number; failed: number }>;
}) {
  return (
    <div class="hc-grid">
      {props.providers.map((p) => (
        <Card
          key={p.extension}
          glance={glanceOf(p, props.now, props.week)}
          now={props.now}
          requests={props.requests}
          counted={props.week !== undefined}
        />
      ))}
    </div>
  );
}
