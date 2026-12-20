import { useEffect, useRef, useState } from "preact/hooks";
import { Popover } from "../../ui/kit/base";
import { Icon } from "../../ui/kit/icons";
import { strings } from "../../ui/kit/strings";
import { useCopy } from "../../ui/kit/ui";
import { coreName, coreTitle, type SwitcherItem } from "./frameStatus";
import type { Connection } from "./host";

const t = strings("coreSwitcher", {
  label: "pluxy in use: {name}. Change",
  menu: "pluxy in use",
  copy: "Copy",
  copied: "Copied",
  copyFailed: "Could not copy: this window may not reach the clipboard.",
  working: "Working…",
});

function Address(props: { value: string }) {
  const { state, copy } = useCopy(props.value);
  return (
    <>
      <div class="switcher-address">
        <code class="mono" title={props.value}>
          {props.value}
        </code>
        <button type="button" class="switcher-copy" onClick={copy}>
          <Icon name={state === "copied" ? "check" : "copy"} size={14} />
          <span aria-live="polite">{state === "copied" ? t("copied") : t("copy")}</span>
        </button>
      </div>
      {state === "failed" && (
        <p class="switcher-error" role="alert">
          {t("copyFailed")}
        </p>
      )}
    </>
  );
}

function Action(props: { label: string; run(): Promise<void> }) {
  const [running, setRunning] = useState(false);
  const [failed, setFailed] = useState<string>();
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );
  return (
    <>
      <button
        type="button"
        class="switcher-item"
        aria-busy={running}
        onClick={async () => {
          if (running) return;
          setRunning(true);
          setFailed(undefined);
          let why: string | undefined;
          try {
            await props.run();
          } catch (e) {
            why = e instanceof Error ? e.message : String(e);
          }
          if (!live.current) return;
          setRunning(false);
          setFailed(why);
        }}
      >
        <span>{props.label}</span>
        {running && <span class="switcher-note">{t("working")}</span>}
      </button>
      {failed !== undefined && (
        <p class="switcher-error" role="alert">
          {failed}
        </p>
      )}
    </>
  );
}

export function CoreSwitcher(props: { connection: Connection; items: SwitcherItem[] }) {
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const name = coreName(props.connection);
  const title = coreTitle(props.connection);
  const close = () => {
    setOpen(false);
    anchor.current?.focus();
  };
  return (
    <>
      <button
        ref={anchor}
        type="button"
        class="switcher"
        data-part="core-switcher"
        aria-label={t("label", { name: title })}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <Icon name={props.connection.mode === "remote" ? "globe" : "computer"} size={14} />
        <span class="switcher-name">{name}</span>
        <Icon name="updown" size={12} />
      </button>
      <Popover anchor={anchor} open={open} onClose={close} label={t("menu")}>
        <div class="switcher-menu" data-part="core-switcher-menu">
          <p class="switcher-title">{title}</p>
          {props.items.map((item) =>
            item.kind === "address" ? (
              <Address key={`a:${item.value}`} value={item.value} />
            ) : item.kind === "action" ? (
              <Action key={`r:${item.label}`} label={item.label} run={item.run} />
            ) : (
              <a key={`l:${item.href}`} class="switcher-item" href={item.href} onClick={() => setOpen(false)}>
                <span>{item.label}</span>
                <Icon name="arrow" size={14} />
              </a>
            ),
          )}
        </div>
      </Popover>
    </>
  );
}
