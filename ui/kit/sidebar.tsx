import { type ComponentChildren, Fragment } from "preact";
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

export interface NavBadge {
  count: number;
  label: string;
  tone: "attention" | "quiet";
}

export interface NavLink {
  id: string;
  label: string;
  icon: IconName;
  mark?: string;
  href?: string;
  current?: boolean;
  tip?: string;
  badge?: NavBadge;
}

export interface SearchButton {
  open(by: "keyboard" | "pointer"): void;
  keys: string[];
  shortcut: string;
}

function Badge(props: { badge: NavBadge; id: string }) {
  const { badge } = props;
  return (
    <>
      <span class="sb-badge" data-part="nav-badge" data-tone={badge.tone} aria-hidden="true">
        {badge.count > 99 ? "99+" : badge.count}
      </span>
      <span class="sr-only" id={props.id}>
        {badge.label}
      </span>
    </>
  );
}

function Entry(props: { link: NavLink; icons: boolean }) {
  const { link } = props;
  const badgeId = useId();
  const badge = link.badge && link.badge.count > 0 ? link.badge : undefined;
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
  const tips = [props.icons ? link.label : undefined, link.tip, badge?.label].filter(Boolean);
  const tip = tips.length > 0 ? tips.join(" · ") : undefined;
  return (
    <li class="sb-item" data-badged={badge ? badge.tone : undefined}>
      {link.href !== undefined ? (
        <a
          href={link.href}
          class="sb-row"
          data-part="nav-item"
          data-place={link.id}
          aria-current={link.current ? "page" : undefined}
          aria-describedby={badge ? badgeId : undefined}
          title={tip}
        >
          {body}
        </a>
      ) : (
        <span class="sb-row" data-part="nav-item" data-place={link.id} aria-disabled="true" title={tip}>
          {body}
        </span>
      )}
      {badge && <Badge badge={badge} id={badgeId} />}
    </li>
  );
}

function StatusRow(props: { status: CoreStatus }) {
  const { status } = props;
  const says = `${status.word}, ${status.where}`;
  const tip = status.address
    ? t("statusTip", { word: status.word, where: status.where, address: status.address })
    : t("statusTipNoAddress", { word: status.word, where: status.where });
  const body = (
    <>
      <span class="sb-dot-box" aria-hidden="true">
        <i class="sb-dot" />
      </span>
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

function Brand(props: { brand: string; home?: string }) {
  const body = (
    <>
      <span class="sb-brand-tile">
        <BrandMark />
      </span>
      <span class="sb-label sb-brand-name">{props.brand}</span>
    </>
  );
  return props.home !== undefined ? (
    <a class="sb-brand" data-part="brand" href={props.home} title={props.brand}>
      {body}
    </a>
  ) : (
    <span class="sb-brand" data-part="brand" title={props.brand}>
      {body}
    </span>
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
      <div class="sb-top" data-switcher={props.switcher ? "" : undefined}>
        <Brand brand={props.brand} home={props.home} />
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
          <span class="sb-keys" aria-hidden="true">
            {props.search.keys.map((k, i) => (
              <Fragment key={k}>
                {i > 0 && " "}
                <kbd>{k}</kbd>
              </Fragment>
            ))}
          </span>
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
            <div class="sb-group-head">
              <span class="sb-group-label" id={groupId}>
                {props.extensionsLabel}
              </span>
              <i class="sb-group-rule" aria-hidden="true" />
            </div>
            <ul class="sb-list">
              {props.extensions.map((link) => (
                <Entry key={link.id} link={link} icons={props.icons} />
              ))}
            </ul>
          </div>
        )}
      </div>
      <div class="sb-foot">
        {props.link && <StatusRow status={props.link} />}
        {props.status && <StatusRow status={props.status} />}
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
