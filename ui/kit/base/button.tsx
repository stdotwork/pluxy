import type { ComponentChildren, Ref } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { Icon, type IconName } from "../icons";

export type ButtonVariant = "primary" | "secondary" | "ghost" | "danger";
export type ButtonSize = "small" | "medium" | "large";

const ICON_SIZE: Record<ButtonSize, number> = { small: 14, medium: 16, large: 16 };

type ButtonContent =
  | { children: ComponentChildren; icon?: IconName; label?: string }
  | { children?: undefined; icon: IconName; label: string };

export type ButtonProps = ButtonContent & {
  variant?: ButtonVariant;
  size?: ButtonSize;
  onClick?: () => unknown;
  disabled?: boolean;
  busy?: boolean;
  type?: "button" | "submit";
  pressed?: boolean;
  expanded?: boolean;
  controls?: string;
  buttonRef?: Ref<HTMLButtonElement>;
  describedBy?: string;
  title?: string;
  keys?: string;
};

export function Button(props: ButtonProps) {
  const [running, setRunning] = useState(false);
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );
  const busy = !!props.busy || running;
  const size = props.size ?? "medium";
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
      class="b-button"
      data-part="button"
      data-slot="button"
      data-variant={props.variant ?? "secondary"}
      data-size={size}
      data-icon-only={props.children === undefined ? "" : undefined}
      disabled={props.disabled}
      aria-busy={busy ? "true" : undefined}
      aria-pressed={props.pressed}
      aria-expanded={props.expanded}
      aria-controls={props.controls}
      aria-label={props.label}
      aria-describedby={props.describedBy}
      aria-keyshortcuts={props.keys}
      title={props.title}
      onClick={press}
    >
      {props.icon && <Icon name={props.icon} size={ICON_SIZE[size]} />}
      {props.children !== undefined && <span class="b-button-text">{props.children}</span>}
      {busy && <span class="b-button-spinner" aria-hidden="true" />}
    </button>
  );
}

export function LinkButton(props: {
  href: string;
  variant?: ButtonVariant;
  size?: ButtonSize;
  icon?: IconName;
  label?: string;
  title?: string;
  target?: string;
  rel?: string;
  children: ComponentChildren;
}) {
  const size = props.size ?? "medium";
  return (
    <a
      aria-label={props.label}
      title={props.title}
      target={props.target}
      rel={props.rel}
      class="b-button"
      data-part="button"
      data-slot="button"
      data-variant={props.variant ?? "secondary"}
      data-size={size}
      href={props.href}
    >
      {props.icon && <Icon name={props.icon} size={ICON_SIZE[size]} />}
      <span class="b-button-text">{props.children}</span>
    </a>
  );
}
