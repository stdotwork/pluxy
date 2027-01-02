import { type ComponentChildren, Fragment, type Ref } from "preact";
import { useId, useRef, useState } from "preact/hooks";
import { Popover } from "./base/popover";
import { BrandLockup, BrandMark } from "./brand";
import { Icon, type IconName } from "./icons";
import { usePrivacy } from "./privacy";
import { strings } from "./strings";

const t = strings("sidebar", {
  navigation: "Main",
  search: "Search",
  searchTip: "Search pluxy ({keys})",
  statusTip: "{word} · {where} · {address}",
  statusTipNoAddress: "{word} · {where}",
  more: "More",
  moreTip: "All places, settings and search",
  view: "Showing {view}. Change",
  views: "Views",
  thisDevice: "This device",
  homeView: "Your home",
  homeOf: "Your home, {name}",
  current: "Showing",
});

export const TAB_PLACES = ["home", "accounts", "devices", "usage", "requests"] as const;

export function TabBar(props: {
  places: NavLink[];
  extensions: NavLink[];
  settings?: NavLink;
  more: { open: boolean; onOpen: () => void; ref: Ref<HTMLButtonElement> };
}) {
  const tabs = TAB_PLACES.flatMap((id) => props.places.find((p) => p.id === id) ?? []);
  const elsewhere =
    !tabs.some((p) => p.current) &&
    [...props.places, ...props.extensions, ...(props.settings ? [props.settings] : [])].some(
      (p) => p.current,
    );
  const hidden = props.places.filter((p) => !tabs.includes(p));
  const waiting = hidden.find((p) => p.badge && p.badge.count > 0)?.badge;
  const id = useId();
  return (
    <nav class="tabbar" data-part="tabbar" aria-label={t("navigation")}>
      <ul class="tabbar-list">
        {tabs.map((link) => {
          const badge = link.badge && link.badge.count > 0 ? link.badge : undefined;
          return (
            <li key={link.id}>
              <a
                class="tabbar-item"
                href={link.href}
                data-place={link.id}
                aria-current={link.current ? "page" : undefined}
                aria-describedby={badge ? `${id}-${link.id}` : undefined}
              >
                <span class="tabbar-icon">
                  <Icon name={link.icon} size={20} />
                  {badge && <i class="tabbar-dot" data-tone={badge.tone} aria-hidden="true" />}
                </span>
                <span class="tabbar-label">{link.label}</span>
              </a>
              {badge && (
                <span class="sr-only" id={`${id}-${link.id}`}>
                  {badge.label}
                </span>
              )}
            </li>
          );
        })}
        <li>
          <button
            type="button"
            ref={props.more.ref}
            class="tabbar-item"
            data-part="tabbar-more"
            data-current={elsewhere ? "" : undefined}
            aria-haspopup="dialog"
            aria-expanded={props.more.open}
            aria-describedby={waiting ? `${id}-more` : undefined}
            title={t("moreTip")}
            onClick={props.more.onOpen}
          >
            <span class="tabbar-icon">
              <Icon name="grid" size={20} />
              {waiting && <i class="tabbar-dot" data-tone={waiting.tone} aria-hidden="true" />}
            </span>
            <span class="tabbar-label">{t("more")}</span>
          </button>
          {waiting && (
            <span class="sr-only" id={`${id}-more`}>
              {waiting.label}
            </span>
          )}
        </li>
      </ul>
    </nav>
  );
}

export type CoreState = "running" | "down" | "stopped" | "unknown";

export interface CoreStatus {
  state: CoreState;
  word: string;
  where: string;
  trouble?: string;
  address?: string;
  href?: string;
  home?: { id: string; name: string; panel: string };
}

export type Switcher = (link: CoreStatus | undefined) => ComponentChildren;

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
        <Icon name={link.icon} size={18} />
      )}
      <span class="sb-label">{link.label}</span>
      {!link.mark && link.tip && !props.icons && (
        <span class="sb-hint" aria-hidden="true" data-hint={link.tip} />
      )}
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
  const p = usePrivacy();
  const address = p.text(status.address, [status.home?.name]);
  const says = `${status.word}, ${status.where}`;
  const tip = address
    ? t("statusTip", { word: status.word, where: status.where, address })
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

function ViewSwitch(props: { home: { name: string; panel: string } }) {
  const p = usePrivacy();
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const close = () => {
    setOpen(false);
    anchor.current?.focus();
  };
  return (
    <>
      <button
        ref={anchor}
        type="button"
        class="sb-view"
        data-part="view-switch"
        aria-label={t("view", { view: t("thisDevice") })}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <Icon name="computer" size={14} />
        <span class="sb-view-name">{t("thisDevice")}</span>
        <Icon name="updown" size={12} />
      </button>
      <Popover anchor={anchor} open={open} onClose={close} label={t("views")}>
        <div class="sb-view-menu" data-part="view-menu">
          <span class="sb-view-item" aria-current="true">
            <Icon name="computer" size={14} />
            <span>{t("thisDevice")}</span>
            <Icon name="check" size={14} />
          </span>
          <a class="sb-view-item" href={props.home.panel} data-part="view-home">
            <Icon name="server" size={14} />
            <span>{t("homeOf", { name: p.id(props.home.name) })}</span>
            <Icon name="arrowUpRight" size={14} />
          </a>
        </div>
      </Popover>
    </>
  );
}

export function Brand(props: { brand: string; home?: string; compact?: boolean }) {
  const body =
    props.brand === "pluxy" && !props.compact ? (
      <BrandLockup label={props.brand} />
    ) : (
      <>
        <BrandMark />
        <span class="sb-label">{props.brand}</span>
      </>
    );
  return props.home !== undefined ? (
    <a class="sb-brand" data-part="brand" aria-label={props.brand} href={props.home} title={props.brand}>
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
  switcher?: Switcher;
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
  const switcher = props.switcher?.(props.link);
  const content = (
    <>
      <div class="sb-top" data-switcher={switcher || props.link?.home ? "" : undefined}>
        <Brand brand={props.brand} home={props.home} compact={props.icons} />
        {switcher ?? (props.link?.home && <ViewSwitch home={props.link.home} />)}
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
