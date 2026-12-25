import type { ComponentChildren } from "preact";
import { Icon } from "../icons";

export function NeedLine(props: {
  part?: string;
  mark: ComponentChildren;
  name: ComponentChildren;
  why?: ComponentChildren;
  under?: string;
  fix?: ComponentChildren;
}) {
  return (
    <li class="home-need" data-part={props.part}>
      <Icon name="needsYou" size={14} />
      {props.mark}
      <span class="home-need-text">
        {props.name}
        <span class="home-need-why">{props.why}</span>
        {props.under && <span class="home-need-under">{props.under}</span>}
      </span>
      {props.fix && <span class="home-need-fix">{props.fix}</span>}
    </li>
  );
}
