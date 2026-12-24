import type { ComponentChildren } from "preact";
import { Icon, type IconName } from "../icons";

export interface Crumb {
  label: string;
  href: string;
  name?: string;
}

export function PageHeader(props: {
  title: string;
  icon?: IconName;
  crumbs?: Crumb[];
  lead?: ComponentChildren;
  scope?: ComponentChildren;
  controls?: ComponentChildren;
  view?: ComponentChildren;
  action?: ComponentChildren;
  end?: ComponentChildren;
  refresh?: ComponentChildren;
  focusable?: boolean;
  titleLabel?: string;
}) {
  const crumbs = props.crumbs ?? [];
  const icon = props.icon && <Icon name={props.icon} />;
  return (
    <header class="b-header" data-part="page-header" data-crumbs={crumbs.length > 0 ? "" : undefined}>
      <div class="b-header-left">
        {props.lead}
        {crumbs.length > 0 && (
          <span class="b-crumbs" data-part="page-crumbs">
            {icon && <span class="b-header-icon">{icon}</span>}
            {crumbs.map((c) => (
              <span class="b-crumb" key={c.href}>
                <a href={c.href} aria-label={c.name}>
                  {c.label}
                </a>
                <Icon name="chevron" size={14} />
              </span>
            ))}
          </span>
        )}
        <h1
          class="b-header-title"
          data-part="page-title"
          tabIndex={props.focusable ? -1 : undefined}
          aria-label={props.titleLabel}
        >
          {crumbs.length === 0 && icon && <span class="b-header-icon">{icon}</span>}
          <span class="b-header-text">{props.title}</span>
        </h1>
        {props.scope && (
          <span class="b-header-scope" data-part="page-scope">
            {props.scope}
          </span>
        )}
      </div>
      <div class="b-header-right">
        {props.action && <span class="b-header-action">{props.action}</span>}
        {props.controls && <span class="b-header-controls">{props.controls}</span>}
        {props.view && (
          <span class="b-header-view" data-part="header-view">
            {props.view}
          </span>
        )}
        {props.end && <span class="b-header-end">{props.end}</span>}
        {props.refresh}
      </div>
    </header>
  );
}
