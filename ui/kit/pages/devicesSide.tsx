import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";
import { Button } from "../base";
import { strings } from "../strings";

const t = strings("devices.side", { close: "Close" });

export function DevicesSide(props: { title: string; close: () => void; children: ComponentChildren }) {
  const box = useRef<HTMLElement>(null);
  useEffect(() => {
    box.current?.scrollIntoView?.({ block: "nearest" });
  }, []);
  return (
    <aside
      class="devices-side devices-card"
      data-part="devices-side"
      aria-label={props.title}
      ref={box}
      onKeyDown={(e) => {
        if (e.key !== "Escape" || e.defaultPrevented) return;
        e.preventDefault();
        props.close();
      }}
    >
      <header>
        <h2>{props.title}</h2>
        <Button variant="ghost" size="small" icon="close" label={t("close")} onClick={props.close} />
      </header>
      {props.children}
    </aside>
  );
}
