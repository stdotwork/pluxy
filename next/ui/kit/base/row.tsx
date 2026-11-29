import type { ComponentChildren } from "preact";

export type RowOpen =
  | { kind: "link"; href: string }
  | { kind: "button"; onOpen: () => void }
  | { kind: "none" };

function Title(props: { open: RowOpen; selected?: boolean; children: ComponentChildren }) {
  const { open } = props;
  if (open.kind === "link")
    return (
      <a class="b-row-title b-row-hit" href={open.href} aria-current={props.selected ? "true" : undefined}>
        {props.children}
      </a>
    );
  if (open.kind === "button")
    return (
      <button
        type="button"
        class="b-row-title b-row-hit"
        aria-pressed={props.selected ? "true" : "false"}
        onClick={open.onOpen}
      >
        {props.children}
      </button>
    );
  return <span class="b-row-title">{props.children}</span>;
}

export function Row(props: {
  title: ComponentChildren;
  detail?: ComponentChildren;
  leading?: ComponentChildren;
  aside?: ComponentChildren;
  actions?: ComponentChildren;
  open?: RowOpen;
  selected?: boolean;
  quiet?: boolean;
}) {
  return (
    <div
      class="b-row"
      data-part="row"
      data-selected={props.selected ? "" : undefined}
      data-quiet={props.quiet ? "" : undefined}
      data-has-actions={props.actions ? "" : undefined}
      data-opens={props.open && props.open.kind !== "none" ? "" : undefined}
    >
      {props.leading && <span class="b-row-leading">{props.leading}</span>}
      <span class="b-row-text">
        <Title open={props.open ?? { kind: "none" }} selected={props.selected}>
          {props.title}
        </Title>
        {props.detail && <span class="b-row-detail">{props.detail}</span>}
      </span>
      {(props.aside || props.actions) && (
        <span class="b-row-right">
          {props.aside && <span class="b-row-aside">{props.aside}</span>}
          {props.actions && (
            <span class="b-row-actions" data-part="row-actions">
              {props.actions}
            </span>
          )}
        </span>
      )}
    </div>
  );
}
