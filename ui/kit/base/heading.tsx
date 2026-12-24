import type { ComponentChildren } from "preact";

export function SectionHeading(props: {
  children: ComponentChildren;
  id?: string;
  count?: number;
  action?: ComponentChildren;
}) {
  return (
    <div class="b-section-heading" data-part="section-heading">
      <h2 class="b-section-title" id={props.id}>
        {props.children}
        {props.count !== undefined && <span class="b-section-count b-num">{props.count}</span>}
      </h2>
      {props.action !== undefined && <div class="b-section-action">{props.action}</div>}
    </div>
  );
}

export function CardHeader(props: {
  children: ComponentChildren;
  id?: string;
  meta?: ComponentChildren;
  action?: ComponentChildren;
}) {
  return (
    <div class="b-card-header" data-part="card-header">
      <h3 class="b-card-title" id={props.id}>
        {props.children}
      </h3>
      {props.meta !== undefined && <span class="b-card-meta">{props.meta}</span>}
      {props.action !== undefined && <div class="b-card-action">{props.action}</div>}
    </div>
  );
}
