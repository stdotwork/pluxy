import type { ComponentChildren } from "preact";

export function PageHeader(props: {
  title: string;
  lead?: ComponentChildren;
  scope?: ComponentChildren;
  freshness?: string;
  controls?: ComponentChildren;
  action?: ComponentChildren;
  focusable?: boolean;
  titleLabel?: string;
}) {
  return (
    <header class="b-header" data-part="page-header">
      <div class="b-header-left">
        {props.lead}
        <h1
          class="b-header-title"
          data-part="page-title"
          tabIndex={props.focusable ? -1 : undefined}
          aria-label={props.titleLabel}
        >
          {props.title}
        </h1>
        {props.scope && (
          <span class="b-header-scope" data-part="page-scope">
            {props.scope}
          </span>
        )}
      </div>
      <div class="b-header-right">
        {props.freshness && (
          <span class="b-header-freshness" data-part="freshness" aria-live="polite">
            {props.freshness}
          </span>
        )}
        {props.controls && <span class="b-header-controls">{props.controls}</span>}
        {props.action && <span class="b-header-action">{props.action}</span>}
      </div>
    </header>
  );
}
