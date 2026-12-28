import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon, type IconName } from "../icons";
import { type Placement, place } from "./popover";

export interface MenuItem {
  label: string;
  onSelect: () => unknown;
  icon?: IconName;
  danger?: boolean;
  disabled?: boolean;
  describedBy?: string;
}

type Focus = "first" | "last";

export function MenuButton(props: {
  label: string;
  items: readonly MenuItem[] | (() => readonly MenuItem[]);
  icon?: IconName;
  text?: string;
  busy?: boolean;
  title?: string;
  note?: ComponentChildren;
}) {
  const [open, setOpen] = useState(false);
  const [at, setAt] = useState<Placement | undefined>(undefined);
  const trigger = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const target = useRef<Focus>("first");
  const id = useId();

  const items = () =>
    [...(list.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]') ?? [])].filter(
      (b) => !b.disabled,
    );
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) trigger.current?.focus();
  };

  useLayoutEffect(() => {
    if (!open) {
      setAt(undefined);
      return;
    }
    list.current?.showPopover?.();
    const measure = () => {
      const a = trigger.current?.getBoundingClientRect();
      const p = list.current?.getBoundingClientRect();
      if (!a || !p) return;
      const spot = place(a, p, { width: window.innerWidth, height: window.innerHeight });
      const left = Math.min(Math.max(8, a.right - p.width), window.innerWidth - 8 - p.width);
      setAt({ ...spot, left });
    };
    measure();
    const resize =
      props.note && typeof ResizeObserver === "function" ? new ResizeObserver(measure) : undefined;
    if (list.current) resize?.observe(list.current);
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, true);
    return () => {
      resize?.disconnect();
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure, true);
    };
  }, [open]);

  const placed = at !== undefined;
  useLayoutEffect(() => {
    if (!placed) return;
    const found = items();
    (target.current === "last" ? found[found.length - 1] : found[0])?.focus();
  }, [placed]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      const hit = e.target instanceof Node ? e.target : null;
      if (list.current?.contains(hit) || trigger.current?.contains(hit)) return;
      setOpen(false);
    };
    document.addEventListener("pointerdown", onDown, true);
    return () => document.removeEventListener("pointerdown", onDown, true);
  }, [open]);

  const openAt = (focus: Focus) => {
    target.current = focus;
    setOpen(true);
  };

  const onListKey = (e: KeyboardEvent) => {
    const found = items();
    const here = found.indexOf(document.activeElement as HTMLButtonElement);
    const move = (to: number) => {
      e.preventDefault();
      found[(to + found.length) % found.length]?.focus();
    };
    if (e.key === "ArrowDown") return move(here + 1);
    if (e.key === "ArrowUp") return move(here < 0 ? found.length - 1 : here - 1);
    if (e.key === "Home") return move(0);
    if (e.key === "End") return move(found.length - 1);
    if (e.key === "Escape") {
      e.preventDefault();
      close(true);
      return;
    }
    if (e.key === "Tab") close(false);
  };

  return (
    <>
      <button
        ref={trigger}
        type="button"
        class="b-button b-menu-trigger"
        data-part="menu-button"
        data-slot="button"
        data-variant={props.text ? "secondary" : "ghost"}
        data-size="small"
        data-icon-only={props.text ? undefined : ""}
        title={props.title}
        aria-busy={props.busy ? "true" : undefined}
        aria-haspopup="menu"
        aria-expanded={open ? "true" : "false"}
        aria-controls={open ? id : undefined}
        aria-label={props.text === props.label ? undefined : props.label}
        onClick={() => {
          if (props.busy) return;
          if (open) close(false);
          else openAt("first");
        }}
        onKeyDown={(e) => {
          if (props.busy || (e.key !== "ArrowDown" && e.key !== "ArrowUp")) return;
          e.preventDefault();
          openAt(e.key === "ArrowUp" ? "last" : "first");
        }}
      >
        {(props.icon || !props.text) && <Icon name={props.icon ?? "more"} size={props.text ? 14 : 16} />}
        {props.text && <span class="b-button-text">{props.text}</span>}
        {props.text && !props.icon && !props.busy && <Icon name="chevronDown" size={12} />}
        {props.busy && <span class="b-button-spinner" aria-hidden="true" />}
      </button>
      {open && (
        <div
          ref={list}
          id={id}
          class="b-menu b-glass"
          data-part="menu"
          popover="manual"
          role="menu"
          tabIndex={-1}
          aria-label={props.label}
          data-side={at?.side}
          data-placed={at ? "" : undefined}
          style={at ? { top: `${at.top}px`, left: `${at.left}px` } : undefined}
          onKeyDown={onListKey}
        >
          {props.note}
          {(typeof props.items === "function" ? props.items() : props.items).map((item) => (
            <button
              key={item.label}
              type="button"
              role="menuitem"
              class="b-menu-item"
              data-part="menu-item"
              data-tone={item.danger ? "danger" : undefined}
              disabled={item.disabled}
              aria-describedby={item.describedBy}
              onClick={() => {
                close(true);
                item.onSelect();
              }}
            >
              {item.icon && <Icon name={item.icon} size={14} />}
              {item.label}
            </button>
          ))}
        </div>
      )}
    </>
  );
}
