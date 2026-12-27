import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Account } from "../api";
import { Button } from "../base";
import { Meter } from "../base/meter";
import { Icon } from "../icons";
import { accountHref, billingOf, billingWord, ProviderMark, QuotaMissed, quotaMiss } from "../parts";
import type { Windows } from "../parts/hooks";
import { accountIdentities } from "../privacy";
import { strings } from "../strings";
import { clockText, shortDuration } from "../time";
import { providerAccountsHash } from "./accounts.helpers";
import { glanceOf, type Provider } from "./home.helpers";
import { type AccountTile, ROOMY_UP_TO, shownOf, unusedSoon } from "./homeAccounts";
import { keepHomePlace, leaveHomeAt, leftAt } from "./homeVisit";
import { SignInLinks } from "./notSignedIn";
import { ServingWords } from "./servingWords";

const t = strings("home.accounts", {
  title: "Quota left",
  lowest: "Lowest quota left",
  limits: "All limits",
  all: "All accounts",
  add: "Add an account",
  addShort: "Add",
  inUse: "In use",
  back: "back {when}",
  unknown: "Quota not known",
  reading: "Reading quota…",
  more: { one: "1 more account", other: "{count} more accounts" },
  unused:
    "{name} still has {left}% of its {window} limit, and it starts over in {duration}. What is left then is lost.",
});

const backText = (at: number, now: number) => t("back", { when: clockText(at, now) });

function wordOf(tile: AccountTile, windows: Windows | undefined): string {
  if (tile.status.group !== "serving") return tile.status.word;
  const billing = billingOf(tile.account);
  if (billing) return billingWord(billing);
  return t(windows?.state === "reading" ? "reading" : "unknown");
}

const isMeasured = (tile: AccountTile) => tile.status.group === "serving" || tile.status.group === "aside";

interface TileProps {
  tile: AccountTile;
  name: string;
  inUse: boolean;
  running: boolean;
  windows?: Windows;
  now: number;
}

const attrsOf = (props: TileProps) => ({
  href: accountHref(props.tile.account.id),
  "data-part": "home-account",
  "data-group": props.tile.status.group,
  "data-condition": props.tile.status.condition.kind,
  "data-running": props.running ? "" : undefined,
  "data-stale": quotaMiss(props.windows) ? "" : undefined,
});

const Name = (props: TileProps) => (
  <span class="ha-head">
    <span class="ha-name" title={props.name}>
      {props.name}
    </span>
    {props.inUse && (
      <span class="ha-live" title={t("inUse")}>
        <span class="sr-only">{t("inUse")}</span>
      </span>
    )}
  </span>
);

function Tile(props: TileProps & { roomy: boolean }) {
  const { tile, now } = props;
  const limits = !props.roomy && tile.tightest ? [tile.tightest] : tile.windows;
  return (
    <a class="ha-tile" {...attrsOf(props)}>
      <Name {...props} />
      {isMeasured(tile) && limits.length > 0 ? (
        <span class="ha-meters">
          {limits.map((w) => (
            <Meter key={w.seconds} stacked label={w.label} left={w.left} resetsAt={w.resetsAt} now={now} />
          ))}
        </span>
      ) : (
        <span class="ha-word">
          <span>{wordOf(tile, props.windows)}</span>
          {tile.back !== undefined && <span class="ha-when">{backText(tile.back, now)}</span>}
        </span>
      )}
      {props.windows?.checking && props.windows.state !== "reading" && (
        <span class="ha-word" role="status">
          {t("reading")}
        </span>
      )}
      <QuotaMissed
        miss={quotaMiss(props.windows)}
        now={now}
        ids={[...accountIdentities(tile.account), tile.account.id]}
      />
    </a>
  );
}

export function HomeServices(props: {
  providers: readonly Provider[];
  tiles: readonly AccountTile[];
  windows: ReadonlyMap<string, Windows>;
  name: (a: Account) => string;
  inUse: (a: Account) => boolean;
  running: (a: Account) => boolean;
  unsigned: readonly string[];
  now: number;
}) {
  const { tiles, now } = props;
  const box = useRef<HTMLElement>(null);
  useLayoutEffect(() => (box.current ? keepHomePlace(box.current) : undefined), []);
  const [expanded, expand] = useState(() => leftAt(globalThis.history?.state)?.expanded ?? false);
  const large = tiles.length > ROOMY_UP_TO;
  const roomy = !large || expanded;
  const title = t(roomy ? "title" : "lowest");
  const unused = unusedSoon(tiles, now);
  const needy = (provider: Provider) =>
    tiles.some((x) => (x.account.extension ?? "") === provider.extension && x.status.group === "needs");
  const providers = [...props.providers].sort((a, b) => Number(needy(b)) - Number(needy(a)));
  return (
    <section class="home-quota" data-part="home-quota" aria-label={title} ref={box}>
      <header class="home-section-head">
        <h2 class="home-section-title">{title}</h2>
        <span class="home-section-links">
          {large && (
            <Button size="small" pressed={expanded} onClick={() => expand(!expanded)}>
              {t("limits")}
            </Button>
          )}
          <a class="home-section-link" href="#/add-account" aria-label={t("add")}>
            <Icon name="plus" size={12} />
            <span class="hs-long">{t("add")}</span>
            <span class="hs-short">{t("addShort")}</span>
          </a>
          <a class="home-section-link" href="#/accounts">
            {t("all")}
            <Icon name="chevron" size={12} />
          </a>
        </span>
      </header>
      {unused && (
        <p class="ha-unused" data-part="home-unused">
          <Icon name="clock" size={14} />
          {t("unused", {
            name: props.name(unused.tile.account),
            left: unused.window.left,
            window: unused.window.label.toLowerCase(),
            duration: shortDuration((unused.resetsAt - now) / 1000),
          })}
        </p>
      )}
      <div
        class="hs-board"
        data-size={roomy ? "roomy" : "dense"}
        data-count={Math.min(props.providers.length, 3)}
      >
        {providers.map((provider) => {
          const glance = glanceOf(provider);
          const own = tiles.filter((x) => (x.account.extension ?? "") === provider.extension);
          const active = own.filter(
            (tile) =>
              tile.status.group === "serving" ||
              tile.status.group === "waiting" ||
              tile.status.group === "unchecked" ||
              tile.account.quota_only ||
              quotaMiss(props.windows.get(tile.account.id)),
          );
          const { shown, more } = expanded
            ? { shown: own, more: 0 }
            : shownOf(!roomy && active.length ? active : own, props.inUse);
          const href = providerAccountsHash(provider.extension);
          return (
            <div class="hs-card" key={provider.extension} data-state={glance.state}>
              <a
                class="hs-head"
                href={href}
                data-part="home-provider"
                data-provider={provider.extension}
                data-state={glance.state}
                onClick={(e) => leaveHomeAt(e.currentTarget, provider.extension, expanded)}
              >
                <ProviderMark extension={provider.extension} />
                <span class="hs-name">{provider.name}</span>
                <ServingWords glance={glance} now={now} />
              </a>
              <ul>
                {shown.map((tile) => (
                  <li key={tile.account.id}>
                    <Tile
                      roomy={roomy}
                      tile={tile}
                      name={props.name(tile.account)}
                      inUse={props.inUse(tile.account)}
                      running={props.running(tile.account)}
                      windows={props.windows.get(tile.account.id)}
                      now={now}
                    />
                  </li>
                ))}
              </ul>
              {more > 0 && (
                <a class="hs-more" href={href}>
                  {t("more", { count: more })}
                  <Icon name="chevron" size={12} />
                </a>
              )}
            </div>
          );
        })}
      </div>
      {props.unsigned.length > 0 && <SignInLinks services={props.unsigned} />}
    </section>
  );
}
