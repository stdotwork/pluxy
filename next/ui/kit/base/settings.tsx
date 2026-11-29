import type { ComponentChildren } from "preact";
import { useId } from "preact/hooks";

export function Group(props: { title?: string; description?: string; children: ComponentChildren }) {
  const id = useId();
  return (
    <section class="b-group" data-part="group" aria-labelledby={props.title ? id : undefined}>
      {(props.title || props.description) && (
        <header class="b-group-head">
          {props.title && (
            <h2 class="b-group-title" id={id}>
              {props.title}
            </h2>
          )}
          {props.description && <p class="b-group-description">{props.description}</p>}
        </header>
      )}
      <div class="b-group-card">{props.children}</div>
    </section>
  );
}

export function SettingRow(props: {
  title: string;
  description?: string;
  control: (ids: { label: string; description?: string }) => ComponentChildren;
}) {
  const id = useId();
  const ids = { label: `${id}-t`, description: props.description ? `${id}-d` : undefined };
  return (
    <div class="b-setting" data-part="setting-row">
      <div class="b-setting-grid">
        <div class="b-setting-text">
          <span class="b-setting-title" id={ids.label}>
            {props.title}
          </span>
          {props.description && (
            <span class="b-setting-description" id={ids.description}>
              {props.description}
            </span>
          )}
        </div>
        <div class="b-setting-control">{props.control(ids)}</div>
      </div>
    </div>
  );
}
