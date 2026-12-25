import type { ComponentChildren } from "preact";
import { useRef } from "preact/hooks";
import { Icon } from "../icons";
import { Popover, useHoverOpen } from "./popover";

export function Info(props: { label: string; children: ComponentChildren }) {
  const anchor = useRef<HTMLButtonElement>(null);
  const hover = useHoverOpen();
  return (
    <>
      <button
        ref={anchor}
        type="button"
        class="b-info"
        data-part="info"
        aria-label={props.label}
        aria-expanded={hover.open ? "true" : "false"}
        aria-haspopup="dialog"
        onPointerEnter={hover.enter}
        onPointerLeave={hover.leave}
        onClick={(e) => {
          e.preventDefault();
          e.stopPropagation();
          hover.setOpen(!hover.open);
        }}
      >
        <Icon name="info" size={14} />
      </button>
      <Popover
        anchor={anchor}
        open={hover.open}
        onClose={() => hover.setOpen(false)}
        label={props.label}
        onPointerEnter={hover.enter}
        onPointerLeave={hover.leave}
      >
        <div class="b-info-body">{props.children}</div>
      </Popover>
    </>
  );
}
