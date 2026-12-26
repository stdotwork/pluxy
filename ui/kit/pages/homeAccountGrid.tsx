import type { Account } from "../api";
import { Meter, resetWhen } from "../base/meter";
import { Ring } from "../charts";
import { Icon } from "../icons";
import { meterTone, useThresholds } from "../meter";
import { accountHref, billingOf, billingWord, ProviderMark, QuotaMissed, quotaMiss } from "../parts";
import type { Windows } from "../parts/hooks";
import { accountIdentities } from "../privacy";
import { strings } from "../strings";
import { clockText, shortDuration } from "../time";
import { type AccountTile, ROOMY_UP_TO, unusedSoon } from "./homeAccounts";
import { SignInLinks } from "./notSignedIn";

const t = strings("home.accounts", {
  title: "Accounts",
  all: "All accounts",
  order: "Least left first",
  add: "Add another account",
  inUse: "In use",
  percent: "{n}% left",
  back: "back {when}",
  resets: "resets {when}",
  unknown: "Quota not known",
  reading: "Reading quota…",
  unused:
    "{name} still has {left}% of its {window} limit, and it starts over in {duration}. What is left then is lost.",
});

const backText = (at: number, now: number) => t("back", { when: clockText(at, now) });

function When(props: { tile: AccountTile; now: number }) {
  const { tile, now } = props;
  if (tile.back !== undefined) return <span class="ha-when">{backText(tile.back, now)}</span>;
  const at = tile.tightest?.resetsAt;
  const window = tile.tightest?.label;
  if (at === undefined || at <= now) return <span class="ha-when">{window}</span>;
  return (
    <span class="ha-when" title={window}>
      <span class="ha-window">{window}</span> {t("resets", { when: resetWhen(at, now) })}
    </span>
  );
}

function wordOf(tile: AccountTile, windows: Windows | undefined): string {
  if (tile.status.group !== "serving") return tile.status.word;
  const billing = billingOf(tile.account);
  if (billing) return billingWord(billing);
  return t(windows?.state === "reading" ? "reading" : "unknown");
}

interface TileProps {
  tile: AccountTile;
  name: string;
  inUse: boolean;
  windows?: Windows;
  now: number;
}

const attrsOf = (props: TileProps) => ({
  href: accountHref(props.tile.account.id),
  "data-part": "home-account",
  "data-group": props.tile.status.group,
  "data-condition": props.tile.status.condition.kind,
  "data-stale": quotaMiss(props.windows) ? "" : undefined,
});

const InUse = () => (
  <span class="ha-live" title={t("inUse")}>
    <span class="sr-only">{t("inUse")}</span>
  </span>
);

function Roomy(props: TileProps) {
  const { tile, now } = props;
  const measured = tile.status.group === "serving" || tile.status.group === "aside";
  return (
    <a class="ha-tile" {...attrsOf(props)}>
      <span class="ha-head">
        <ProviderMark extension={tile.account.extension} size="small" />
        <span class="ha-name" title={props.name}>
          {props.name}
        </span>
        {props.inUse && <InUse />}
      </span>
      {measured && tile.windows.length > 0 ? (
        tile.windows.map((w) => (
          <Meter key={w.seconds} stacked label={w.label} left={w.left} resetsAt={w.resetsAt} now={now} />
        ))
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
  const measured = tile.status.group === "serving" || tile.status.group === "aside";
  const left = measured ? tile.tightest?.left : tile.status.group === "waiting" ? 0 : undefined;
  return (
    <a class="ha-tile" {...attrsOf(props)}>
      <Ring name={props.name} left={left} size={28}>
        <ProviderMark extension={tile.account.extension} size="small" />
      </Ring>
      <span class="ha-body">
        <span class="ha-head">
          <span class="ha-name" title={props.name}>
            {props.name}
          </span>
        </span>
        <span class="ha-end">
          <span class="ha-left" data-tone={left === undefined ? undefined : meterTone(left, thresholds)}>
            {measured && left !== undefined ? t("percent", { n: left }) : wordOf(tile, props.windows)}
          </span>
          {(measured ? left !== undefined : tile.back !== undefined) && <When tile={tile} now={now} />}
        </span>
      </span>
    </a>
  );
}

export function HomeAccountGrid(props: {
  tiles: AccountTile[];
  windows: ReadonlyMap<string, Windows>;
  name: (a: Account) => string;
  inUse: (a: Account) => boolean;
  unsigned: readonly string[];
  now: number;
}) {
  const { tiles, now } = props;
  const roomy = tiles.length <= ROOMY_UP_TO;
  const Tile = roomy ? Roomy : Dense;
  const unused = unusedSoon(tiles, now);
  return (
    <section class="home-quota" data-part="home-quota" aria-label={t("title")}>
      <header class="home-section-head">
        <h2 class="home-section-title">
          {t("title")}
          {tiles.length > 1 && <span class="home-section-note">{t("order")}</span>}
        </h2>
        <a class="home-section-link" href="#/accounts">
          {t("all")}
          <Icon name="chevron" size={12} />
        </a>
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
      <ul class="ha-grid" data-size={roomy ? "roomy" : "dense"}>
        {tiles.map((tile) => (
          <li key={tile.account.id}>
            <Tile
              tile={tile}
              name={props.name(tile.account)}
              inUse={props.inUse(tile.account)}
              windows={props.windows.get(tile.account.id)}
              now={now}
            />
          </li>
        ))}
        <li>
          <a class="ha-tile ha-add" href="#/add-account">
            <Icon name="plus" size={14} />
            {t("add")}
          </a>
        </li>
      </ul>
      {props.unsigned.length > 0 && <SignInLinks services={props.unsigned} />}
    </section>
  );
}
