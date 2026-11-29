import type { ComponentChildren } from "preact";

export function Empty(props: { question: string; sentence: string; actions?: ComponentChildren }) {
  return (
    <div class="b-empty" data-part="empty">
      <p class="b-empty-question">{props.question}</p>
      <p class="b-empty-sentence">{props.sentence}</p>
      {props.actions && <div class="b-empty-actions">{props.actions}</div>}
    </div>
  );
}
