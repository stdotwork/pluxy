import { type ComponentChildren, createContext, type Ref } from "preact";
import { useCallback, useContext, useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { type Api, problem } from "./api";
import type { Toasts } from "./base/toasts";
import type { Mismatch } from "./compat";
import type { EventHub, EventSignal } from "./events";
import type { Host, Reply } from "./host";
import type { PrivacyState } from "./privacy";
import type { ReadName } from "./reads";
import { useFollowing, useTurnedSource } from "./refresh";
import { strings } from "./strings";
import type { Layout } from "./theme/contract";
import type { ThemeState } from "./theme/state";

export { stateText } from "./states";
export { shortDuration, Time, when, whenText } from "./time";

const t = strings("kit", {
  confirm: "Yes, {action}",
  cancel: "Cancel",
  details: "Details: {title}",
  closeDetails: "Close details",
  clearFilters: "Clear filters",
});

export interface Kit {
  host: Host;
  api: Api;
  themes: ThemeState;
  privacy: PrivacyState;
  unauthorized(): void;
  extensionsChanged(): void;
  setupFirstRun?(first: boolean): void;
  setupFinished?(): void;
  toasts?: Toasts;
  events?: EventHub;
  mismatch?: Mismatch;
}

export const KitContext = createContext<Kit | null>(null);

interface Computer {
  label: string;
  where: string;
  linked: boolean;
  homeAway?: boolean;
  reports?: { device: string; panel: string; action?: (route: string, label: string) => ComponentChildren };
}

export const ComputerContext = createContext<Computer | undefined>(undefined);

export function useComputer() {
  return useContext(ComputerContext);
}

export function useKit(): Kit {
  const kit = useContext(KitContext);
  if (!kit) throw new Error("useKit outside the kit's shell");
  return kit;
}

export function useThemeState(): ThemeState {
  const { themes } = useKit();
  const [, bump] = useState(0);
  useEffect(() => themes.subscribe(() => bump((n) => n + 1)), [themes]);
  return themes;
}

export function useLayout(): Layout {
  return useThemeState().resolved.layout;
}

export type Loaded<T> = LoadState<T> & { reload(): void };

type LoadState<T> = { loading: boolean; at?: number; what?: ReadName } & (
  | { phase: "loading"; data?: undefined; error?: undefined }
  | { phase: "ready"; data?: T; error?: undefined }
  | { phase: "failed"; data?: T; error: string }
);

export function useLoad<T>(what: ReadName, load: () => Promise<Reply<T>>): Loaded<T> {
  const { unauthorized } = useKit();
  const [state, setState] = useState<LoadState<T>>({ phase: "loading", loading: true });
  const { turn, next, settle } = useTurnedSource(what, state.at);
  const loadRef = useRef(load);
  loadRef.current = load;
  useEffect(() => {
    let live = true;
    setState((s) => ({ ...s, loading: true }));
    loadRef.current().then((r) => {
      if (!live) return;
      if (r.status === 401) return unauthorized();
      const error = problem(r);
      setState((s) =>
        error === undefined
          ? { phase: "ready", data: r.body, loading: false, at: Date.now() }
          : { phase: "failed", data: s.data, error, loading: false, at: s.at },
      );
      settle(turn, error === undefined);
    });
    return () => {
      live = false;
    };
  }, [turn, unauthorized, settle]);
  const reload = useCallback(() => void next(), [next]);
  return { ...state, what, reload };
}

export function useCoreEvents(
  types: readonly string[],
  handler: (signal: EventSignal) => void,
  marksLive = true,
): boolean {
  const { events } = useKit();
  const handlerRef = useRef(handler);
  handlerRef.current = handler;
  const key = types.join(",");
  const [following, setFollowing] = useState(false);
  useEffect(() => {
    setFollowing(false);
    return events?.subscribe(
      key === "" ? [] : key.split(","),
      (signal) => handlerRef.current(signal),
      setFollowing,
    );
  }, [events, key]);
  useFollowing(following && marksLive);
  return following;
}

export function usePref<V extends string>(
  name: string,
  valid: (v: unknown) => v is V,
  fallback: V,
): [V, (v: V) => void] {
  const { host } = useKit();
  const [value, setValue] = useState<V>(() => {
    const saved = host.prefs.get(name);
    return valid(saved) ? saved : fallback;
  });
  const set = (v: V) => {
    setValue(v);
    host.prefs.set(name, v === fallback ? null : v);
  };
  return [value, set];
}

export function usePoll(tick: () => unknown, ms: number, active = true): void {
  const tickRef = useRef(tick);
  tickRef.current = tick;
  useEffect(() => {
    if (!active || ms <= 0) return;
    let live = true;
    let running = false;
    let last = Date.now();
    const run = () => {
      if (!live || running || document.visibilityState !== "visible") return;
      last = Date.now();
      running = true;
      const done = () => {
        running = false;
      };
      try {
        const result = tickRef.current();
        if (result && typeof (result as PromiseLike<unknown>).then === "function") {
          (result as PromiseLike<unknown>).then(done, done);
        } else {
          running = false;
        }
      } catch (err) {
        running = false;
        throw err;
      }
    };
    let timer = setInterval(run, ms);
    const shown = () => {
      if (document.visibilityState === "visible" && !running && Date.now() - last >= ms) {
        clearInterval(timer);
        timer = setInterval(run, ms);
        run();
      }
    };
    document.addEventListener("visibilitychange", shown);
    return () => {
      live = false;
      clearInterval(timer);
      document.removeEventListener("visibilitychange", shown);
    };
  }, [ms, active]);
}

export function useAction(done: () => void) {
  const { unauthorized } = useKit();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const running = useRef(false);
  const run = async (call: () => Promise<Reply<unknown>>) => {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    setError(undefined);
    const r = await call();
    running.current = false;
    setBusy(false);
    if (r.status === 401) return unauthorized();
    const p = problem(r);
    if (p) setError(p);
    else done();
  };
  return { busy, error, run };
}

type Variant = "primary" | "quiet" | "ghost" | "danger";

const COPIED_MS = 2000;

export type CopyOutcome = "copied" | "failed";

function copyWithoutSecureContext(value: string): boolean {
  if (typeof document === "undefined") return false;
  const before = document.activeElement;
  const area = document.createElement("textarea");
  try {
    area.value = value;
    area.setAttribute("readonly", "");
    area.setAttribute("aria-hidden", "true");
    area.setAttribute("tabindex", "-1");
    Object.assign(area.style, {
      position: "fixed",
      top: "0",
      left: "0",
      width: "1px",
      height: "1px",
      opacity: "0",
      pointerEvents: "none",
    });
    document.body.appendChild(area);
    area.select();
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    area.remove();
    if (before instanceof HTMLElement && before !== document.body) before.focus({ preventScroll: true });
  }
}

export async function copyText(value: string, current = () => true): Promise<CopyOutcome> {
  try {
    await navigator.clipboard.writeText(value);
    return "copied";
  } catch {
    return current() && copyWithoutSecureContext(value) ? "copied" : "failed";
  }
}

export function useCopy(
  value: string,
  showsMs = COPIED_MS,
): { state?: CopyOutcome; copy: () => Promise<CopyOutcome | undefined> } {
  const [state, setState] = useState<CopyOutcome>();
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const attempt = useRef(0);
  useLayoutEffect(() => {
    setState(undefined);
    return () => {
      attempt.current++;
      clearTimeout(timer.current);
    };
  }, [value]);
  const copy = useCallback(async () => {
    const id = ++attempt.current;
    const current = () => attempt.current === id;
    const next = await copyText(value, current);
    if (!current()) return undefined;
    clearTimeout(timer.current);
    setState(next);
    if (next === "copied") timer.current = setTimeout(() => setState(undefined), showsMs);
    return next;
  }, [value, showsMs]);
  return { state, copy };
}

export const BUSY_SHOWS_AFTER_MS = 150;

export function Button(props: {
  variant?: Variant;
  onClick?: () => unknown;
  busy?: boolean;
  disabled?: boolean;
  type?: "button" | "submit";
  label?: string;
  focusKey?: string;
  buttonRef?: Ref<HTMLButtonElement>;
  describedBy?: string;
  children: ComponentChildren;
}) {
  const [running, setRunning] = useState(false);
  const [marked, setMarked] = useState(false);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const busy = !!props.busy || running;
  useEffect(() => {
    if (!busy) return setMarked(false);
    const timer = setTimeout(() => setMarked(true), BUSY_SHOWS_AFTER_MS);
    return () => clearTimeout(timer);
  }, [busy]);
  const press = (e: Event) => {
    if (busy) return e.preventDefault();
    const result = props.onClick?.();
    if (!(result instanceof Promise)) return;
    setRunning(true);
    const ended = () => {
      if (live.current) setRunning(false);
    };
    result.then(ended, ended);
  };
  return (
    <button
      ref={props.buttonRef}
      type={props.type ?? "button"}
      class="btn"
      data-part="button"
      data-slot="button"
      data-variant={props.variant ?? "quiet"}
      data-focus-key={props.focusKey}
      onClick={press}
      disabled={props.disabled}
      aria-busy={busy ? "true" : undefined}
      data-busy={busy && marked ? "" : undefined}
      aria-label={props.label}
      aria-describedby={props.describedBy}
    >
      {props.children}
    </button>
  );
}

export function confirmActionLabel(label: string): string {
  return label.replace(/\b[A-Za-z]+\b/g, (word) =>
    word.length > 1 && word === word.toUpperCase() ? word : word.toLowerCase(),
  );
}

export function ConfirmButton(props: {
  onConfirm: () => unknown;
  disabled?: boolean;
  question?: string;
  variant?: Variant;
  confirmLabel?: string;
  label?: string;
  children: string;
}) {
  const [asking, setAsking] = useState(false);
  const [working, setWorking] = useState(false);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const ask = useRef<HTMLButtonElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const questionId = useId();
  const describedBy = props.question ? questionId : undefined;
  const moved = useRef(false);
  useEffect(() => {
    if (!moved.current) return;
    (asking ? cancel : ask).current?.focus();
  }, [asking]);
  if (!asking) {
    return (
      <Button
        variant={props.variant ?? "danger"}
        disabled={props.disabled}
        busy={working}
        label={props.label}
        buttonRef={ask}
        onClick={() => {
          moved.current = true;
          setAsking(true);
        }}
      >
        {props.children}
      </Button>
    );
  }
  return (
    <span class="confirm">
      {props.question && (
        <span class="confirm-question" id={questionId}>
          {props.question}
        </span>
      )}
      <Button
        variant="danger"
        disabled={props.disabled}
        describedBy={describedBy}
        onClick={() => {
          setAsking(false);
          const result = props.onConfirm();
          if (!(result instanceof Promise)) return;
          setWorking(true);
          const ended = () => {
            if (live.current) setWorking(false);
          };
          result.then(ended, ended);
        }}
      >
        {props.confirmLabel ?? t("confirm", { action: confirmActionLabel(props.children) })}
      </Button>
      <Button buttonRef={cancel} describedBy={describedBy} onClick={() => setAsking(false)}>
        {t("cancel")}
      </Button>
    </span>
  );
}

export type Tone = "ok" | "warn" | "danger" | "muted" | "info" | "update";

export function Badge(props: { tone: Tone; children: ComponentChildren }) {
  return (
    <span class="badge" data-part="badge" data-tone={props.tone}>
      {props.children}
    </span>
  );
}

export function Card(props: { title?: string; actions?: ComponentChildren; children: ComponentChildren }) {
  return (
    <section class="card" data-part="card" aria-label={props.title}>
      {(props.title || props.actions) && (
        <header class="card-head">
          {props.title && <h2>{props.title}</h2>}
          {props.actions && <div class="actions">{props.actions}</div>}
        </header>
      )}
      {props.children}
    </section>
  );
}

export interface HeadSlot {
  setTitle(title: string | undefined): void;
  setActions(actions: ComponentChildren): void;
}

export const HeadContext = createContext<HeadSlot | undefined>(undefined);

export function PageHead(props: { title: string; actions?: ComponentChildren }) {
  const slot = useContext(HeadContext);
  useLayoutEffect(() => {
    if (!slot) return;
    slot.setTitle(props.title);
    return () => slot.setTitle(undefined);
  }, [slot, props.title]);
  useLayoutEffect(() => slot?.setActions(props.actions));
  useLayoutEffect(() => () => slot?.setActions(undefined), [slot]);
  if (slot) return null;
  return (
    <header class="page-head">
      <h1 data-part="page-title">{props.title}</h1>
      {props.actions && <div class="actions">{props.actions}</div>}
    </header>
  );
}

export function Notice(props: { tone: Tone; children: ComponentChildren }) {
  return (
    <p class="notice" data-tone={props.tone} role={props.tone === "danger" ? "alert" : "status"}>
      {props.children}
    </p>
  );
}

export function Empty(props: {
  children: ComponentChildren;
  action?: ComponentChildren;
  onClear?: () => void;
  clearLabel?: string;
}) {
  return (
    <div class="empty" data-part="empty" data-variant={props.onClear ? "filter" : "none"}>
      <p>{props.children}</p>
      {(props.action || props.onClear) && (
        <div class="actions">
          {props.action}
          {props.onClear && <Button onClick={props.onClear}>{props.clearLabel ?? t("clearFilters")}</Button>}
        </div>
      )}
    </div>
  );
}

export function Facts(props: { rows: [string, ComponentChildren][] }) {
  return (
    <dl class="facts">
      {props.rows
        .filter(([, v]) => v !== undefined && v !== null && v !== "")
        .map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
    </dl>
  );
}

export interface Column<T> {
  label: string;
  value: (item: T) => ComponentChildren;
  mono?: boolean;
  numeric?: boolean;
}

export function List<T>(props: {
  label: string;
  items: T[];
  id: (item: T) => string;
  columns: Column<T>[];
  selected?: string;
  onSelect?: (id: string) => void;
}) {
  const { list } = useLayout();
  const [first, ...rest] = props.columns;
  if (!first) return null;
  const name = (item: T) =>
    props.onSelect ? (
      <button
        type="button"
        class="item-name"
        onClick={(event) => {
          event.stopPropagation();
          props.onSelect?.(props.id(item));
        }}
      >
        {first.value(item)}
      </button>
    ) : (
      <span class="item-name">{first.value(item)}</span>
    );
  const select = (item: T) => (props.onSelect ? () => props.onSelect?.(props.id(item)) : undefined);
  const current = (item: T) => (props.selected === props.id(item) ? "true" : undefined);
  const cellClass = (c: Column<T>) =>
    [c.mono && "mono", c.numeric && "num"].filter(Boolean).join(" ") || undefined;

  if (list === "cards") {
    return (
      <ul class="cards" data-part="list" aria-label={props.label}>
        {props.items.map((item) => (
          // biome-ignore lint/a11y/useKeyWithClickEvents: the item's name is a button; a click elsewhere on the card is a shortcut for pointers
          <li
            key={props.id(item)}
            class="item"
            data-part="item"
            aria-current={current(item)}
            onClick={select(item)}
            data-clickable={props.onSelect ? "" : undefined}
          >
            <div class={first.mono ? "mono" : undefined}>{name(item)}</div>
            <dl class="facts">
              {rest.map((c) => (
                <div key={c.label}>
                  <dt>{c.label}</dt>
                  <dd class={c.mono ? "mono" : undefined}>{c.value(item)}</dd>
                </div>
              ))}
            </dl>
          </li>
        ))}
      </ul>
    );
  }
  return (
    <TableFrame>
      <table class="table" data-part="list" aria-label={props.label}>
        <thead>
          <tr>
            {props.columns.map((c) => (
              <th key={c.label} scope="col" class={c.numeric ? "num" : undefined}>
                {c.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {props.items.map((item) => (
            <tr
              key={props.id(item)}
              class="item"
              data-part="item"
              aria-current={current(item)}
              onClick={select(item)}
              data-clickable={props.onSelect ? "" : undefined}
            >
              <th scope="row" class={first.mono ? "mono" : undefined}>
                {name(item)}
              </th>
              {rest.map((c) => (
                <td key={c.label} class={cellClass(c)}>
                  {c.value(item)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}

export function overflowSides(box: {
  scrollLeft: number;
  scrollWidth: number;
  clientWidth: number;
}): "start" | "end" | "both" | undefined {
  const before = Math.abs(box.scrollLeft) > 1;
  const after = box.scrollWidth - box.clientWidth - Math.abs(box.scrollLeft) > 1;
  return before && after ? "both" : before ? "start" : after ? "end" : undefined;
}

export function TableFrame(props: { children: ComponentChildren }) {
  const wrap = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState<ReturnType<typeof overflowSides>>();
  useLayoutEffect(() => {
    const box = wrap.current;
    if (!box) return;
    const update = () => setMore(overflowSides(box));
    update();
    box.addEventListener("scroll", update, { passive: true });
    const seen = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(update);
    seen?.observe(box);
    if (box.firstElementChild) seen?.observe(box.firstElementChild);
    return () => {
      box.removeEventListener("scroll", update);
      seen?.disconnect();
    };
  }, []);
  return (
    <div class="table-frame" data-part="list-frame" data-more={more}>
      <div class="table-wrap" ref={wrap}>
        {props.children}
      </div>
    </div>
  );
}

export function MasterDetail(props: { list: ComponentChildren; detail?: ComponentChildren }) {
  return (
    <div class="master" data-open={props.detail ? "" : undefined}>
      <div class="master-list">{props.list}</div>
      {props.detail}
    </div>
  );
}

export function Detail(props: { title: string; onClose: () => void; children: ComponentChildren }) {
  const ref = useRef<HTMLElement>(null);
  const opener = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    const from = document.activeElement;
    if (from instanceof HTMLElement && from !== document.body && !ref.current?.contains(from)) {
      opener.current = from;
    }
    ref.current?.focus();
  }, [props.title]);
  useLayoutEffect(
    () => () => {
      const at = document.activeElement;
      const here = at === document.body || at === null || ref.current?.contains(at);
      if (here && opener.current?.isConnected) opener.current.focus();
    },
    [],
  );
  return (
    <aside
      class="detail"
      data-part="detail"
      aria-label={t("details", { title: props.title })}
      tabIndex={-1}
      ref={ref}
      onKeyDown={(e) => {
        if (e.key !== "Escape" || e.defaultPrevented) return;
        if (e.target instanceof Element && e.target.closest("dialog")) return;
        e.preventDefault();
        props.onClose();
      }}
    >
      <header class="card-head">
        <h2 class="mono">{props.title}</h2>
        <Button variant="ghost" label={t("closeDetails")} onClick={props.onClose}>
          ✕
        </Button>
      </header>
      {props.children}
    </aside>
  );
}

export interface Choice<V extends string> {
  value: V;
  label: string;
  note?: string;
}

export function Choices<V extends string>(props: {
  label: string;
  value: V | undefined;
  choices: Choice<V>[];
  onChange: (v: V) => void;
  disabled?: boolean;
}) {
  const id = useId();
  return (
    <div class="field choices" data-part="field" role="radiogroup" aria-labelledby={`${id}-l`}>
      <span class="label" id={`${id}-l`}>
        {props.label}
      </span>
      <div class="segments">
        {props.choices.map((c) => (
          <label key={c.value} class="segment">
            <input
              type="radio"
              name={id}
              value={c.value}
              checked={props.value === c.value}
              disabled={props.disabled}
              onChange={() => props.onChange(c.value)}
            />
            <span>
              {c.label}
              {c.note && <small> {c.note}</small>}
            </span>
          </label>
        ))}
      </div>
    </div>
  );
}

export function Switch(props: {
  label: string;
  hint?: string;
  checked: boolean;
  onChange: (v: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <label class="field switch" data-part="field">
      <input
        type="checkbox"
        role="switch"
        aria-checked={props.checked}
        checked={props.checked}
        disabled={props.disabled}
        onChange={(e) => props.onChange(e.currentTarget.checked)}
      />
      <span class="track" data-slot="switch" aria-hidden="true" />
      <span>
        <span class="label">{props.label}</span>
        {props.hint && <small class="hint">{props.hint}</small>}
      </span>
    </label>
  );
}
