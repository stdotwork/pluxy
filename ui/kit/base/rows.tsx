import type { ComponentChildren } from "preact";
import { useId } from "preact/hooks";
import { useRowTag } from "./group";
import { Info } from "./info";

export function ControlRow(props: {
  title: ComponentChildren;
  description?: ComponentChildren;
  children: ComponentChildren;
}) {
  const Tag = useRowTag();
  const id = useId();
  return (
    <Tag
      class="b-row"
      data-part="control-row"
      role={Tag === "div" ? "group" : undefined}
      aria-labelledby={Tag === "div" ? id : undefined}
    >
      <span class="b-row-main">
        <span class="b-row-title" id={id}>
          {props.title}
          {props.description !== undefined && (
            <Info label={typeof props.title === "string" ? props.title : "?"}>{props.description}</Info>
          )}
        </span>
      </span>
      <span class="b-row-end">{props.children}</span>
    </Tag>
  );
}

export function ToggleRow(props: {
  title: string;
  description?: ComponentChildren;
  checked: boolean;
  onChange: (on: boolean) => unknown;
  disabled?: string;
}) {
  const Tag = useRowTag();
  const id = useId();
  const about = props.disabled;
  return (
    <Tag class="b-row b-toggle-row" data-part="toggle-row" data-disabled={props.disabled ? "" : undefined}>
      <label class="b-toggle-label">
        <span class="b-row-main">
          <span class="b-row-title" id={`${id}-name`}>
            {props.title}
            {props.description !== undefined && <Info label={props.title}>{props.description}</Info>}
          </span>
          {about !== undefined && (
            <span class="b-row-sub" id={`${id}-about`}>
              {about}
            </span>
          )}
        </span>
        <span class="switch b-switch">
          <input
            type="checkbox"
            role="switch"
            checked={props.checked}
            aria-checked={props.checked}
            disabled={!!props.disabled}
            aria-labelledby={`${id}-name`}
            aria-describedby={about !== undefined ? `${id}-about` : undefined}
            onChange={(e) => props.onChange(e.currentTarget.checked)}
          />
          <span class="track" data-slot="switch" aria-hidden="true" />
        </span>
      </label>
    </Tag>
  );
}
