import type { ComponentChildren } from "preact";
import type { SetupClient } from "../api/setup";
import { usePrivacy } from "../privacy";
import { shownPath } from "../save";
import { stateText, stateTone } from "../states";
import { strings } from "../strings";

const t = strings("parts.toolRow", {
  unchecked: "pluxy cannot see how {tool} is set up.",
});

export function toolState(client: Pick<SetupClient, "installed" | "state">, unchecked?: boolean): string {
  if (unchecked) return "unchecked";
  if (!client.installed) return "not_installed";
  return client.state;
}

export function ToolRow(props: {
  client: SetupClient;
  unchecked?: boolean;
  reason?: string;
  action?: ComponentChildren;
  children?: ComponentChildren;
}) {
  const p = usePrivacy();
  const c = props.client;
  const state = toolState(c, props.unchecked);
  const title =
    state === "unchecked"
      ? t("unchecked", { tool: c.name })
      : state === "refused"
        ? p.text(props.reason)
        : undefined;
  const path = c.config && shownPath(c.config, p.on);
  return (
    <div class="tool-row" data-part="tool-row" data-state={state} data-open={props.children ? "" : undefined}>
      <div class="tool-line">
        <span class="tool-who">
          <span class="tool-name">{c.name}</span>
          {c.version && <span class="tool-version">{c.version}</span>}
        </span>
        <span class="tool-state">
          <span
            class="badge"
            data-part="badge"
            data-tone={stateTone(state, "tool")}
            data-state={state}
            title={title}
          >
            {stateText(state, "tool")}
          </span>
        </span>
        <span class="tool-path" title={path}>
          {path}
        </span>
        <span class="tool-action">{props.action}</span>
      </div>
      {props.children && <div class="tool-more">{props.children}</div>}
    </div>
  );
}
