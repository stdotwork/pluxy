import { type ComponentChildren, createContext, type Ref } from "preact";
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { PageHeader } from "./base";
import type { Crumb } from "./base/header";
import { BrandMark } from "./brand";
import type { IconName } from "./icons";
import { type CoreStatus, type NavLink, type SearchButton, Sidebar } from "./sidebar";
import { strings } from "./strings";
import type { ThemeState } from "./theme/state";
import { HeadContext, type HeadSlot } from "./ui";

const t = strings("appFrame", {
  skip: "Skip to main content",
  viewHeading: "{place}: {view}",
  resize: "Sidebar width",
  resizeTip: "Drag to resize, double-click to reset",
});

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
  freshness?: ComponentChildren;
  view?: ComponentChildren;
}

interface FrameSlot {
  set(frame: PageFrame | undefined): void;
}

const FrameContext = createContext<FrameSlot | undefined>(undefined);

export function usePageFrame(frame: PageFrame): void {
  const slot = useContext(FrameContext);
  useLayoutEffect(() => slot?.set(frame));
  useLayoutEffect(() => () => slot?.set(undefined), [slot]);
}

function useFrameSlot(): { slot: FrameSlot; frame: PageFrame | undefined } {
  const [frame, setFrame] = useState<PageFrame>();
  const slot = useMemo<FrameSlot>(() => ({ set: setFrame }), []);
  return { slot, frame };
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
  const narrow = useMedia(NARROW);
  const crowded = useMedia(CROWDED);
  const shown = narrow ? "rail" : themes.resolved.layout.nav;
  const icons = shown === "rail" || (shown === "top" && crowded);
  const resizable = shown === "sidebar";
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
  const covered = props.overlay !== undefined && props.overlay !== null && props.overlay !== false;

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
        <Sidebar
          brand={props.brand}
          home={props.home}
          switcher={props.switcher}
          search={props.search}
          places={props.places}
          extensions={props.extensions}
          extensionsLabel={props.extensionsLabel}
          status={props.status}
          link={props.link}
          settings={props.settings}
          icons={icons}
        />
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
            freshness={pageFrame?.freshness}
            controls={props.head.controls}
            view={pageFrame?.view}
            end={props.head.end}
            action={
              <div class="frame-actions" data-part="header-actions">
                <slot.Actions />
              </div>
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
      </div>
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
            <div class="content flow-content">{props.children}</div>
          </HeadContext.Provider>
        </main>
      </div>
      <div class="sr-only" data-part="page-announcer" aria-live="polite" aria-atomic="true">
        {props.announced}
      </div>
    </div>
  );
}
