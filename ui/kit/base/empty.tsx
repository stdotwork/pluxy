import type { ComponentChildren } from "preact";
import { Icon, type IconName } from "../icons";

export function EmptyRecipe(props: {
  title: ComponentChildren;
  line?: ComponentChildren;
  icon?: IconName;
  action?: ComponentChildren;
  more?: ComponentChildren;
  class?: string;
  part?: string;
  kind?: string;
  variant?: "filter";
  heading?: "h2" | "h3";
}) {
  const Title = props.heading ?? "p";
  return (
    <div
      class={props.class ? `b-empty ${props.class}` : "b-empty"}
      data-part={props.part ?? "empty"}
      data-kind={props.kind}
      data-variant={props.variant}
    >
      <span class="b-empty-tile" aria-hidden="true">
        <Icon name={props.icon ?? "circleDashed"} size={20} />
      </span>
      <Title class="b-empty-question">{props.title}</Title>
      {props.line !== undefined && <div class="b-empty-sentence">{props.line}</div>}
      {props.more}
      {props.action !== undefined && <div class="b-empty-actions">{props.action}</div>}
    </div>
  );
}

export function Empty(props: {
  question: string;
  sentence: string;
  icon?: IconName;
  actions?: ComponentChildren;
  variant?: "filter";
}) {
  return (
    <EmptyRecipe
      title={props.question}
      line={props.sentence}
      icon={props.icon}
      action={props.actions}
      variant={props.variant}
    />
  );
}
