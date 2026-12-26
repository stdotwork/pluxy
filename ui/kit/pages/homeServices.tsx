import { useLayoutEffect, useRef } from "preact/hooks";
import type { Account } from "../api";
import { Meter, resetWhen } from "../base/meter";
import { Icon } from "../icons";
import { meterTone, useThresholds } from "../meter";
import { accountHref, billingOf, billingWord, ProviderMark, QuotaMissed, quotaMiss } from "../parts";
import type { Windows } from "../parts/hooks";
import { accountIdentities } from "../privacy";
import { strings } from "../strings";
import { clockText, shortDuration } from "../time";
import { providerAccountsHash } from "./accounts.helpers";
import { glanceOf, type Provider } from "./home.helpers";
import { type AccountTile, ROOMY_UP_TO, shownOf, unusedSoon } from "./homeAccounts";
import { keepHomePlace, leaveHomeAt } from "./homeVisit";
import { SignInLinks } from "./notSignedIn";
import { ServingWords } from "./servingWords";

const t = strings("home.accounts", {
  title: "What is left",
  all: "All accounts",
  add: "Add an account",
  inUse: "In use",
  percent: "{n}%",
  left: "{window}: {n}% left",
  back: "back {when}",
  resets: "resets {when}",
  limit: "{window} limit",
  unknown: "Quota not known",
  reading: "Reading quota…",
  more: { one: "1 more account", other: "{count} more accounts" },
  unused:
    "{name} still has {left}% of its {window} limit, and it starts over in {duration}. What is left then is lost.",
});

const backText = (at: number, now: number) => t("back", { when: clockText(at, now) });

function When(props: { tile: AccountTile; now: number }) {
  const { tile, now } = props;
  if (tile.back !== undefined) return <span class="ha-when">{backText(tile.back, now)}</span>;
  const at = tile.tightest?.resetsAt;
  const window = tile.tightest?.label;
  return (
    <span class="ha-when" title={window}>
      {at !== undefined && at > now
        ? t("resets", { when: resetWhen(at, now) })
        : window && t("limit", { window })}
    </span>
  );
}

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

function Roomy(props: TileProps) {
  const { tile, now } = props;
  return (
    <a class="ha-tile" {...attrsOf(props)}>
      <Name {...props} />
      {isMeasured(tile) && tile.windows.length > 0 ? (
        <span class="ha-meters">
          {tile.windows.map((w) => (
            <Meter key={w.seconds} stacked label={w.label} left={w.left} resetsAt={w.resetsAt} now={now} />
          ))}
        </span>
      ) : (
        <span class="ha-word">
          <span>{wordOf(tile, props.windows)}</span>
          {tile.back !== undefined && <span>{backText(tile.back, now)}</span>}
        </span>
      )}
      <QuotaMissed miss={quotaMiss(props.windows)} now={now} ids={accountIdentities(tile.account)} />
    </a>
  );
}

function Dense(props: TileProps) {
  const thresholds = useThresholds();
  const { tile, now } = props;
  const measured = isMeasured(tile);
  const left = measured ? tile.tightest?.left : undefined;
  const tone = left === undefined ? undefined : (meterTone(left, thresholds) ?? "ok");
  return (
    <a class="ha-tile" {...attrsOf(props)}>
      <Name {...props} />
      {left !== undefined && (
        <span class="b-meter ha-bar" data-part="meter" data-tone={tone}>
          {/* biome-ignore lint/a11y/useSemanticElements: <meter> cannot be styled the same in every webview the app runs in */}
          <span
            class="b-meter-bar"
            role="meter"
            aria-label={t("left", { window: tile.tightest?.label ?? "", n: left })}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={left}
          >
            {left > 0 && <i style={{ width: `${left}%` }} />}
          </span>
        </span>
      )}
      <span class="ha-end">
        <span class="ha-left" data-tone={tone}>
          {left !== undefined ? t("percent", { n: left }) : wordOf(tile, props.windows)}
        </span>
        {(measured ? left !== undefined : tile.back !== undefined) && <When tile={tile} now={now} />}
      </span>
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
  const roomy = tiles.length <= ROOMY_UP_TO;
  const Tile = roomy ? Roomy : Dense;
  const unused = unusedSoon(tiles, now);
  const needy = (provider: Provider) =>
    tiles.some((x) => (x.account.extension ?? "") === provider.extension && x.status.group === "needs");
  const providers = [...props.providers].sort((a, b) => Number(needy(b)) - Number(needy(a)));
  return (
    <section class="home-quota" data-part="home-quota" aria-label={t("title")} ref={box}>
      <header class="home-section-head">
        <h2 class="home-section-title">{t("title")}</h2>
        <span class="home-section-links">
          <a class="home-section-link" href="#/add-account">
            <Icon name="plus" size={12} />
            {t("add")}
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
          const { shown, more } = shownOf(own, props.inUse);
          const href = providerAccountsHash(provider.extension);
          return (
            <div class="hs-card" key={provider.extension} data-state={glance.state}>
              <a
                class="hs-head"
                href={href}
                data-part="home-provider"
                data-provider={provider.extension}
                data-state={glance.state}
                onClick={(e) => leaveHomeAt(e.currentTarget, provider.extension)}
              >
                <ProviderMark extension={provider.extension} />
                <span class="hs-name">{provider.name}</span>
                <ServingWords glance={glance} now={now} />
              </a>
              <ul>
                {shown.map((tile) => (
                  <li key={tile.account.id}>
                    <Tile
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
