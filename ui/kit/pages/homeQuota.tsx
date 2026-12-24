import { useLayoutEffect, useRef } from "preact/hooks";
import type { Account } from "../api";
import { clockText, Meter } from "../base";
import { Icon } from "../icons";
import { billingWord, ProviderMark, QuotaMissed, quotaMiss } from "../parts";
import { strings } from "../strings";
import { providerAccountsHash } from "./accounts.helpers";
import { glanceOf, type Provider, type ProviderGlance, type Seat, type Seats, seatsOf } from "./home.helpers";
import { keepHomePlace, leaveHomeAt } from "./homeVisit";
import { SignInLinks } from "./notSignedIn";
import { ServingWords } from "./servingWords";
import { nextOf, placesOf, type Turns } from "./turns";

const t = strings("home.quota", {
  title: "Accounts",
  all: "All accounts",
  now: "In use",
  next: "Next",
  nextFor: "Next for {model}",
  back: "back {when}",
  unknown: "Quota not known",
  more: "{n} more",
  moreWith: "{more}: {parts}",
  restServing: "{n} serving",
  restOut: "{n} out",
  restUnchecked: "{n} not checked",
});

function SeatLine(props: { seat: Seat; model?: string; now: number }) {
  const { seat, now } = props;
  const { member } = seat;
  return (
    <span
      class="hq-seat"
      data-part="home-account"
      data-condition={member.condition.kind}
      data-turn={seat.turn}
      data-stale={quotaMiss(member.windows) ? "" : undefined}
    >
      <span class="hq-seat-head">
        <span class="hq-seat-name" title={member.name}>
          {member.name}
        </span>
        {seat.turn === "now" && (
          <span class="hq-turn" data-turn="now">
            {t("now")}
          </span>
        )}
        {seat.turn === "next" && (
          <span class="hq-turn" title={props.model && t("nextFor", { model: props.model })}>
            {t("next")}
          </span>
        )}
      </span>
      {seat.left !== undefined ? (
        <Meter stacked left={seat.left} resetsAt={seat.resetsAt} now={now} label={seat.label} />
      ) : (
        <span class="hq-word">
          {seat.word ?? (seat.access ? billingWord(seat.access) : t("unknown"))}
          {seat.back !== undefined && seat.back > now && (
            <span class="hq-back-time">{t("back", { when: clockText(seat.back, now) })}</span>
          )}
        </span>
      )}
      <QuotaMissed miss={quotaMiss(member.windows)} now={now} ids={[member.name]} />
    </span>
  );
}

function restWords(rest: NonNullable<Seats["rest"]>): string {
  const parts = [
    rest.serving > 0 && t("restServing", { n: rest.serving }),
    rest.waiting > 0 && t("restOut", { n: rest.waiting }),
    rest.unchecked > 0 && t("restUnchecked", { n: rest.unchecked }),
  ].filter((x) => x !== false);
  const more = t("more", { n: rest.count });
  return parts.length > 0 ? t("moreWith", { more, parts: parts.join(", ") }) : more;
}

function ProviderRow(props: {
  glance: ProviderGlance;
  turns?: Turns;
  inUse: (a: Account) => boolean;
  now: number;
}) {
  const { glance: g, turns, now } = props;
  const using = new Set(g.members.filter((m) => props.inUse(m.account)).map((m) => m.account.id));
  const seats = seatsOf(g, {
    places: placesOf(turns),
    next: nextOf(turns, (id) => using.has(id)),
    inUse: (a) => using.has(a.id),
  });
  return (
    <li>
      <a
        class="hq-row"
        href={providerAccountsHash(g.provider.extension)}
        data-part="home-provider"
        data-provider={g.provider.extension}
        data-state={g.state}
        onClick={(e) => leaveHomeAt(e.currentTarget, g.provider.extension)}
      >
        <ProviderMark extension={g.provider.extension} />
        <span class="hq-id">
          <span class="hq-name">{g.provider.name}</span>
          <ServingWords glance={g} now={now} />
        </span>
        <span class="hq-seats">
          {seats.shown.map((seat) => (
            <SeatLine key={seat.member.account.id} seat={seat} model={turns?.model} now={now} />
          ))}
          {seats.rest && <span class="hq-rest">{restWords(seats.rest)}</span>}
        </span>
      </a>
    </li>
  );
}

export function QuotaList(props: {
  providers: Provider[];
  unsigned: readonly string[];
  turns: ReadonlyMap<string, Turns>;
  inUse: (a: Account) => boolean;
  now: number;
}) {
  const list = useRef<HTMLUListElement>(null);
  useLayoutEffect(() => (list.current ? keepHomePlace(list.current) : undefined), []);
  return (
    <section class="home-quota" data-part="home-quota" aria-label={t("title")}>
      <header class="home-section-head">
        <h2 class="home-section-title">{t("title")}</h2>
        <a class="home-section-link" href="#/accounts">
          {t("all")}
          <Icon name="chevron" size={12} />
        </a>
      </header>
      <ul class="hq-list" ref={list}>
        {props.providers.map((provider) => (
          <ProviderRow
            key={provider.extension}
            glance={glanceOf(provider)}
            turns={props.turns.get(provider.extension)}
            inUse={props.inUse}
            now={props.now}
          />
        ))}
        {props.unsigned.length > 0 && (
          <li>
            <SignInLinks services={props.unsigned} />
          </li>
        )}
      </ul>
    </section>
  );
}
