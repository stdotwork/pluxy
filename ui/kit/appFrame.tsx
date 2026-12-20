import { type ComponentChildren, createContext, type Ref } from "preact";
import { useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { PageHeader } from "./base";
import type { Crumb } from "./base/header";
import { BrandMark } from "./brand";
import { Icon, type IconName } from "./icons";
import { type CoreStatus, type NavLink, type SearchButton, Sidebar, TabBar } from "./sidebar";
import { strings } from "./strings";
import type { ThemeState } from "./theme/state";
import { fullTime, relativeTime } from "./time";
import { HeadContext, type HeadSlot } from "./ui";

const t = strings("appFrame", {
  skip: "Skip to main content",
  viewHeading: "{place}: {view}",
  resize: "Sidebar width",
  resizeTip: "Drag to resize, double-click to reset",
  updated: "Updated {when}",
  moreActions: "More actions",
  menu: "Menu",
  closeMenu: "Close menu",
});

const TABBABLE =
  'a[href], button:not(:disabled), input:not(:disabled):not([type="hidden"]), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';

export function tabbables(root: HTMLElement): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(TABBABLE)].filter(
    (el) => !el.closest("[inert]") && el.getClientRects().length > 0,
  );
}

export function useTabTrap(box: { current: HTMLElement | null }) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const root = box.current;
      if (e.key !== "Tab" || e.defaultPrevented || !root) return;
      const list = tabbables(root);
      const first = list[0];
      const last = list[list.length - 1];
      const active = document.activeElement;
      const modal = active?.closest('dialog[open], [aria-modal="true"]');
      if (modal && modal !== root) return;
      const inside = active !== null && root.contains(active);
      const wrap = !first || !inside || active === root || (e.shiftKey ? active === first : active === last);
      if (!wrap) return;
      e.preventDefault();
      ((e.shiftKey ? last : first) ?? root).focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [box]);
}

const FRESH_TICK_MS = 30_000;

function useNow(on: boolean): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!on) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), FRESH_TICK_MS);
    return () => clearInterval(timer);
  }, [on]);
  return now;
}

export function frameFreshness(frame: PageFrame | undefined): ComponentChildren {
  if (!frame) return undefined;
  if (frame.freshness !== undefined && frame.freshness !== null && frame.freshness !== false)
    return frame.freshness;
  return frame.updated === undefined ? undefined : <UpdatedAt at={frame.updated} />;
}

function UpdatedAt(props: { at: number }) {
  const now = useNow(true);
  const at = new Date(props.at);
  return (
    <span title={fullTime(at)}>
      {t("updated", { when: relativeTime(at, Math.max(now, Date.now(), props.at)) })}
    </span>
  );
}

const WIDTH_KEY = "pluxy.sidebar-width";
const MIN_WIDTH = 208;
const ROOM_FOR_CONTENT = 640;
const KEY_STEP = 16;

export function clampWidth(width: number, viewport: number): number {
  const max = Math.max(MIN_WIDTH, viewport - ROOM_FOR_CONTENT);
  return Math.round(Math.min(max, Math.max(MIN_WIDTH, width)));
}

const viewport = (): number => (typeof innerWidth === "number" ? innerWidth : Number.POSITIVE_INFINITY);

function readWidth(): number | undefined {
  try {
    const n = Number(localStorage.getItem(WIDTH_KEY));
    return Number.isFinite(n) && n > 0 ? n : undefined;
  } catch {
    return undefined;
  }
}

function keepWidth(width: number | undefined) {
  try {
    if (width === undefined) localStorage.removeItem(WIDTH_KEY);
    else localStorage.setItem(WIDTH_KEY, String(width));
  } catch {}
}

function SidebarResize(props: {
  width: number | undefined;
  onWidth: (width: number | undefined) => void;
  sidebar: () => HTMLElement | null;
}) {
  const current = () => props.width ?? props.sidebar()?.getBoundingClientRect().width ?? MIN_WIDTH;
  const set = (width: number | undefined) => {
    const next = width === undefined ? undefined : clampWidth(width, viewport());
    props.onWidth(next);
    keepWidth(next);
  };
  return (
    // biome-ignore lint/a11y/useSemanticElements: an <hr> cannot take focus or be dragged; a focusable separator is the ARIA splitter pattern
    <div
      class="sb-resize"
      data-part="sidebar-resize"
      role="separator"
      aria-orientation="vertical"
      aria-label={t("resize")}
      aria-valuemin={MIN_WIDTH}
      aria-valuemax={clampWidth(Number.POSITIVE_INFINITY, viewport())}
      aria-valuenow={Math.round(current())}
      tabIndex={0}
      title={t("resizeTip")}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.preventDefault();
        const handle = e.currentTarget;
        const from = e.clientX;
        const start = current();
        handle.setPointerCapture(e.pointerId);
        handle.dataset.dragging = "";
        const move = (m: PointerEvent) => set(start + (m.clientX - from) * (document.dir === "rtl" ? -1 : 1));
        const up = () => {
          delete handle.dataset.dragging;
          handle.removeEventListener("pointermove", move);
          handle.removeEventListener("pointerup", up);
          handle.removeEventListener("pointercancel", up);
        };
        handle.addEventListener("pointermove", move);
        handle.addEventListener("pointerup", up);
        handle.addEventListener("pointercancel", up);
      }}
      onDblClick={() => set(undefined)}
      onKeyDown={(e) => {
        if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
          e.preventDefault();
          const grow = (e.key === "ArrowRight") !== (document.dir === "rtl");
          set(current() + (grow ? KEY_STEP : -KEY_STEP));
        } else if (e.key === "Home" || e.key === "Enter") {
          e.preventDefault();
          set(undefined);
        }
      }}
    />
  );
}

const PHONE = "(max-width: 639.98px)";
const NARROW = "(max-width: 819.98px)";
const CROWDED = "(max-width: 1099.98px)";

export function useMedia(query: string): boolean {
  const [on, setOn] = useState(() => typeof matchMedia === "function" && matchMedia(query).matches);
  useEffect(() => {
    if (typeof matchMedia !== "function") return;
    const media = matchMedia(query);
    const read = () => setOn(media.matches);
    read();
    media.addEventListener("change", read);
    return () => media.removeEventListener("change", read);
  }, [query]);
  return on;
}

export function actionsOutlet() {
  let given: ComponentChildren;
  let changed = () => {};
  return {
    set(next: ComponentChildren) {
      given = next;
      changed();
    },
    Out() {
      const [, bump] = useState(0);
      const drawn = useRef<ComponentChildren>(undefined);
      drawn.current = given;
      useLayoutEffect(() => {
        changed = () => bump((n) => n + 1);
        if (drawn.current !== given) changed();
        return () => {
          changed = () => {};
        };
      }, []);
      return <>{given}</>;
    },
  };
}

export function useHeadSlot(): {
  head: HeadSlot;
  title: string | undefined;
  Actions: () => ComponentChildren;
} {
  const [title, setTitle] = useState<string>();
  const [actions] = useState(actionsOutlet);
  const head = useMemo(() => ({ setTitle, setActions: actions.set }), [actions]);
  return { head, title, Actions: actions.Out };
}

export interface FrameHead {
  title: string;
  icon?: IconName;
  crumbs?: Crumb[];
  lead?: ComponentChildren;
  fixedTitle?: boolean;
  view?: string;
  controls?: ComponentChildren;
  end?: ComponentChildren;
}

export type PageWidth = "wide" | "reading" | "full";

export interface PageFrame {
  width?: PageWidth;
  updated?: number;
  freshness?: ComponentChildren;
  view?: ComponentChildren;
}

interface FrameSlot {
  set(frame: PageFrame | undefined): void;
}

export const FrameContext = createContext<FrameSlot | undefined>(undefined);

export function usePageFrame(frame: PageFrame): void {
  const slot = useContext(FrameContext);
  useLayoutEffect(() => slot?.set(frame));
  useLayoutEffect(() => () => slot?.set(undefined), [slot]);
}

export function useFrameSlot(): { slot: FrameSlot; frame: PageFrame | undefined } {
  const [frame, setFrame] = useState<PageFrame>();
  const slot = useMemo<FrameSlot>(() => ({ set: setFrame }), []);
  return { slot, frame };
}

function HeaderMenu(props: { id: string; phone: boolean; open: boolean; onOpen: (open: boolean) => void }) {
  const button = useRef<HTMLButtonElement>(null);
  const { open, onOpen } = props;
  useEffect(() => {
    if (!open) return;
    const panel = document.getElementById(props.id);
    tabbables(panel ?? document.body)[0]?.focus();
    const away = (e: PointerEvent) => {
      const at = e.target;
      if (at instanceof Node && (panel?.contains(at) || button.current?.contains(at))) return;
      onOpen(false);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      e.preventDefault();
      onOpen(false);
      button.current?.focus();
    };
    const chosen = (e: MouseEvent) => {
      const at = e.target instanceof Element ? e.target.closest("a, button") : null;
      if (!at || ["radio", "tab", "switch", "checkbox", "option"].includes(at.getAttribute("role") ?? ""))
        return;
      if (at.getAttribute("aria-haspopup") !== null) return;
      onOpen(false);
    };
    document.addEventListener("pointerdown", away, true);
    document.addEventListener("keydown", key);
    panel?.addEventListener("click", chosen);
    return () => {
      document.removeEventListener("pointerdown", away, true);
      document.removeEventListener("keydown", key);
      panel?.removeEventListener("click", chosen);
    };
  }, [open, onOpen, props.id]);
  if (!props.phone) return null;
  return (
    <button
      type="button"
      ref={button}
      class="frame-more"
      data-part="header-more"
      aria-label={t("moreActions")}
      title={t("moreActions")}
      aria-expanded={open}
      aria-controls={props.id}
      onClick={() => onOpen(!open)}
    >
      <Icon name="more" size={16} />
    </button>
  );
}

function NavSheet(props: { onClose: () => void; children: ComponentChildren }) {
  const box = useRef<HTMLDivElement>(null);
  const { onClose } = props;
  useTabTrap(box);
  useLayoutEffect(() => {
    const root = box.current;
    if (!root) return;
    const current = root.querySelector<HTMLElement>('[aria-current="page"]');
    (current ?? tabbables(root)[0] ?? root).focus({ preventScroll: true });
  }, []);
  useEffect(() => {
    const away = () => onClose();
    window.addEventListener("hashchange", away);
    return () => window.removeEventListener("hashchange", away);
  }, [onClose]);
  return (
    <div
      class="nav-sheet-backdrop"
      data-part="nav-sheet-backdrop"
      onPointerDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={box}
        class="nav-sheet"
        data-part="nav-sheet"
        role="dialog"
        aria-modal="true"
        aria-label={t("menu")}
        tabIndex={-1}
        onKeyDown={(e) => {
          if (e.key !== "Escape" || e.defaultPrevented) return;
          e.preventDefault();
          onClose();
        }}
      >
        {props.children}
        <button type="button" class="nav-sheet-close" aria-label={t("closeMenu")} onClick={onClose}>
          <Icon name="close" size={14} />
        </button>
      </div>
    </div>
  );
}

function useScrolled(pane: { current: HTMLElement | null }, page: string): boolean {
  const [scrolled, setScrolled] = useState(false);
  useEffect(() => {
    const el = pane.current;
    if (!el) return;
    const read = () => setScrolled(el.scrollTop > 2);
    read();
    el.addEventListener("scroll", read, { passive: true });
    return () => el.removeEventListener("scroll", read);
  }, [pane, page]);
  return scrolled;
}

export function AppFrame(props: {
  themes: ThemeState;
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
  head: FrameHead;
  page: string;
  width?: PageWidth;
  rootRef?: Ref<HTMLDivElement>;
  announced?: string;
  overlay?: ComponentChildren;
  notice?: ComponentChildren;
  children: ComponentChildren;
}) {
  const { themes } = props;
  const [, bump] = useState(0);
  useEffect(() => themes.subscribe(() => bump((n) => n + 1)), [themes]);
  const phone = useMedia(PHONE);
  const narrow = useMedia(NARROW);
  const crowded = useMedia(CROWDED);
  const shown = phone ? "phone" : narrow ? "rail" : themes.resolved.layout.nav;
  const icons = shown === "rail" || (shown === "top" && crowded);
  const resizable = shown === "sidebar";
  const [sheet, setSheet] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const moreButton = useRef<HTMLButtonElement>(null);
  const actionsId = useId();
  useEffect(() => {
    if (phone) return;
    setSheet(false);
    setMenuOpen(false);
  }, [phone]);
  useEffect(() => setMenuOpen(false), [props.page]);
  const closeSheet = useMemo(
    () => () => {
      setSheet(false);
      requestAnimationFrame(() => moreButton.current?.focus({ preventScroll: true }));
    },
    [],
  );
  const [width, setWidth] = useState(readWidth);
  const frame = useRef<HTMLDivElement>(null);
  const fitted = width === undefined ? undefined : clampWidth(width, viewport());

  const pane = useRef<HTMLElement>(null);
  const shownPage = useRef(props.page);
  useLayoutEffect(() => {
    if (shownPage.current === props.page) return;
    shownPage.current = props.page;
    pane.current?.scrollTo(0, 0);
  }, [props.page]);

  const slot = useHeadSlot();
  const framed = useFrameSlot();
  const scrolled = useScrolled(pane, props.page);
  const pageFrame = framed.frame;
  const pageWidth = pageFrame?.width ?? props.width ?? "wide";
  const title = props.head.fixedTitle ? props.head.title : (slot.title ?? props.head.title);
  const label = props.head.view ? t("viewHeading", { place: title, view: props.head.view }) : undefined;
  const overlaid = props.overlay !== undefined && props.overlay !== null && props.overlay !== false;
  const sheetShown = phone && sheet;
  const covered = overlaid || sheetShown;
  const sidebar = (inSheet: boolean) => (
    <Sidebar
      brand={props.brand}
      home={props.home}
      switcher={props.switcher}
      search={
        props.search && inSheet
          ? {
              ...props.search,
              open: (by) => {
                setSheet(false);
                props.search?.open(by);
              },
            }
          : props.search
      }
      places={props.places}
      extensions={props.extensions}
      extensionsLabel={props.extensionsLabel}
      status={props.status}
      link={props.link}
      settings={props.settings}
      icons={inSheet ? false : icons}
    />
  );

  return (
    <div
      class="shell"
      data-part="shell"
      data-frame={shown}
      data-icons={icons ? "" : undefined}
      ref={props.rootRef}
    >
      <div
        class="frame"
        ref={frame}
        inert={covered}
        aria-hidden={covered ? "true" : undefined}
        style={resizable && fitted !== undefined ? { "--px-size-nav": `${fitted}px` } : undefined}
      >
        <a
          class="skip-link"
          href={`#/${props.page}`}
          onClick={(e) => {
            e.preventDefault();
            pane.current?.focus();
          }}
        >
          {t("skip")}
        </a>
        {!phone && sidebar(false)}
        {resizable && (
          <SidebarResize
            width={fitted}
            onWidth={setWidth}
            sidebar={() => frame.current?.querySelector<HTMLElement>("[data-slot=sidebar]") ?? null}
          />
        )}
        <div class="frame-body" data-scrolled={scrolled ? "" : undefined}>
          <PageHeader
            title={title}
            icon={props.head.icon}
            crumbs={props.head.crumbs}
            lead={props.head.lead}
            titleLabel={label}
            focusable
            freshness={frameFreshness(pageFrame)}
            controls={props.head.controls}
            view={phone ? undefined : pageFrame?.view}
            end={props.head.end}
            action={
              <>
                <div
                  class={phone && menuOpen ? "frame-actions b-glass" : "frame-actions"}
                  id={actionsId}
                  data-part="header-actions"
                  data-open={phone && menuOpen ? "" : undefined}
                >
                  {phone && pageFrame?.view && (
                    <span class="b-header-view" data-part="header-view">
                      {pageFrame.view}
                    </span>
                  )}
                  <slot.Actions />
                </div>
                <HeaderMenu id={actionsId} phone={phone} open={phone && menuOpen} onOpen={setMenuOpen} />
              </>
            }
          />
          {props.notice}
          <main class="main" data-part="main" data-pane tabIndex={-1} ref={pane}>
            <HeadContext.Provider value={slot.head}>
              <FrameContext.Provider value={framed.slot}>
                <div class="content" data-part="content" data-width={pageWidth}>
                  {props.children}
                </div>
              </FrameContext.Provider>
            </HeadContext.Provider>
          </main>
        </div>
        {phone && (
          <TabBar
            places={props.places}
            extensions={props.extensions}
            settings={props.settings}
            more={{ open: sheetShown, onOpen: () => setSheet(true), ref: moreButton }}
          />
        )}
      </div>
      {sheetShown && <NavSheet onClose={closeSheet}>{sidebar(true)}</NavSheet>}
      {props.overlay}
      <div class="sr-only" data-part="page-announcer" aria-live="polite" aria-atomic="true">
        {props.announced}
      </div>
    </div>
  );
}

export function FlowFrame(props: {
  brand: string;
  end?: ComponentChildren;
  rootRef?: Ref<HTMLDivElement>;
  announced?: string;
  children: ComponentChildren;
}) {
  return (
    <div class="shell" data-part="shell" data-frame="flow" ref={props.rootRef}>
      <div class="flow" data-part="flow-frame">
        <header class="flow-bar">
          <span class="sb-brand" data-part="brand">
            <BrandMark />
            <span class="sb-label">{props.brand}</span>
          </span>
          {props.end && <div class="flow-bar-end">{props.end}</div>}
        </header>
        <main class="main flow-main" data-part="main" data-pane tabIndex={-1}>
          <HeadContext.Provider value={undefined}>
            <div class="content flow-content" data-width="reading">
              {props.children}
            </div>
          </HeadContext.Provider>
        </main>
      </div>
      <div class="sr-only" data-part="page-announcer" aria-live="polite" aria-atomic="true">
        {props.announced}
      </div>
    </div>
  );
}
