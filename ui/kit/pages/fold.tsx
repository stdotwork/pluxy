import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon } from "../icons";

export function Fold(props: {
  title: string;
  about?: string;
  part: string;
  open?: boolean;
  children: ComponentChildren;
}) {
  const [first] = useState(props.open);
  const box = useRef<HTMLDetailsElement>(null);
  useLayoutEffect(() => {
    if (props.open && box.current) box.current.open = true;
  }, [props.open]);
  return (
    <section aria-label={props.title} data-part={props.part}>
      <details class="fold" open={first} ref={box}>
        <summary>
          <span class="fold-chevron" aria-hidden="true">
            <Icon name="chevron" size={12} />
          </span>
          <h2>{props.title}</h2>
          {props.about && <span class="fold-about">{props.about}</span>}
        </summary>
        <div class="fold-body">{props.children}</div>
      </details>
    </section>
  );
}
