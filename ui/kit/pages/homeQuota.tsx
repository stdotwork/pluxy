import { clockText, LinkButton, Meter, PlanPill, TIER_STEPS } from "../base";
import { Icon } from "../icons";
import { ProviderMark, providerName } from "../parts";
import { strings } from "../strings";
import { providerAccountsHash } from "./accounts.helpers";
import { glanceOf, type Member, type Provider, type ProviderGlance, windowGlance } from "./home.helpers";

const t = strings("home.quota", {
  title: "Quota",
  accounts: "Accounts",
  servingOf: "{serving} of {total} serving",
  count: { one: "1 account", other: "{n} accounts" },
  outUntil: "Out until {when}",
  out: "Out",
  off: "Turned off",
  payPerUse: "Pay per use",
  quotaOnly: "Quota only",
  noLimits: "No limits reported",
  noAccount: "No account",
  signIn: "Sign in",
  signInTo: "Sign in to {provider}",
});

const rank = (m: Member) => (m.plan?.step ? TIER_STEPS.indexOf(m.plan.step) : TIER_STEPS.length);

function TopPlan(props: { members: Member[] }) {
  const top = props.members
    .filter((m) => m.plan && m.condition.group !== "off")
    .sort((a, b) => rank(a) - rank(b))[0]?.plan;
  return top ? <PlanPill name={top.name} step={top.step} about={top.about} /> : null;
}

function Meta(props: { glance: ProviderGlance }) {
  const g = props.glance;
  if (g.state === "watch") return <span class="hq-meta">{t("quotaOnly")}</span>;
  if (g.state === "off") return <span class="hq-meta">{t("off")}</span>;
  const total = g.counted;
  if (g.serving < total)
    return (
      <span class="hq-meta" data-short="">
        {t("servingOf", { serving: g.serving, total })}
      </span>
    );
  return <span class="hq-meta">{t("count", { count: total, n: total })}</span>;
}

function Windows(props: { glance: ProviderGlance; now: number }) {
  const { glance: g, now } = props;
  const pools = g.main.length > 0 ? g.main : g.watched;
  const pool = pools.find((p) => p.windows.length > 0);
  if (g.provider.out) {
    const back = g.provider.back;
    return (
      <span class="hq-windows">
        <Meter
          now={now}
          note={back !== undefined && back > now ? t("outUntil", { when: clockText(back, now) }) : t("out")}
          tone="danger"
          resetsAt={back}
        />
      </span>
    );
  }
  if (!pool) {
    const keys = pools.length > 0 && pools.every((p) => p.access === "key");
    return (
      <span class="hq-windows">
        <span class="hq-none">{keys ? t("payPerUse") : g.state === "off" ? "" : t("noLimits")}</span>
      </span>
    );
  }
  return (
    <span class="hq-windows">
      {pool.windows.map((w) => {
        const glance = windowGlance(w, now);
        return (
          <Meter
            key={w.seconds}
            label={w.label}
            left={glance.left}
            resetsAt={glance.resetsAt}
            runsOutAt={g.live ? glance.runsOutAt : undefined}
            now={now}
          />
        );
      })}
    </span>
  );
}

function ProviderRow(props: { glance: ProviderGlance; now: number }) {
  const g = props.glance;
  const members = [...g.main, ...g.watched].flatMap((p) => p.members);
  return (
    <li>
      <a
        class="hq-row"
        href={providerAccountsHash(g.provider.extension)}
        data-part="home-provider"
        data-provider={g.provider.extension}
        data-state={g.state}
      >
        <ProviderMark extension={g.provider.extension} />
        <span class="hq-id">
          <span class="hq-name">
            {g.provider.name}
            <TopPlan members={members} />
          </span>
          <Meta glance={g} />
        </span>
        <Windows glance={g} now={props.now} />
      </a>
    </li>
  );
}

function Unsigned(props: { id: string }) {
  const name = providerName(props.id);
  return (
    <li>
      <div class="hq-row" data-part="not-signed-in-row" data-extension={props.id} data-state="none">
        <ProviderMark extension={props.id} />
        <span class="hq-id">
          <span class="hq-name">{name}</span>
          <span class="hq-meta">{t("noAccount")}</span>
        </span>
        <span class="hq-windows">
          <span class="hq-action">
            <LinkButton
              size="small"
              href={`#/add-account?provider=${encodeURIComponent(props.id)}`}
              label={t("signInTo", { provider: name })}
            >
              {t("signIn")}
            </LinkButton>
          </span>
        </span>
      </div>
    </li>
  );
}

export function QuotaList(props: { providers: Provider[]; unsigned: readonly string[]; now: number }) {
  const glances = props.providers.map((p) => glanceOf(p, props.now));
  return (
    <section class="home-quota" data-part="home-quota" aria-label={t("title")}>
      <header class="home-section-head">
        <h2 class="home-section-title">{t("title")}</h2>
        <a class="home-section-link" href="#/accounts">
          {t("accounts")}
          <Icon name="chevron" size={12} />
        </a>
      </header>
      <ul class="hq-list">
        {glances.map((g) => (
          <ProviderRow key={g.provider.extension} glance={g} now={props.now} />
        ))}
        {props.unsigned.map((id) => (
          <Unsigned key={id} id={id} />
        ))}
      </ul>
    </section>
  );
}
