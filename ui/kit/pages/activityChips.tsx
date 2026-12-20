import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { placeList } from "../base";
import type { ListPlacement } from "../base/select";
import { Icon, type IconName } from "../icons";
import { strings } from "../strings";

const t = strings("activity.chips", {
  filter: "Filter",
  filterRequests: "Filter requests",
  filterBy: "Filter by",
  findFilter: "Filter…",
  findValue: "{kind}…",
  back: "Back to the filters",
  remove: "Remove this filter",
  is: "is",
  nothing: "Nothing matches",
});

export function WordChip(props: { tone?: "danger"; title?: string; children: ComponentChildren }) {
  return (
    <span class="word-chip" data-part="word-chip" data-tone={props.tone} title={props.title}>
      {props.children}
    </span>
  );
}

export function FilterChip(props: {
  kind: string;
  name: string;
  onRemove: () => void;
  part?: "filter-chip" | "usage-chip";
  mark?: ComponentChildren;
  icon?: IconName;
}) {
  return (
    <button
      type="button"
      class="filter-chip"
      data-part={props.part ?? "filter-chip"}
      title={t("remove")}
      onClick={props.onRemove}
    >
      {(props.mark || props.icon) && (
        <span class="filter-chip-mark" aria-hidden="true">
          {props.mark ?? (props.icon && <Icon name={props.icon} size={13} />)}
        </span>
      )}
      <span class="filter-chip-kind">{props.kind}</span> <span class="filter-chip-op">{t("is")}</span>{" "}
      <span class="filter-chip-name">{props.name}</span>
      <span class="filter-chip-x" aria-hidden="true">
        <Icon name="close" size={11} />
      </span>{" "}
      <span class="sr-only">{t("remove")}</span>
    </button>
  );
}

export interface FilterOption {
  value: string;
  label: string;
  mark?: ComponentChildren;
}

export interface FilterChoice<K extends string> {
  filter: K;
  kind: string;
  icon: IconName;
  options: FilterOption[];
  value: string;
}

interface Row<K extends string> {
  key: string;
  filter: K;
  value?: string;
  label: string;
  hint?: string;
  mark: ComponentChildren;
  selected?: boolean;
}

const MATCHES_AT_ROOT = 24;

const has = (text: string, query: string) => text.toLocaleLowerCase().includes(query);

export function rowsFor<K extends string>(
  choices: readonly FilterChoice<K>[],
  step: K | undefined,
  query: string,
): Row<K>[] {
  const q = query.trim().toLocaleLowerCase();
  const valueRow = (c: FilterChoice<K>, o: FilterOption, hint?: string): Row<K> => ({
    key: `${c.filter}:${o.value}`,
    filter: c.filter,
    value: o.value,
    label: o.label,
    hint,
    mark: o.mark ?? <Icon name={c.icon} size={14} />,
    selected: c.value === o.value,
  });
  if (step !== undefined) {
    const c = choices.find((x) => x.filter === step);
    if (!c) return [];
    return c.options.filter((o) => q === "" || has(o.label, q)).map((o) => valueRow(c, o));
  }
  const kinds: Row<K>[] = choices
    .filter((c) => q === "" || has(c.kind, q))
    .map((c) => ({
      key: c.filter,
      filter: c.filter,
      label: c.kind,
      hint: c.options.find((o) => o.value === c.value)?.label ?? (c.value || undefined),
      mark: <Icon name={c.icon} size={14} />,
    }));
  if (q === "") return kinds;
  const values = choices
    .flatMap((c) => c.options.filter((o) => has(o.label, q)).map((o) => valueRow(c, o, c.kind)))
    .slice(0, MATCHES_AT_ROOT);
  return [...kinds, ...values];
}

export function FilterMenu<K extends string>(props: {
  choices: FilterChoice<K>[];
  onPick: (filter: K, value: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<K | undefined>(undefined);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const [at, setAt] = useState<ListPlacement | undefined>(undefined);
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);

  const rows = rowsFor(props.choices, step, query);
  const current = props.choices.find((c) => c.filter === step);

  const close = (refocus: boolean) => {
    setOpen(false);
    setStep(undefined);
    setQuery("");
    setAt(undefined);
    if (refocus) button.current?.focus();
  };
  const go = (next: K | undefined) => {
    setStep(next);
    setQuery("");
    const c = props.choices.find((x) => x.filter === next);
    const picked = c ? c.options.findIndex((o) => o.value === c.value) : -1;
    setActive(Math.max(0, picked));
    input.current?.focus();
  };
  const choose = (row: Row<K> | undefined) => {
    if (!row) return;
    if (row.value === undefined) return go(row.filter);
    props.onPick(row.filter, row.value);
    close(true);
  };

  useLayoutEffect(() => {
    if (!open) return;
    panel.current?.showPopover?.();
    const measure = () => {
      const a = button.current?.getBoundingClientRect?.();
      const p = panel.current;
      if (!a || !p?.getBoundingClientRect) return;
      p.style.maxHeight = "";
      const box = p.getBoundingClientRect();
      setAt(
        placeList(
          { top: a.top, bottom: a.bottom, left: a.left, width: 0 },
          { width: box.width, height: p.scrollHeight || box.height },
          { width: window.innerWidth, height: window.innerHeight },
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
  }, [open, step]);

  useLayoutEffect(() => {
    if (open && at) input.current?.focus({ preventScroll: true });
  }, [open, at === undefined]);

  useLayoutEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => {
      const target = e.target instanceof Node ? e.target : null;
      if (panel.current?.contains(target) || button.current?.contains(target)) return;
      close(false);
    };
    document.addEventListener("pointerdown", away, true);
    return () => document.removeEventListener("pointerdown", away, true);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    list.current?.querySelector?.(`[data-index="${active}"]`)?.scrollIntoView?.({ block: "nearest" });
  }, [open, active, at]);

  if (props.choices.length === 0) return null;
  const applied = props.choices.filter((c) => c.value !== "").length;
  const optionId = (i: number) => `${id}-o${i}`;
  const clamp = (i: number) => Math.min(Math.max(0, i), Math.max(0, rows.length - 1));
  const name = current ? current.kind : t("filterBy");

  const onKeyDown = (e: KeyboardEvent) => {
    const key = e.key;
    if (key === "ArrowDown" || key === "ArrowUp") {
      e.preventDefault();
      if (rows.length === 0) return;
      setActive((a) => (a + (key === "ArrowDown" ? 1 : -1) + rows.length) % rows.length);
    } else if ((key === "Home" || key === "End") && query === "") {
      e.preventDefault();
      setActive(key === "Home" ? 0 : clamp(rows.length - 1));
    } else if (key === "PageDown" || key === "PageUp") {
      e.preventDefault();
      setActive((a) => clamp(a + (key === "PageDown" ? 8 : -8)));
    } else if (key === "Enter") {
      e.preventDefault();
      choose(rows[clamp(active)]);
    } else if (key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close(true);
    } else if (key === "Backspace" && query === "" && step !== undefined) {
      e.preventDefault();
      go(undefined);
    } else if (key === "Tab") {
      close(false);
    }
  };

  return (
    <div class="filter-menu" data-part="filter-menu">
      <button
        type="button"
        class="filter-button"
        data-part="filter-button"
        ref={button}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? `${id}-panel` : undefined}
        data-active={applied > 0 ? "" : undefined}
        onClick={() => {
          if (open) return close(false);
          setActive(0);
          setOpen(true);
        }}
      >
        <Icon name="filter" size={14} />
        {t("filter")}
      </button>
      {open && (
        <div
          ref={panel}
          id={`${id}-panel`}
          class="filter-panel b-glass"
          data-part="filter-panel"
          role="dialog"
          aria-label={t("filterRequests")}
          popover="manual"
          data-side={at?.side}
          data-placed={at ? "" : undefined}
          style={
            at ? { top: `${at.top}px`, left: `${at.left}px`, maxHeight: `${at.maxHeight}px` } : undefined
          }
        >
          <div class="filter-find">
            {current ? (
              <button
                type="button"
                class="filter-back"
                aria-label={t("back")}
                title={t("back")}
                onClick={() => go(undefined)}
              >
                <Icon name="chevronLeft" size={14} />
              </button>
            ) : (
              <span class="filter-find-icon" aria-hidden="true">
                <Icon name="search" size={14} />
              </span>
            )}
            {current && (
              <span class="filter-step" aria-hidden="true">
                <Icon name={current.icon} size={13} />
                {current.kind}
              </span>
            )}
            <input
              ref={input}
              type="text"
              role="combobox"
              aria-label={name}
              aria-expanded="true"
              aria-controls={`${id}-list`}
              aria-autocomplete="list"
              aria-activedescendant={rows.length > 0 ? optionId(clamp(active)) : undefined}
              autocomplete="off"
              spellcheck={false}
              placeholder={current ? t("findValue", { kind: current.kind }) : t("findFilter")}
              value={query}
              onInput={(e) => {
                setQuery(e.currentTarget.value);
                setActive(0);
              }}
              onKeyDown={onKeyDown}
            />
          </div>
          <div
            ref={list}
            id={`${id}-list`}
            class="filter-list"
            role="listbox"
            aria-label={name}
            onPointerDown={(e) => e.preventDefault()}
          >
            {rows.length === 0 && <p class="filter-none">{t("nothing")}</p>}
            {rows.map((r, i) => (
              // biome-ignore lint/a11y/useFocusableInteractive: the combobox holds focus and names the active option
              // biome-ignore lint/a11y/useKeyWithClickEvents: the keys are the combobox's: arrows move, Enter chooses
              <div
                key={r.key}
                id={optionId(i)}
                class="filter-option"
                data-part="filter-option"
                data-index={i}
                data-active={i === clamp(active) ? "" : undefined}
                data-step={r.value === undefined ? "" : undefined}
                role="option"
                aria-selected={r.selected ? "true" : "false"}
                onPointerMove={() => {
                  if (i !== active) setActive(i);
                }}
                onClick={() => choose(r)}
              >
                <span class="filter-option-mark" aria-hidden="true">
                  {r.mark}
                </span>
                <span class="filter-option-label">{r.label}</span>
                {r.hint && <span class="filter-option-hint">{r.hint}</span>}
                {r.value === undefined ? (
                  <span class="filter-option-end" aria-hidden="true">
                    <Icon name="chevron" size={12} />
                  </span>
                ) : (
                  r.selected && (
                    <span class="filter-option-end" aria-hidden="true">
                      <Icon name="check" size={14} />
                    </span>
                  )
                )}
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
