import { type Group, ProviderMark } from "../parts";
import { strings } from "../strings";
import { glanceOf, type Member, type Provider, type ProviderGlance, windowGlance } from "./home.helpers";
import { StatusShape, type Tone, WindowCell } from "./homeMeter";
import { OutBand } from "./homeOut";
import { colour, Plans, PoolFallback, poolWord, StandingBy, servingText, Watched } from "./homeQuota";

const t = strings("home.rows", {
  week: { one: "1 request in 7 days", other: "{n} requests in 7 days" },
  weekShort: "{n} · 7d",
  failedShort: "{n} failed",
});

const GROUP_TONE: Record<Group, Tone> = { serving: "good", waiting: "warn", needs: "bad", off: "muted" };

export function AccountDots(props: { members: Member[] }) {
  return (
    <span class="hr-dots" aria-hidden="true">
      {props.members.map((m) => (
        <span key={m.account.id} class="hr-dot" data-group={m.condition.group} title={m.name}>
          <StatusShape tone={GROUP_TONE[m.condition.group]} size={10} />
        </span>
      ))}
    </span>
  );
}

export function WeekLine(props: { week?: { requests: number; failed: number } }) {
  const { week } = props;
  if (!week) return null;
  return (
    <span class="hr-week num" title={t("week", { count: week.requests, n: week.requests.toLocaleString() })}>
      {t("weekShort", { n: week.requests.toLocaleString() })}
      {week.failed > 0 && (
        <span class="hr-week-failed"> · {t("failedShort", { n: week.failed.toLocaleString() })}</span>
      )}
    </span>
  );
}

function Row(props: { glance: ProviderGlance; now: number; requests?: ReadonlyMap<string, number> }) {
  const { glance: g, now } = props;
  const p = g.provider;
  const servingAccess = g.main[0]?.access;
  const counted = g.main.flatMap((x) => x.members);
  const planned = g.main.length === 1 ? (g.main[0]?.members ?? []) : [];
  return (
    <section
      class="hr-row hq-provider"
      data-part="home-provider"
      data-state={g.state}
      data-out={p.out ? "" : undefined}
      aria-label={p.name}
      style={{ "--b-colour": colour(p.extension) }}
    >
      <header class="hr-id">
        <span class="hr-mark">
          <ProviderMark extension={p.extension || undefined} />
        </span>
        <div class="hr-id-text">
          <h3 class="hq-provider-name">{p.name}</h3>
          {planned.length > 0 && <Plans members={planned} />}
        </div>
        <div class="hr-side">
          <span class="hr-count">
            <span class="hq-provider-count num">{servingText(g)}</span>
            <AccountDots members={counted} />
          </span>
          <WeekLine week={g.week} />
        </div>
      </header>
      <div class="hr-body">
        <OutBand glance={g} now={now} />
        {g.main.map((pool) => (
          <div key={pool.access} class="hr-pool" data-access={pool.access}>
            {g.main.length > 1 && (
              <p class="hr-pool-label">
                {poolWord(pool)} <Plans members={pool.members} />
              </p>
            )}
            {pool.windows.length > 0 && pool.members.some((m) => m.condition.group !== "off") ? (
              <div class="hr-wins" data-count={pool.windows.length}>
                {pool.windows.map((w) => (
                  <WindowCell
                    key={w.seconds}
                    window={windowGlance(w, now)}
                    now={now}
                    colour={colour(p.extension)}
                  />
                ))}
              </div>
            ) : (
              <PoolFallback provider={p} pool={pool} requests={props.requests} />
            )}
          </div>
        ))}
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

export function ProviderRows(props: {
  providers: Provider[];
  now: number;
  requests?: ReadonlyMap<string, number>;
  week?: ReadonlyMap<string, { requests: number; failed: number }>;
}) {
  return (
    <div class="hr-rows">
      {props.providers.map((p) => (
        <Row
          key={p.extension}
          glance={glanceOf(p, props.now, props.week)}
          now={props.now}
          requests={props.requests}
        />
      ))}
    </div>
  );
}
