import { PlanPill } from "../base";
import { Icon } from "../icons";
import { accountHref, statusWord } from "../parts";
import { strings } from "../strings";
import { clockText, fullTime, shortDuration } from "../time";
import { type Member, type Outage, outageOf, type ProviderGlance } from "./home.helpers";
import { StatusShape } from "./homeMeter";

const t = strings("home.out", {
  label: "Not serving {provider} now",
  out: "Out",
  back: "back {when}",
  backIn: "in {duration}",
  backNow: "due back now",
  backUnknown: "back when its limit resets",
  carrying: { one: "{names} is carrying {provider}", other: "{names} are carrying {provider}" },
  nothing: "Nothing is serving {provider}",
  nothingUntil: "Nothing is serving {provider} until {when}",
  two: "{first} and {second}",
  many: { one: "{first} and 1 other", other: "{first} and {count} others" },
  more: { one: "1 more waiting", other: "{count} more waiting" },
});

const OUT_SHOWN = 3;

function namesOf(members: Member[]): string {
  const first = members[0]?.name ?? "";
  if (members.length <= 1) return first;
  if (members.length === 2) return t("two", { first, second: members[1]?.name ?? "" });
  return t("many", { first, count: members.length - 1 });
}

function When(props: { member: Member; now: number }) {
  const { member: m, now } = props;
  const until = m.condition.until;
  if (until === undefined)
    return m.condition.kind === "exhausted" ? <span class="ho-when">{t("backUnknown")}</span> : null;
  if (until <= now) return <span class="ho-when">{t("backNow")}</span>;
  return (
    <span class="ho-when num" title={fullTime(new Date(until))}>
      <span class="ho-when-at">{t("back", { when: clockText(until, now) })}</span>
      <span class="ho-when-in"> · {t("backIn", { duration: shortDuration((until - now) / 1000) })}</span>
    </span>
  );
}

function OutRow(props: { member: Member; now: number }) {
  const { member: m } = props;
  const word = m.condition.kind === "exhausted" ? t("out") : statusWord(m.account, m.condition);
  return (
    <li class="ho-row" data-part="home-out-account" data-kind={m.condition.kind}>
      <span class="ho-chip">
        <Icon name="clock" size={12} />
        {word}
      </span>
      <span class="ho-who">
        <a class="ho-name" href={accountHref(m.account.id)}>
          {m.name}
        </a>
        {m.plan && <PlanPill name={m.plan.name} step={m.plan.step} about={m.plan.about} />}
      </span>
      <When member={m} now={props.now} />
    </li>
  );
}

function carryText(outage: Outage, provider: string, now: number): string {
  if (outage.carriers.length > 0)
    return t("carrying", { count: outage.carriers.length, names: namesOf(outage.carriers), provider });
  if (outage.back !== undefined && outage.back > now)
    return t("nothingUntil", { provider, when: clockText(outage.back, now) });
  return t("nothing", { provider });
}

export function OutBand(props: { glance: ProviderGlance; now: number }) {
  const outage = outageOf(props.glance);
  if (!outage) return null;
  const { now } = props;
  const provider = props.glance.provider.name;
  const shown = outage.waiting.slice(0, OUT_SHOWN);
  const more = outage.waiting.length - shown.length;
  const carried = outage.carriers.length > 0;
  return (
    <div class="ho-band" data-part="home-out" data-carried={carried ? "" : undefined}>
      <ul class="ho-list" aria-label={t("label", { provider })}>
        {shown.map((m) => (
          <OutRow key={m.account.id} member={m} now={now} />
        ))}
      </ul>
      <p class="ho-carry" data-part="home-carry">
        <StatusShape tone={carried ? "good" : "bad"} size={10} />
        <span>{carryText(outage, provider, now)}</span>
        {more > 0 && (
          <a class="ho-more" href="#/accounts?show=waiting">
            {t("more", { count: more })}
          </a>
        )}
      </p>
    </div>
  );
}
