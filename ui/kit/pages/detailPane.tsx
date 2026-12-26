import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";
import { Button } from "../base";
import { strings } from "../strings";

const t = strings("detailPane", {
  details: "Details: {name}",
  close: "Close details",
});

export function Panel(props: {
  name: string;
  back: string;
  close: () => void;
  head: ComponentChildren;
  children: ComponentChildren;
}) {
  const pane = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    const at = pane.current;
    const main = at?.parentElement?.querySelector<HTMLElement>(".dsplit-main");
    if (at && main && main.getClientRects().length === 0) {
      at.focus({ preventScroll: true });
      at.scrollIntoView?.({ block: "start" });
    }
  }, []);
  return (
    <aside
      class="dpane"
      data-part="detail"
      aria-label={t("details", { name: props.name })}
      tabIndex={-1}
      ref={pane}
      onKeyDown={(e) => {
        if (e.key !== "Escape" || e.defaultPrevented) return;
        if (e.target instanceof Element && e.target.closest("dialog")) return;
        e.preventDefault();
        props.close();
      }}
    >
      <div class="dpane-back">
        <Button variant="ghost" icon="arrowLeft" onClick={props.close}>
          {props.back}
        </Button>
      </div>
      <header class="dpane-head">
        <div class="dpane-title">{props.head}</div>
        <Button variant="ghost" size="small" icon="close" label={t("close")} onClick={props.close} />
      </header>
      {props.children}
    </aside>
  );
}

export function Section(props: { title: string; end?: ComponentChildren; children: ComponentChildren }) {
  return (
    <section class="dpane-section" aria-label={props.title}>
      <header>
        <h3>{props.title}</h3>
        {props.end}
      </header>
      {props.children}
    </section>
  );
}
