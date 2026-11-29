import type { ComponentChildren, Ref } from "preact";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { PageHeader } from "./base";
import { type CoreStatus, type NavLink, type SearchButton, Sidebar } from "./sidebar";
import { strings } from "./strings";
import type { ThemeState } from "./theme/state";
import { HeadContext, type HeadSlot } from "./ui";

const t = strings("appFrame", {
  skip: "Skip to main content",
  viewHeading: "{place}: {view}",
});

const NARROW = "(max-width: 819.98px)";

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
  lead?: ComponentChildren;
  fixedTitle?: boolean;
  view?: string;
  controls?: ComponentChildren;
  end?: ComponentChildren;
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
  settings?: NavLink;
  head: FrameHead;
  page: string;
  rootRef?: Ref<HTMLDivElement>;
  announced?: string;
  overlay?: ComponentChildren;
  children: ComponentChildren;
}) {
  const { themes } = props;
  const [, bump] = useState(0);
  useEffect(() => themes.subscribe(() => bump((n) => n + 1)), [themes]);
  const narrow = useMedia(NARROW);
  const rail = narrow || themes.resolved.layout.nav === "rail";

  const pane = useRef<HTMLElement>(null);
  const shownPage = useRef(props.page);
  useLayoutEffect(() => {
    if (shownPage.current === props.page) return;
    shownPage.current = props.page;
    pane.current?.scrollTo(0, 0);
  }, [props.page]);

  const slot = useHeadSlot();
  const title = props.head.fixedTitle ? props.head.title : (slot.title ?? props.head.title);
  const label = props.head.view ? t("viewHeading", { place: title, view: props.head.view }) : undefined;
  const covered = props.overlay !== undefined && props.overlay !== null && props.overlay !== false;

  return (
    <div class="shell" data-part="shell" data-frame={rail ? "rail" : "sidebar"} ref={props.rootRef}>
      <div class="frame" inert={covered} aria-hidden={covered ? "true" : undefined}>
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
          settings={props.settings}
          icons={rail}
        />
        <div class="frame-body">
          <PageHeader
            title={title}
            lead={props.head.lead}
            titleLabel={label}
            focusable
            controls={
              props.head.controls || props.head.end ? (
                <>
                  {props.head.controls}
                  {props.head.end}
                </>
              ) : undefined
            }
            action={
              <div class="frame-actions" data-part="header-actions">
                <slot.Actions />
              </div>
            }
          />
          <main class="main" data-part="main" tabIndex={-1} ref={pane}>
            <HeadContext.Provider value={slot.head}>
              <div class="content">{props.children}</div>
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
            <span class="sb-mark" aria-hidden="true" />
            <span class="sb-label">{props.brand}</span>
          </span>
          {props.end && <div class="flow-bar-end">{props.end}</div>}
        </header>
        <main class="main flow-main" data-part="main" tabIndex={-1}>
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
