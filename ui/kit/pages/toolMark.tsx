import { useColourBook } from "../charts";
import { ProviderMark } from "../parts";
import { toolMarkKind } from "./tools.helpers";

export function ToolMark(props: { id: string; name?: string; size?: "medium" | "large" }) {
  const mark = toolMarkKind(props.id, props.name);
  const colours = useColourBook();
  const size = props.size ?? "medium";
  if (mark.kind === "provider") {
    return (
      <span class="tool-mark-tile" data-tool-mark={props.id} data-size={size} aria-hidden="true">
        <ProviderMark extension={mark.extension} size="medium" />
      </span>
    );
  }
  if (mark.kind === "opencode") {
    return (
      <span class="tool-mark-tile" data-tool-mark="opencode" data-size={size} aria-hidden="true">
        <svg viewBox="0 0 24 24" focusable="false" aria-hidden="true">
          <rect
            x="5"
            y="4"
            width="14"
            height="16"
            rx="2.5"
            fill="none"
            stroke="currentColor"
            stroke-width="3"
          />
          <rect x="9.5" y="9" width="5" height="6" rx="0.75" fill="currentColor" opacity="0.28" />
        </svg>
      </span>
    );
  }
  if (mark.kind === "pi") {
    return (
      <span class="tool-mark-tile" data-tool-mark={props.id} data-size={size} aria-hidden="true">
        <svg viewBox="0 0 24 24" focusable="false" aria-hidden="true">
          <path
            d="M5 7h14M9.5 7v10.5M14.5 7v8.5c0 1.2.8 2 2 2"
            fill="none"
            stroke="currentColor"
            stroke-width="2.4"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
      </span>
    );
  }
  return (
    <span
      class="tool-mark-tile tool-mark-initial"
      data-tool-mark={props.id}
      data-size={size}
      data-series={colours.slotOf("tool", props.id)}
      aria-hidden="true"
    >
      {mark.letter}
    </span>
  );
}

export const toolHref = (id: string) => `#/tools/${encodeURIComponent(id)}`;
