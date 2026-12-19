import type { ComponentChildren } from "preact";
import { useId } from "preact/hooks";
import { BrandMark } from "./brand";
import { Icon, type IconName } from "./icons";
import { strings } from "./strings";

const t = strings("sidebar", {
  navigation: "Main",
  search: "Search",
  searchTip: "Search pluxy ({keys})",
  statusTip: "{word} · {where} · {address}",
  statusTipNoAddress: "{word} · {where}",
});

export type CoreState = "running" | "down" | "stopped" | "unknown";

export interface CoreStatus {
  state: CoreState;
  word: string;
  where: string;
  address?: string;
  href?: string;
}

export interface NavLink {
  id: string;
  label: string;
  icon: IconName;
  mark?: string;
  href?: string;
  current?: boolean;
  tip?: string;
}

export interface SearchButton {
  open(by: "keyboard" | "pointer"): void;
  keys: string[];
  shortcut: string;
}

function Entry(props: { link: NavLink; icons: boolean }) {
  const { link } = props;
  const body = (
    <>
      {link.mark ? (
        <span class="icon sb-glyph" aria-hidden="true" data-mark={link.mark} />
      ) : (
        <Icon name={link.icon} />
      )}
      <span class="sb-label">{link.label}</span>
    </>
  );
  const tip =
    props.icons && link.tip
      ? `${link.label} · ${link.tip}`
      : (link.tip ?? (props.icons ? link.label : undefined));
  return (
    <li>
      {link.href !== undefined ? (
        <a
          href={link.href}
          class="sb-row"
          data-part="nav-item"
          data-place={link.id}
          aria-current={link.current ? "page" : undefined}
          title={tip}
        >
          {body}
        </a>
      ) : (
        <span class="sb-row" data-part="nav-item" data-place={link.id} aria-disabled="true" title={tip}>
          {body}
        </span>
      )}
    </li>
  );
}

function StatusRow(props: { status: CoreStatus; icons: boolean }) {
  const { status } = props;
  const says = `${status.word}, ${status.where}`;
  const tip = status.address
    ? t("statusTip", { word: status.word, where: status.where, address: status.address })
    : t("statusTipNoAddress", { word: status.word, where: status.where });
  const body = (
    <>
      <i class="sb-dot" aria-hidden="true" />
      <span class="sb-status-text">
        <b>{status.word}</b>
        <span>{status.where}</span>
      </span>
    </>
  );
  return (
    <div class="sb-status" data-part="status" data-state={status.state}>
      {status.href !== undefined ? (
        <a class="sb-row sb-status-row" href={status.href} aria-label={says} title={tip}>
          {body}
        </a>
      ) : (
        <div class="sb-row sb-status-row" role="status" aria-label={says} title={tip}>
          {body}
        </div>
      )}
    </div>
  );
}

export function Sidebar(props: {
  brand: string;
  home?: string;
  switcher?: ComponentChildren;
  search?: SearchButton;
  places: NavLink[];
  extensions: NavLink[];
  extensionsLabel: string;
  status?: CoreStatus;
  link?: CoreStatus;
  settings?: NavLink;
  icons: boolean;
}) {
  const groupId = useId();
  const choosable = props.places.some((p) => p.href !== undefined);
  const content = (
    <>
      <div class="sb-top">
        {props.home !== undefined ? (
          <a class="sb-brand" data-part="brand" href={props.home} title={props.brand}>
            <BrandMark />
            <span class="sb-label">{props.brand}</span>
          </a>
        ) : (
          <span class="sb-brand" data-part="brand" title={props.brand}>
            <BrandMark />
            <span class="sb-label">{props.brand}</span>
          </span>
        )}
        {props.switcher}
      </div>
      {props.search && (
        <button
          type="button"
          class="sb-row sb-search"
          data-part="search"
          aria-label={t("search")}
          aria-keyshortcuts={props.search.shortcut}
          title={t("searchTip", { keys: props.search.keys.join(" ") })}
          onClick={(e) => props.search?.open(e.detail === 0 ? "keyboard" : "pointer")}
        >
          <Icon name="search" />
          <span class="sb-label">{t("search")}</span>
          <kbd class="sb-keys">{props.search.keys.join(" ")}</kbd>
        </button>
      )}
      <div class="sb-scroll">
        <ul class="sb-list" data-part="places">
          {props.places.map((link) => (
            <Entry key={link.id} link={link} icons={props.icons} />
          ))}
        </ul>
        {props.extensions.length > 0 && (
          // biome-ignore lint/a11y/useSemanticElements: a fieldset groups form controls; this groups links
          <div class="sb-group" data-part="nav-group" role="group" aria-labelledby={groupId}>
            <span class="sb-group-label" id={groupId}>
              {props.extensionsLabel}
            </span>
            <ul class="sb-list">
              {props.extensions.map((link) => (
                <Entry key={link.id} link={link} icons={props.icons} />
              ))}
            </ul>
          </div>
        )}
      </div>
      <div class="sb-foot">
        {props.link && <StatusRow status={props.link} icons={props.icons} />}
        {props.status && <StatusRow status={props.status} icons={props.icons} />}
        {props.settings && (
          <ul class="sb-list">
            <Entry link={props.settings} icons={props.icons} />
          </ul>
        )}
      </div>
    </>
  );
  return choosable ? (
    <nav class="sb" data-part="nav" data-slot="sidebar" aria-label={t("navigation")}>
      {content}
    </nav>
  ) : (
    <div class="sb" data-part="nav-idle" data-slot="sidebar">
      {content}
    </div>
  );
}
