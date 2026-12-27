import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon } from "../icons";

export interface SelectOption<V extends string> {
  value: V;
  label: string;
  hint?: string;
  disabled?: boolean;
}

export type SelectSize = "small" | "medium";

const GAP = 4;
const EDGE = 8;
const TYPEAHEAD_MS = 500;

export interface ListPlacement {
  top: number;
  left: number;
  minWidth: number;
  maxHeight: number;
  side: "below" | "above";
}

export function placeList(
  anchor: { top: number; bottom: number; left: number; width: number },
  list: { width: number; height: number },
  view: { width: number; height: number },
): ListPlacement {
  const roomBelow = view.height - EDGE - (anchor.bottom + GAP);
  const roomAbove = anchor.top - GAP - EDGE;
  const side = list.height <= roomBelow || roomBelow >= roomAbove ? "below" : "above";
  const room = Math.max(0, side === "below" ? roomBelow : roomAbove);
  const height = Math.min(list.height, room);
  const width = Math.max(list.width, anchor.width);
  const left = Math.min(Math.max(EDGE, anchor.left), Math.max(EDGE, view.width - EDGE - width));
  const top = side === "below" ? anchor.bottom + GAP : anchor.top - GAP - height;
  return { top, left, minWidth: anchor.width, maxHeight: room, side };
}

function step<V extends string>(options: readonly SelectOption<V>[], from: number, by: number): number {
  const usable = options.map((o, i) => (o.disabled ? -1 : i)).filter((i) => i >= 0);
  if (usable.length === 0) return -1;
  if (from < 0) return by >= 0 ? (usable[0] ?? -1) : (usable.at(-1) ?? -1);
  const target = Math.min(options.length - 1, Math.max(0, from + by));
  if (by >= 0) return usable.find((i) => i >= target) ?? usable.at(-1) ?? -1;
  return [...usable].reverse().find((i) => i <= target) ?? usable[0] ?? -1;
}

export function Select<V extends string>(props: {
  label: string;
  value: V;
  options: readonly SelectOption<V>[];
  onChange: (value: V) => void;
  prefix?: string;
  size?: SelectSize;
  disabled?: boolean;
  width?: string;
  describedBy?: string;
}) {
  const id = useId();
  const listId = `${id}-list`;
  const trigger = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const typed = useRef({ text: "", at: 0 });
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const [at, setAt] = useState<ListPlacement | undefined>(undefined);
  const { options, value, onChange } = props;
  const selected = options.findIndex((o) => o.value === value);
  const current = options[selected];

  const show = (index = selected) => {
    if (props.disabled) return;
    setActive(index >= 0 && !options[index]?.disabled ? index : step(options, -1, 1));
    setOpen(true);
  };
  const close = () => {
    setOpen(false);
    setAt(undefined);
  };
  const choose = (index: number) => {
    const option = options[index];
    close();
    if (!option || option.disabled) return;
    if (option.value !== value) onChange(option.value);
  };

  useLayoutEffect(() => {
    if (!open) return;
    list.current?.showPopover?.();
    const measure = (event?: Event) => {
      if (event?.target === list.current) return;
      const a = trigger.current?.getBoundingClientRect?.();
      const l = list.current;
      if (!a || !l?.getBoundingClientRect) return;
      const box = l.getBoundingClientRect();
      setAt(
        placeList(
          a,
          { width: box.width, height: l.scrollHeight || box.height },
          {
            width: window.innerWidth,
            height: window.innerHeight,
          },
        ),
      );
    };
    measure();
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, true);
    return () => {
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure, true);
    };
  }, [open]);

  useEffect(() => {
    if (!open || active < 0) return;
    list.current?.querySelector?.(`[data-index="${active}"]`)?.scrollIntoView?.({ block: "nearest" });
  }, [open, active, at]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      const target = e.target instanceof Node ? e.target : null;
      if (list.current?.contains(target) || trigger.current?.contains(target)) return;
      close();
    };
    document.addEventListener("pointerdown", onDown, true);
    return () => document.removeEventListener("pointerdown", onDown, true);
  }, [open]);

  const typeahead = (key: string) => {
    const now = Date.now();
    const text = now - typed.current.at > TYPEAHEAD_MS ? key : typed.current.text + key;
    typed.current = { text, at: now };
    const lower = text.toLowerCase();
    const from = open ? active : selected;
    const order = options.map((_, i) => (from + (text.length === 1 ? 1 : 0) + i) % options.length);
    const found = order.find(
      (i) => !options[i]?.disabled && options[i]?.label.toLowerCase().startsWith(lower),
    );
    if (found === undefined) return;
    if (open) setActive(found);
    else show(found);
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (props.disabled) return;
    const key = e.key;
    if (!open) {
      if (key === "ArrowDown" || key === "ArrowUp" || key === "Enter" || key === " ") {
        e.preventDefault();
        show();
      } else if (key === "Home" || key === "End") {
        e.preventDefault();
        show(key === "Home" ? step(options, -1, 1) : step(options, -1, -1));
      } else if (key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault();
        typeahead(key);
      }
      return;
    }
    if (key === "ArrowDown" && !e.altKey) {
      e.preventDefault();
      setActive(step(options, active, 1));
    } else if (key === "ArrowUp" && e.altKey) {
      e.preventDefault();
      choose(active);
    } else if (key === "ArrowUp") {
      e.preventDefault();
      setActive(step(options, active, -1));
    } else if (key === "Home" || key === "End") {
      e.preventDefault();
      setActive(key === "Home" ? step(options, -1, 1) : step(options, -1, -1));
    } else if (key === "PageDown" || key === "PageUp") {
      e.preventDefault();
      setActive(step(options, active, key === "PageDown" ? 10 : -10));
    } else if (key === "Enter" || key === " ") {
      e.preventDefault();
      choose(active);
    } else if (key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close();
    } else if (key === "Tab") {
      choose(active);
    } else if (key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      typeahead(key);
    }
  };

  const optionId = (i: number) => `${id}-o${i}`;
  return (
    <>
      <button
        ref={trigger}
        type="button"
        class="b-select"
        data-part="select"
        data-slot="select-trigger"
        data-size={props.size ?? "medium"}
        role="combobox"
        aria-label={props.label}
        aria-describedby={props.describedBy}
        aria-haspopup="listbox"
        aria-expanded={open ? "true" : "false"}
        aria-controls={listId}
        aria-activedescendant={open && active >= 0 ? optionId(active) : undefined}
        disabled={props.disabled}
        style={props.width ? { width: props.width } : undefined}
        onClick={() => (open ? close() : show())}
        onKeyDown={onKeyDown}
        onBlur={(e) => {
          const next = e.relatedTarget instanceof Node ? e.relatedTarget : null;
          if (open && !list.current?.contains(next)) close();
        }}
      >
        {props.prefix && (
          <span class="b-select-prefix" aria-hidden="true">
            {props.prefix}
          </span>
        )}
        <span class="b-select-value">{current?.label ?? ""}</span>
        <Icon name="updown" size={14} />
      </button>
      {open && (
        <div
          ref={list}
          id={listId}
          class="b-select-list b-glass"
          data-part="select-list"
          role="listbox"
          aria-label={props.label}
          popover="manual"
          tabIndex={-1}
          data-side={at?.side}
          data-placed={at ? "" : undefined}
          style={
            at
              ? {
                  top: `${at.top}px`,
                  left: `${at.left}px`,
                  minWidth: `${at.minWidth}px`,
                  maxHeight: `${at.maxHeight}px`,
                }
              : undefined
          }
          onPointerDown={(e) => e.preventDefault()}
        >
          {options.map((o, i) => (
            // biome-ignore lint/a11y/useFocusableInteractive: the combobox holds focus and names the active option
            // biome-ignore lint/a11y/useKeyWithClickEvents: the keys are the combobox's: arrows move, Enter chooses
            <div
              key={o.value}
              id={optionId(i)}
              class="b-select-option"
              data-part="select-option"
              data-index={i}
              data-active={i === active ? "" : undefined}
              role="option"
              aria-selected={i === selected ? "true" : "false"}
              aria-disabled={o.disabled ? "true" : undefined}
              onPointerMove={() => {
                if (!o.disabled && i !== active) setActive(i);
              }}
              onClick={() => {
                if (o.disabled) return;
                choose(i);
                trigger.current?.focus();
              }}
            >
              <span class="b-select-check" aria-hidden="true">
                {i === selected && <Icon name="check" size={14} />}
              </span>
              <span class="b-select-label">{o.label}</span>
              {o.hint && <span class="b-select-hint">{o.hint}</span>}
            </div>
          ))}
        </div>
      )}
    </>
  );
}
