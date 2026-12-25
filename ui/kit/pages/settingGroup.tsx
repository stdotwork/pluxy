import type { ComponentChildren } from "preact";
import { Info } from "../base/info";
import { Icon } from "../icons";
import { strings } from "../strings";

const t = strings("settingGroup", {
  more: "Advanced",
  changed: "{count} changed",
});

export function SettingsColumn(props: {
  children: ComponentChildren;
  class?: string;
  width?: "reading" | "full";
}) {
  return (
    <div
      class={props.class ? `settings-column ${props.class}` : "settings-column"}
      data-part="settings-column"
      data-width={props.width ?? "reading"}
    >
      {props.children}
    </div>
  );
}

export function MoreSettings(props: { changed?: number; children: ComponentChildren }) {
  return (
    <details class="setting-more">
      <summary>
        <Icon name="chevron" size={14} />
        {t("more")}
        {props.changed ? (
          <span class="setting-more-changed">{t("changed", { count: String(props.changed) })}</span>
        ) : null}
      </summary>
      <div class="setting-more-list">{props.children}</div>
    </details>
  );
}

export function SettingGroup(props: {
  title?: string;
  about?: ComponentChildren;
  actions?: ComponentChildren;
  id?: string;
  card?: boolean;
  children: ComponentChildren;
}) {
  return (
    <section class="setting-group" data-part="settings-section" id={props.id} aria-label={props.title}>
      {(props.title || props.actions) && (
        <header class="setting-group-head">
          {props.title && (
            <h2>
              {props.title}
              {props.about && <Info label={props.title}>{props.about}</Info>}
            </h2>
          )}
          {props.actions && <div class="actions">{props.actions}</div>}
        </header>
      )}
      {props.about && !props.title && <p class="setting-group-about">{props.about}</p>}
      {props.card === false ? (
        <div class="setting-group-body">{props.children}</div>
      ) : (
        <div class="setting-group-card" data-part="setting-card">
          {props.children}
        </div>
      )}
    </section>
  );
}
