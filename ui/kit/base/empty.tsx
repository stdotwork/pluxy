import type { ComponentChildren } from "preact";
import { Icon, type IconName } from "../icons";

export function Empty(props: {
  question: string;
  sentence: string;
  icon?: IconName;
  actions?: ComponentChildren;
  variant?: "filter";
}) {
  return (
    <div class="b-empty" data-part="empty" data-variant={props.variant}>
      {props.icon && (
        <span class="b-empty-tile" aria-hidden="true">
          <Icon name={props.icon} size={18} />
        </span>
      )}
      <p class="b-empty-question">{props.question}</p>
      <p class="b-empty-sentence">{props.sentence}</p>
      {props.actions && <div class="b-empty-actions">{props.actions}</div>}
    </div>
  );
}
