import type { Ref, VNode } from "preact";
import { useId, useRef } from "preact/hooks";
import { Icon, type IconName } from "../icons";

export interface Choice<V extends string> {
  value: V;
  label: string;
  count?: number;
  mark?: IconName | VNode;
}

function ChoiceMark(props: { mark: IconName | VNode | undefined }) {
  if (props.mark === undefined) return null;
  return (
    <span class="b-choice-mark" aria-hidden="true">
      {typeof props.mark === "string" ? <Icon name={props.mark} size={14} /> : props.mark}
    </span>
  );
}

function nextIndex(key: string, at: number, length: number): number | undefined {
  if (key === "ArrowRight" || key === "ArrowDown") return (at + 1) % length;
  if (key === "ArrowLeft" || key === "ArrowUp") return (at - 1 + length) % length;
  if (key === "Home") return 0;
  if (key === "End") return length - 1;
  return undefined;
}

function useRoving<V extends string>(choices: readonly Choice<V>[], value: V, onChange: (v: V) => void) {
  const box = useRef<HTMLDivElement>(null);
  const onKeyDown = (e: KeyboardEvent) => {
    const at = choices.findIndex((c) => c.value === value);
    const next = nextIndex(e.key, Math.max(0, at), choices.length);
    const choice = next === undefined ? undefined : choices[next];
    if (!choice) return;
    e.preventDefault();
    onChange(choice.value);
    const tabs = box.current?.querySelectorAll<HTMLElement>("[data-value]") ?? [];
    [...tabs].find((tab) => tab.getAttribute("data-value") === choice.value)?.focus();
  };
  return { box, onKeyDown };
}

export function Tabs<V extends string>(props: {
  label: string;
  choices: readonly Choice<V>[];
  value: V;
  onChange: (value: V) => void;
  panelId?: string;
  vertical?: boolean;
  selectedRef?: Ref<HTMLButtonElement>;
}) {
  const { box, onKeyDown } = useRoving(props.choices, props.value, props.onChange);
  return (
    <div
      class="b-tabs"
      data-part="view-tabs"
      role="tablist"
      aria-orientation={props.vertical ? "vertical" : "horizontal"}
      aria-label={props.label}
      ref={box}
      onKeyDown={onKeyDown}
    >
      {props.choices.map((c) => {
        const on = c.value === props.value;
        return (
          <button
            key={c.value}
            type="button"
            role="tab"
            ref={on ? props.selectedRef : undefined}
            class="b-tab"
            data-part="view-tab"
            data-value={c.value}
            aria-selected={on ? "true" : "false"}
            aria-controls={props.panelId}
            tabIndex={on ? 0 : -1}
            onClick={() => props.onChange(c.value)}
          >
            <ChoiceMark mark={c.mark} />
            {c.label}
            {c.count !== undefined && <span class="b-tab-count">{c.count}</span>}
          </button>
        );
      })}
    </div>
  );
}

export function SegmentedControl<V extends string>(props: {
  label: string;
  choices: readonly Choice<V>[];
  value?: V;
  onChange: (value: V) => void;
  disabled?: boolean;
}) {
  const name = useId();
  return (
    <fieldset class="b-segmented" data-part="segmented" disabled={props.disabled}>
      <legend class="b-hidden">{props.label}</legend>
      {props.choices.map((c) => (
        <label key={c.value} class="b-segment" data-part="segment">
          <input
            type="radio"
            class="b-segment-input"
            name={name}
            value={c.value}
            checked={c.value === props.value}
            onChange={() => props.onChange(c.value)}
          />
          <ChoiceMark mark={c.mark} />
          {c.label}
        </label>
      ))}
    </fieldset>
  );
}
