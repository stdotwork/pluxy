import type { ComponentChildren } from "preact";
import { Icon, type IconName } from "../icons";

type HeroMark = { icon: IconName; mark?: undefined } | { icon?: undefined; mark: ComponentChildren };

export function Hero(
  props: HeroMark & {
    label: ComponentChildren;
    value: ComponentChildren;
    status?: ComponentChildren;
    children?: ComponentChildren;
  },
) {
  return (
    <div class="b-hero" data-part="hero">
      <span class="b-hero-tile" aria-hidden="true">
        {props.icon !== undefined ? <Icon name={props.icon} size={20} /> : props.mark}
      </span>
      <div class="b-hero-main">
        <span class="b-hero-label">{props.label}</span>
        <span class="b-hero-value">{props.value}</span>
        {props.children !== undefined && <div class="b-hero-more">{props.children}</div>}
      </div>
      {props.status !== undefined && <div class="b-hero-status">{props.status}</div>}
    </div>
  );
}
