import type { Choice } from "../base";
import { clockText, PlanPill, poolMaths, resetText, StateChip, TIER_STEPS, WindowMeter } from "../base";
import { MeterKey, type PoolMember } from "../base/meter";
import { Icon } from "../icons";
import {
  accountHref,
  accountReason,
  type Group,
  ProviderMark,
  providerId,
  QuotaOnlyChip,
  quotaOnlyWord,
  statusWord,
} from "../parts";
import { strings } from "../strings";
import { daysFrom, formatTime, shortDuration } from "../time";
import { balanceLabel, isBalanceLimit } from "./account.helpers";
import { type Access, type Comeback, comebacks, type Member, type Pool, type Provider } from "./home.helpers";

const t = strings("home.quota", {
  byProvider: "By provider",
  byAccount: "By account",
  byTime: "By time",
  show: "Show quota",
  servingOf: "{serving} of {total} serving",
  subscriptions: { one: "Subscription", other: "Subscriptions" },
  keys: { one: "API key, paid per use", other: "API keys, paid per use" },
  others: { one: "Other account", other: "Other accounts" },
  keptAside: "Kept aside: {provider} requests use {serving}, never {kept}.",
  usesSubs: "your subscriptions",
  usesKeys: "your API keys",
  usesOther: "its other accounts",
  keptSub: { one: "this subscription", other: "these subscriptions" },
  keptKey: { one: "this key", other: "these keys" },
  keptOther: { one: "this account", other: "these accounts" },
  routing: "Change in Routing",
  noWindows: "{provider} reports no limits for these accounts.",
  requestsWeek: { one: "1 request in 7 days", other: "{n} requests in 7 days" },
  noRequestsWeek: "No requests in 7 days",
  allOff: "Every account here is turned off.",
  watched: {
    one: "Shown for its quota only: pluxy sends it no requests.",
    other: "Shown for their quota only: pluxy sends them no requests.",
  },
  leftOf: "{n}% of {window} left",
  acrossOne: "{n}% of {window} left",
  across: "{n}% of {window} left across {count}",
  backAt: "Back at {when}, in {duration}.",
  keptAsideShort: "Kept aside: requests use {serving}.",
  back: "Back {when}",
  backIn: "back in {duration}",
  more: { one: "and 1 more", other: "and {count} more" },
  today: "Today",
  tomorrow: "Tomorrow",
  isBack: { one: "{names} is back", other: "{names} are back" },
  resets: "{window} limit resets",
  resetsFor: "for {names}",
  andOne: "{first} and {second}",
  andOthers: { one: "{first} and 1 other", other: "{first} and {count} others" },
  gain: "+{n}%",
  gainTitle: "What {provider}'s {window} limit gets back, across its accounts",
  nothingComing: "Nothing to come back: every account has its full quota.",
  partialReadings: "Reported limits are full. Some quota readings are unavailable.",
  noResetTimes: "No account has said when its quota resets.",
  noReadings: "No account reports its quota, so pluxy cannot say when it comes back.",
  nowLeft: "{n}% left",
  nowPartial: "{n}% left across {count} of {total} accounts",
  left: "left",
  allOut: "All out",
  plansMore: "+{count}",
  resetsAt: "resets",
  resetsTitle: "This limit {when}",
});

export type QuotaView = "provider" | "account" | "time";

export const QUOTA_VIEWS: readonly QuotaView[] = ["provider", "account", "time"];

export const isQuotaView = (v: unknown): v is QuotaView => (QUOTA_VIEWS as readonly unknown[]).includes(v);

export const quotaViewLabel = () => t("show");

export const quotaViewChoices = (): Choice<QuotaView>[] => [
  { value: "provider", label: t("byProvider") },
  { value: "account", label: t("byAccount") },
  { value: "time", label: t("byTime") },
];

const colour = (extension: string) =>
  `var(--px-color-provider-${providerId(extension) || "none"}, var(--px-quota-fallback))`;

function accessWord(access: Access, count: number): string {
  if (access === "subscription") return t("subscriptions", { count });
  if (access === "key") return t("keys", { count });
  return t("others", { count });
}

function standsBy(serving: Access | undefined, kept: Access, provider: string, count: number): string {
  const uses = usesWord(serving);
  const aside =
    kept === "key"
      ? t("keptKey", { count })
      : kept === "subscription"
        ? t("keptSub", { count })
        : t("keptOther", { count });
  return t("keptAside", { provider, serving: uses, kept: aside });
}

function usesWord(serving: Access | undefined): string {
  return serving === "key" ? t("usesKeys") : serving === "other" ? t("usesOther") : t("usesSubs");
}

const PLANS_SHOWN = 4;

function Plans(props: { members: Member[] }) {
  const rank = (m: Member) => (m.plan?.step ? TIER_STEPS.indexOf(m.plan.step) : TIER_STEPS.length);
  const planned = props.members
    .filter((m) => m.plan && m.condition.group !== "off")
    .sort((a, b) => rank(a) - rank(b));
  if (planned.length === 0) return null;
  const shown = planned.slice(0, PLANS_SHOWN);
  return (
    <span class="hq-plans">
      {shown.map((m) =>
        m.plan ? (
          <PlanPill key={m.account.id} name={m.plan.name} step={m.plan.step} about={m.plan.about} />
        ) : null,
      )}
      {planned.length > PLANS_SHOWN && (
        <span class="hq-plans-more">{t("plansMore", { count: planned.length - PLANS_SHOWN })}</span>
      )}
    </span>
  );
}

function requestsLine(members: Member[], requests: ReadonlyMap<string, number>): string {
  const n = members.reduce((sum, m) => sum + (requests.get(m.account.id) ?? 0), 0);
  return n === 0 ? t("noRequestsWeek") : t("requestsWeek", { count: n, n: n.toLocaleString() });
}

function MainPool(props: {
  provider: Provider;
  pool: Pool;
  labelled: boolean;
  now: number;
  requests?: ReadonlyMap<string, number>;
}) {
  const { provider, pool, now } = props;
  const live = pool.members.filter((m) => m.condition.group !== "off");
  return (
    <div class="hq-pool" data-access={pool.access}>
      {props.labelled && (
        <p class="hq-pool-label">
          {accessWord(pool.access, pool.members.length)} <Plans members={pool.members} />
        </p>
      )}
      {live.length === 0 ? (
        <p class="hq-quiet">{t("allOff")}</p>
      ) : pool.windows.length > 0 ? (
        pool.windows.map((w) => (
          <WindowMeter
            key={w.seconds}
            label={w.label}
            source={{ kind: "pool", members: w.members }}
            now={now}
            colour={colour(provider.extension)}
          />
        ))
      ) : (
        <>
          <ul class="hq-names">
            {live.map((m) => (
              <li key={m.account.id} class="hq-name" data-group={m.condition.group}>
                <a href={accountHref(m.account.id)}>{m.name}</a>
                {m.plan && <PlanPill name={m.plan.name} step={m.plan.step} about={m.plan.about} />}
                {m.condition.group !== "serving" && (
                  <span class="hq-quiet">{statusWord(m.account, m.condition)}</span>
                )}
              </li>
            ))}
          </ul>
          {pool.access === "key" ? (
            props.requests && <p class="hq-quiet">{requestsLine(live, props.requests)}</p>
          ) : (
            <p class="hq-quiet">
              {t("noWindows", { provider: provider.name })}
              {props.requests && ` ${requestsLine(live, props.requests)}.`}
            </p>
          )}
        </>
      )}
    </div>
  );
}

function StandingBy(props: { provider: Provider; pool: Pool; serving?: Access }) {
  const { provider, pool } = props;
  return (
    <p class="hq-standby" data-part="home-standby">
      <span class="hq-standby-what">
        {accessWord(pool.access, pool.members.length)} <Plans members={pool.members} />
      </span>
      <span class="hq-quiet">
        {standsBy(props.serving, pool.access, provider.name, pool.members.length)}{" "}
        <a href="#/settings/routing">{t("routing")}</a>
      </span>
    </p>
  );
}

function ByProvider(props: { providers: Provider[]; now: number; requests?: ReadonlyMap<string, number> }) {
  return (
    <div class="hq-providers">
      <MeterKey />
      {props.providers.map((p) => {
        const main = p.pools.filter((x) => x.serves);
        const rest = p.pools.filter((x) => !x.serves && !x.quotaOnly);
        const watched = p.pools.filter((x) => x.quotaOnly);
        const all = p.pools.flatMap((x) => x.members);
        const counted = main.flatMap((x) => x.members);
        const serving = main.reduce((n, x) => n + x.serving, 0);
        const servingAccess = main[0]?.access;
        return (
          <section
            key={p.extension}
            class="hq-provider"
            data-part="home-provider"
            data-out={p.out ? "" : undefined}
            aria-label={p.name}
          >
            <header class="hq-provider-head">
              <ProviderMark extension={p.extension || undefined} />
              <h3 class="hq-provider-name">{p.name}</h3>
              {main.length === 1 && rest.length === 0 && watched.length === 0 && <Plans members={all} />}
              <span class="hq-provider-count">
                {main.length === 0 && watched.length > 0
                  ? quotaOnlyWord()
                  : counted.some((m) => m.condition.group !== "off")
                    ? t("servingOf", { serving, total: counted.length })
                    : t("allOff")}
              </span>
            </header>
            {main.map((pool) => (
              <MainPool
                key={pool.access}
                provider={p}
                pool={pool}
                labelled={main.length > 1 || rest.length > 0 || watched.length > 0}
                now={props.now}
                requests={props.requests}
              />
            ))}
            {rest.map((pool) => (
              <StandingBy key={pool.access} provider={p} pool={pool} serving={servingAccess} />
            ))}
            {watched.map((pool) => (
              <div key="quota-only" class="hq-pool" data-part="home-quota-only">
                <p class="hq-pool-label">{t("watched", { count: pool.members.length })}</p>
                <ul class="hq-cards">
                  {pool.members.map((member) => (
                    <AccountCard
                      key={member.account.id}
                      member={member}
                      pool={pool}
                      serving={servingAccess}
                      now={props.now}
                      requests={props.requests}
                    />
                  ))}
                </ul>
              </div>
            ))}
          </section>
        );
      })}
    </div>
  );
}

function MiniBar(props: { member: PoolMember; label: string; now: number }) {
  const { member, now } = props;
  const left = member.usedPercent === undefined ? undefined : Math.round(100 - member.usedPercent);
  return (
    <div class="hq-mini" data-low={left !== undefined && left <= 20 ? "" : undefined}>
      <span class="hq-mini-label">{props.label}</span>
      <span class="hq-mini-track" aria-hidden="true">
        {left !== undefined && left > 0 && <span class="hq-mini-fill" style={{ width: `${left}%` }} />}
      </span>
      <span class="hq-mini-left num">
        {left === undefined ? "—" : `${left}%`}
        {left !== undefined && <span class="hq-mini-word"> {t("left")}</span>}
      </span>
      {member.resetsAt !== undefined && member.resetsAt > now ? (
        <span class="hq-mini-reset" title={t("resetsTitle", { when: resetText(member.resetsAt, now) })}>
          <Icon name="refresh" size={11} />
          <span class="sr-only">{t("resetsAt")} </span>
          {clockText(member.resetsAt, now)}
        </span>
      ) : (
        <span class="hq-mini-reset" />
      )}
    </div>
  );
}

const ORDER: Record<Group, number> = { serving: 0, waiting: 1, needs: 2, off: 3 };

function leastLeft(m: Member, windows: Pool["windows"]): number {
  let least = Number.POSITIVE_INFINITY;
  for (const w of windows) {
    const pm = w.members.find((x) => x.id === m.account.id);
    if (pm?.usedPercent !== undefined) least = Math.min(least, 100 - pm.usedPercent);
  }
  return least;
}

function AccountCard(props: {
  member: Member;
  pool: Pool;
  serving?: Access;
  now: number;
  requests?: ReadonlyMap<string, number>;
}) {
  const { member: m, pool, now } = props;
  const group = m.condition.group;
  const until = m.condition.until;
  const reason =
    group === "waiting" && until !== undefined && until > now
      ? t("backAt", { when: clockText(until, now), duration: shortDuration((until - now) / 1000) })
      : accountReason(m.account, m.condition, now);
  const tone = group === "needs" ? "bad" : group === "waiting" ? "warn" : "muted";
  const bars = group === "serving" && !m.unchecked;
  const memberBars = pool.windows.flatMap((w) => {
    const pm = w.members.find((x) => x.id === m.account.id);
    return pm ? [{ window: w, member: pm }] : [];
  });
  const waitingBars =
    group === "waiting" && !m.unchecked && memberBars.some(({ member }) => member.usedPercent !== undefined);
  const balances =
    bars && m.windows?.state === "read"
      ? m.windows.limits.filter(isBalanceLimit).map((l) => ({ id: l.id, ...balanceLabel(l) }))
      : [];
  return (
    <li
      class="hq-card"
      data-part="home-account"
      data-group={group}
      data-standby={pool.serves ? undefined : ""}
      style={{ "--b-colour": colour(m.account.extension ?? "") }}
    >
      <a class="hq-card-head" href={accountHref(m.account.id)}>
        <span class="hq-card-name">{m.name}</span>
        {m.plan && <PlanPill name={m.plan.name} step={m.plan.step} about={m.plan.about} />}
        {pool.quotaOnly && <QuotaOnlyChip />}
      </a>
      {bars && memberBars.length > 0 ? (
        memberBars.map(({ window: w, member: pm }) => (
          <MiniBar key={w.seconds} member={pm} label={w.label} now={now} />
        ))
      ) : bars ? (
        !pool.quotaOnly && props.requests && <p class="hq-quiet">{requestsLine([m], props.requests)}</p>
      ) : (
        <>
          <div class="hq-card-state">
            <StateChip tone={tone}>{statusWord(m.account, m.condition)}</StateChip>
            {reason && <p class="hq-quiet">{reason}</p>}
          </div>
          {waitingBars &&
            memberBars.map(({ window: w, member: pm }) => (
              <MiniBar key={w.seconds} member={pm} label={w.label} now={now} />
            ))}
        </>
      )}
      {balances.map((b) => (
        <div key={b.id} class="hq-balance" data-part="home-balance">
          <span class="hq-balance-title">{b.title}</span>
          <span class="hq-balance-value">{b.value}</span>
        </div>
      ))}
      {!pool.serves && !pool.quotaOnly && (
        <p class="hq-quiet">{t("keptAsideShort", { serving: usesWord(props.serving) })}</p>
      )}
    </li>
  );
}

function ByAccount(props: { providers: Provider[]; now: number; requests?: ReadonlyMap<string, number> }) {
  return (
    <div class="hq-groups">
      {props.providers.map((p) => {
        const cards = p.pools
          .flatMap((pool) => pool.members.map((member) => ({ member, pool })))
          .sort(
            (a, b) =>
              Number(b.pool.serves) - Number(a.pool.serves) ||
              ORDER[a.member.condition.group] - ORDER[b.member.condition.group] ||
              leastLeft(a.member, a.pool.windows) - leastLeft(b.member, b.pool.windows),
          );
        const main = p.pools.find((x) => x.serves);
        const first = main?.windows[0];
        const maths = first ? poolMaths(first.members, props.now) : undefined;
        const live = maths?.segments.filter((x) => x.left !== undefined).length ?? 0;
        return (
          <section key={p.extension} class="hq-group" data-part="home-provider" aria-label={p.name}>
            <header class="hq-group-head">
              <ProviderMark extension={p.extension || undefined} size="small" />
              <h3 class="hq-group-name">{p.name}</h3>
              {first && maths?.left !== undefined && (
                <span class="hq-group-sum">
                  {live > 1
                    ? t("across", { n: maths.left, window: first.label.toLowerCase(), count: live })
                    : t("acrossOne", { n: maths.left, window: first.label.toLowerCase() })}
                </span>
              )}
            </header>
            <ul class="hq-cards">
              {cards.map(({ member, pool }) => (
                <AccountCard
                  key={member.account.id}
                  member={member}
                  pool={pool}
                  serving={p.pools.find((x) => x.serves)?.access}
                  now={props.now}
                  requests={props.requests}
                />
              ))}
            </ul>
          </section>
        );
      })}
    </div>
  );
}

const AGENDA_SHOWN = 8;

function dayHeading(at: number, now: number): string {
  const gap = daysFrom(at, now);
  if (gap <= 0) return t("today");
  if (gap === 1) return t("tomorrow");
  return formatTime(at, "longDay");
}

function namesOf(names: string[]): string {
  const first = names[0] ?? "";
  if (names.length === 1) return first;
  if (names.length === 2) return t("andOne", { first, second: names[1] ?? "" });
  return t("andOthers", { first, count: names.length - 1 });
}

function AgendaRow(props: { item: Comeback; now: number }) {
  const { item, now } = props;
  const time = formatTime(item.at, "clock");
  return (
    <li class="hq-agenda-row" data-what={item.what}>
      <time class="hq-agenda-time num" dateTime={new Date(item.at).toISOString()}>
        {time}
      </time>
      <ProviderMark extension={item.extension || undefined} size="small" />
      <span class="hq-agenda-text">
        {item.what === "back" ? (
          <span class="hq-agenda-main">
            {t("isBack", { count: item.names.length, names: namesOf(item.names) })}
          </span>
        ) : (
          <>
            <span class="hq-agenda-main">{t("resets", { window: item.window ?? "" })}</span>{" "}
            <span class="hq-quiet">{t("resetsFor", { names: namesOf(item.names) })}</span>
          </>
        )}
        <span class="hq-quiet"> · {item.provider}</span>
      </span>
      <span class="hq-agenda-aside">
        {item.gain !== undefined && Math.round(item.gain) > 0 ? (
          <span
            class="hq-gain num"
            title={t("gainTitle", { provider: item.provider, window: (item.window ?? "").toLowerCase() })}
          >
            {t("gain", { n: Math.round(item.gain) })}
          </span>
        ) : (
          <span class="hq-quiet num">{t("backIn", { duration: shortDuration((item.at - now) / 1000) })}</span>
        )}
      </span>
    </li>
  );
}

function NowStrip(props: { providers: Provider[]; now: number }) {
  return (
    <ul class="hq-now">
      {props.providers.map((p) => {
        const main = p.pools.find((x) => x.serves);
        const first = main?.windows[0];
        const members = first?.members ?? [];
        const left = poolMaths(members, props.now).left;
        const count = members.filter((m) => m.usedPercent !== undefined).length;
        const remaining = count === members.length ? "nowLeft" : "nowPartial";
        return (
          <li key={p.extension} class="hq-now-item" data-out={p.out ? "" : undefined}>
            <ProviderMark extension={p.extension || undefined} size="small" />
            <span class="hq-now-name">{p.name}</span>
            <span class="hq-now-left num">
              {p.out
                ? t("allOut")
                : left !== undefined
                  ? t(remaining, { n: left, count, total: members.length })
                  : ""}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

function quietAgenda(
  providers: Provider[],
): "noReadings" | "noResetTimes" | "partialReadings" | "nothingComing" {
  const pools = providers.flatMap((p) => p.pools.filter((pool) => pool.serves || pool.quotaOnly));
  const members = pools.flatMap((pool) => pool.windows.flatMap((w) => w.members));
  const read = members.filter((m) => m.usedPercent !== undefined);
  if (read.length === 0) return "noReadings";
  if (read.some((m) => (m.usedPercent ?? 0) > 0)) return "noResetTimes";
  const missingPool = pools.some(
    (p) => !p.windows.length && p.members.some((m) => m.condition.group !== "off"),
  );
  return missingPool || read.length < members.length ? "partialReadings" : "nothingComing";
}

function ByTime(props: { providers: Provider[]; now: number }) {
  const items = comebacks(props.providers, props.now);
  const shown = items.slice(0, AGENDA_SHOWN);
  const days: { heading: string; items: Comeback[] }[] = [];
  for (const item of shown) {
    const heading = dayHeading(item.at, props.now);
    const last = days[days.length - 1];
    if (last && last.heading === heading) last.items.push(item);
    else days.push({ heading, items: [item] });
  }
  return (
    <div class="hq-time">
      <NowStrip providers={props.providers} now={props.now} />
      {days.length === 0 ? (
        <p class="hq-quiet">{t(quietAgenda(props.providers))}</p>
      ) : (
        days.map((d) => (
          <section key={d.heading} class="hq-agenda" aria-label={d.heading}>
            <h3 class="hq-agenda-day">{d.heading}</h3>
            <ol class="hq-agenda-list">
              {d.items.map((item) => (
                <AgendaRow
                  key={`${item.what}${item.extension}${item.at}${item.names.join()}`}
                  item={item}
                  now={props.now}
                />
              ))}
            </ol>
          </section>
        ))
      )}
      {items.length > AGENDA_SHOWN && (
        <p class="hq-quiet">{t("more", { count: items.length - AGENDA_SHOWN })}</p>
      )}
    </div>
  );
}

export function QuotaGlance(props: {
  view: QuotaView;
  providers: Provider[];
  now: number;
  requests?: ReadonlyMap<string, number>;
}) {
  switch (props.view) {
    case "provider":
      return <ByProvider providers={props.providers} now={props.now} requests={props.requests} />;
    case "account":
      return <ByAccount providers={props.providers} now={props.now} requests={props.requests} />;
    case "time":
      return <ByTime providers={props.providers} now={props.now} />;
    default: {
      const _exhaustive: never = props.view;
      return _exhaustive;
    }
  }
}
