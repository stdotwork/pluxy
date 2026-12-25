import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { FrameContext, useFrameSlot, useHeadSlot, useMedia, useTabTrap } from "./appFrame";
import { Tabs } from "./base";
import { type Command, rank } from "./commands";
import { HostedContext } from "./hosted";
import { Icon } from "./icons";
import { groupLabel, type Nav, type Route, SETTINGS_GROUPS, settingsLabel } from "./nav";
import { RefreshContext, type RefreshHub } from "./refresh";
import { RefreshControl } from "./refreshControl";
import { RefreshNotice } from "./refreshNotice";
import { strings } from "./strings";
import { HeadContext } from "./ui";

const t = strings("settingsModal", {
  close: "Close settings",
  section: "Settings section, {section}",
  closeTip: "Close (Esc)",
  search: "Search settings",
  searchPlaceholder: "Search",
  results: "Settings found",
  none: "No setting matches that.",
  views: "{section} views",
  viewHeading: "{section}: {view}",
});

export const MAX_RESULTS = 12;
const PULSE_MS = 1300;
const FIND_FOR_MS = 3000;

const rowFirst = (c: Command) => (c.id.startsWith("row:") ? 0 : 1);

export function findSettings(query: string, commands: Command[]): Command[] {
  if (query.trim() === "") return [];
  return commands
    .map((c, at) => ({ c, at, r: rank(query, c) }))
    .filter((x): x is { c: Command; at: number; r: number } => x.r !== undefined)
    .sort((a, b) => a.r - b.r || rowFirst(a.c) - rowFirst(b.c) || a.at - b.at)
    .slice(0, MAX_RESULTS)
    .map((x) => x.c);
}

const TARGETS = ".setting-name, h2, h3, summary, legend";

function findTarget(root: HTMLElement, title: string): HTMLElement | undefined {
  const want = title.trim().toLowerCase();
  for (const el of root.querySelectorAll<HTMLElement>(TARGETS)) {
    if ((el.textContent ?? "").trim().toLowerCase() !== want) continue;
    return el.closest<HTMLElement>('[data-part="setting-row"], .setting-group, section') ?? el;
  }
  return undefined;
}

function usePulse(body: { current: HTMLElement | null }, target: string | undefined, key: string) {
  useEffect(() => {
    const root = body.current;
    if (!root || !target) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const show = (): boolean => {
      const el = findTarget(root, target);
      if (!el) return false;
      el.scrollIntoView?.({ block: "center" });
      el.dataset.pulse = "";
      timer = setTimeout(() => delete el.dataset.pulse, PULSE_MS);
      return true;
    };
    if (show()) return () => clearTimeout(timer);
    const watch = new MutationObserver(() => {
      if (show()) watch.disconnect();
    });
    watch.observe(root, { childList: true, subtree: true });
    const stop = setTimeout(() => watch.disconnect(), FIND_FOR_MS);
    return () => {
      watch.disconnect();
      clearTimeout(stop);
      clearTimeout(timer);
    };
  }, [body, target, key]);
}

export function SettingsModal(props: {
  nav: Nav;
  route: Extract<Route, { kind: "settings" }>;
  commands: Command[];
  onClose: () => void;
  extra?: ComponentChildren;
  end?: ComponentChildren;
  refresh: RefreshHub;
  children: ComponentChildren;
}) {
  const { nav, route } = props;
  const id = useId();
  const compact = useMedia("(max-width: 767.98px)");
  const [expanded, setExpanded] = useState(false);
  const picker = useRef<HTMLButtonElement>(null);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const [target, setTarget] = useState<{ title: string; n: number }>();
  const box = useRef<HTMLDivElement>(null);
  useTabTrap(box);
  const body = useRef<HTMLDivElement>(null);
  const pressed = useRef(false);
  const slot = useHeadSlot();
  const framed = useFrameSlot();

  const results = findSettings(query, props.commands);
  const at = Math.min(active, Math.max(0, results.length - 1));
  usePulse(body, target?.title, `${route.section.id}/${route.view.id}/${target?.n ?? 0}`);

  const focusTitle = () => box.current?.querySelector<HTMLElement>("h1")?.focus({ preventScroll: true });
  useLayoutEffect(focusTitle, []);

  useLayoutEffect(() => {
    setExpanded(false);
    if (document.activeElement === document.body) focusTitle();
  }, [compact, route.section.id, route.view.id]);

  useLayoutEffect(() => {
    if (expanded)
      box.current?.querySelector('.sm-link[aria-current="page"]')?.scrollIntoView({ block: "nearest" });
  }, [expanded]);

  const collapse = () => {
    setExpanded(false);
    picker.current?.focus();
  };

  const go = (c: Command) => {
    setQuery("");
    setActive(0);
    if (c.target) setTarget((old) => ({ title: c.target ?? "", n: (old?.n ?? 0) + 1 }));
    if (c.href) location.hash = c.href.slice(1);
  };

  const onFieldKey = (e: KeyboardEvent) => {
    if (e.isComposing) return;
    if (e.key === "Escape" && query !== "") {
      e.preventDefault();
      e.stopPropagation();
      setQuery("");
      return;
    }
    if (results.length === 0) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = (at + (e.key === "ArrowDown" ? 1 : -1) + results.length) % results.length;
      setActive(next);
      document.getElementById(`${id}-r${next}`)?.scrollIntoView({ block: "nearest" });
    } else if (e.key === "Enter") {
      e.preventDefault();
      const c = results[at];
      if (c) go(c);
    }
  };

  const onKey = (e: KeyboardEvent) => {
    if (e.key !== "Escape" || e.defaultPrevented) return;
    if (box.current?.querySelector('dialog[open], [data-part="popover"]')) return;
    e.preventDefault();
    if (expanded) collapse();
    else props.onClose();
  };

  const section = route.section;
  const view = route.view;
  const views = section.views;
  const heading =
    views.length > 1 && view.id !== ""
      ? t("viewHeading", { section: section.label, view: view.label })
      : undefined;
  const searching = query.trim() !== "";

  const title = (
    <h1 id={`${id}-title`} data-part="page-title" tabIndex={-1} aria-label={heading ?? section.label}>
      {compact ? (
        <button
          type="button"
          class="sm-picker"
          ref={picker}
          aria-label={t("section", { section: section.label })}
          aria-expanded={expanded}
          aria-controls={expanded ? `${id}-sections` : undefined}
          onClick={() => {
            setQuery("");
            setExpanded(!expanded);
          }}
        >
          <Icon name={section.icon} />
          <span>{section.label}</span>
          <Icon name="chevron" size={14} />
        </button>
      ) : (
        <>
          <Icon name={section.icon} />
          {section.label}
        </>
      )}
    </h1>
  );
  const refresh = <RefreshControl hub={props.refresh} short={compact} />;
  const close = (
    <button
      type="button"
      class="sm-close"
      aria-label={t("close")}
      title={t("closeTip")}
      onClick={props.onClose}
    >
      <Icon name="close" size={14} />
    </button>
  );
  const links = !searching && (!compact || expanded) && (
    <div class="sm-sections" id={`${id}-sections`}>
      {SETTINGS_GROUPS.map((group) => {
        const list = nav.sections.filter((s) => s.group === group);
        if (list.length === 0) return null;
        return (
          <div class="sm-group" key={group} data-group={group}>
            <h2 class="sm-group-label" id={`${id}-${group}`}>
              {groupLabel(group)}
            </h2>
            <ul class="sm-list" aria-labelledby={`${id}-${group}`}>
              {list.map((s) => (
                <li key={s.id}>
                  <a
                    class="sm-link"
                    data-part="settings-link"
                    href={`#/${s.address}`}
                    onClick={compact ? collapse : undefined}
                    aria-current={s.id === section.id ? "page" : undefined}
                  >
                    <Icon name={s.icon} />
                    <span>{s.label}</span>
                  </a>
                </li>
              ))}
            </ul>
          </div>
        );
      })}
    </div>
  );

  return (
    <div
      class="sm-backdrop"
      data-part="settings-backdrop"
      onPointerDown={(e) => {
        pressed.current = e.target === e.currentTarget;
      }}
      onPointerUp={(e) => {
        if (pressed.current && e.target === e.currentTarget) props.onClose();
        pressed.current = false;
      }}
    >
      <div
        ref={box}
        class="sm-modal"
        data-part="settings"
        role="dialog"
        aria-modal="true"
        aria-labelledby={`${id}-title`}
        onKeyDown={onKey}
      >
        <nav class="sm-nav" aria-label={settingsLabel()}>
          {compact && title}
          {compact && links}
          <label class="sm-search">
            <Icon name="search" size={14} />
            <input
              type="text"
              data-slot="input"
              role="combobox"
              aria-label={t("search")}
              aria-expanded={searching && results.length > 0}
              aria-controls={searching && results.length > 0 ? `${id}-results` : undefined}
              aria-activedescendant={searching && results[at] ? `${id}-r${at}` : undefined}
              aria-autocomplete="list"
              placeholder={t("searchPlaceholder")}
              autocomplete="off"
              spellcheck={false}
              value={query}
              onInput={(e) => {
                setExpanded(false);
                setQuery(e.currentTarget.value);
                setActive(0);
              }}
              onKeyDown={onFieldKey}
            />
          </label>
          {compact && refresh}
          {compact && close}
          {searching &&
            (results.length === 0 ? (
              <p class="sm-none" role="status">
                {t("none")}
              </p>
            ) : (
              <div class="sm-results" id={`${id}-results`} role="listbox" aria-label={t("results")}>
                {results.map((c, i) => (
                  // biome-ignore lint/a11y/useKeyWithClickEvents: the field holds focus and its keys move and choose
                  // biome-ignore lint/a11y/useFocusableInteractive: the field holds focus and names the active option
                  <div
                    key={c.id}
                    id={`${id}-r${i}`}
                    role="option"
                    class="sm-result"
                    data-part="settings-result"
                    aria-selected={i === at}
                    onPointerMove={() => i !== at && setActive(i)}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => go(c)}
                  >
                    <Icon name={c.icon} />
                    <span class="sm-result-text">
                      <span class="sm-result-title">{c.label}</span>
                      {c.hint && <span class="sm-result-where">{c.hint}</span>}
                    </span>
                  </div>
                ))}
              </div>
            ))}
          {!compact && links}
        </nav>
        <div class="sm-main">
          <header class="sm-head">
            {!compact && title}
            {views.length > 1 && (
              <Tabs
                label={t("views", { section: section.label })}
                choices={views.map((v) => ({ value: v.id, label: v.label }))}
                value={view.id}
                onChange={(next) => {
                  const v = views.find((x) => x.id === next);
                  if (v) location.hash = `#/${v.address}`;
                }}
              />
            )}
            <div class="sm-actions" data-part="header-actions">
              <slot.Actions />
            </div>
            {props.end}
            {!compact && refresh}
            {!compact && close}
          </header>
          <RefreshNotice hub={props.refresh} />
          <div class="sm-body" ref={body} data-pane data-section={section.id}>
            <HeadContext.Provider value={slot.head}>
              <FrameContext.Provider value={framed.slot}>
                <RefreshContext.Provider value={props.refresh}>
                  <HostedContext.Provider value={{ query: route.query }}>
                    {props.children}
                  </HostedContext.Provider>
                </RefreshContext.Provider>
              </FrameContext.Provider>
            </HeadContext.Provider>
            {props.extra}
          </div>
        </div>
      </div>
    </div>
  );
}
