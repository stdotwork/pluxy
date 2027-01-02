import { useEffect, useRef, useState } from "preact/hooks";
import { Popover } from "../../ui/kit/base";
import { Icon, type IconName } from "../../ui/kit/icons";
import { type Privacy, usePrivacy } from "../../ui/kit/privacy";
import type { CoreStatus } from "../../ui/kit/sidebar";
import { strings } from "../../ui/kit/strings";
import { useCopy } from "../../ui/kit/ui";
import { noAnswer, plainError, shownAddress } from "./connectionCopy";
import { coreName, coreTitle, type SwitcherItem, type Views, viewsOf } from "./frameStatus";
import type { Connection } from "./host";

const t = strings("coreSwitcher", {
  label: "pluxy in use: {name}. Change",
  menu: "pluxy in use",
  copy: "Copy",
  copied: "Copied",
  copyFailed: "Could not copy: this window may not reach the clipboard.",
  working: "Working…",
  view: "Showing {view}. Change",
  views: "Views",
  thisDevice: "This device",
  homeView: "Your home",
  homeOf: "Your home, {name}",
  reportFailed: "Could not open your home. Check the link in Devices.",
  homeFailed: "Could not open your home. {reason} Still showing this device.",
  homeFailedAt: "Could not open your home at {host}. {reason} Still showing this device.",
});

function Address(props: { value: string; home?: string }) {
  const shown = shownAddress(props.value, usePrivacy(), props.home);
  const { state, copy } = useCopy(props.value);
  return (
    <>
      <div class="switcher-address">
        <code class="mono" title={shown}>
          {shown}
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

function useRun(run: () => Promise<void>) {
  const [running, setRunning] = useState(false);
  const [failed, setFailed] = useState<string>();
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );
  const start = async () => {
    if (running) return;
    setRunning(true);
    setFailed(undefined);
    let why: string | undefined;
    try {
      await run();
    } catch (e) {
      why = e instanceof Error ? e.message : String(e);
    }
    if (!live.current) return;
    setRunning(false);
    setFailed(why);
  };
  return { running, failed, start };
}

export function HomeReport(props: {
  connection: Connection;
  link: CoreStatus;
  route: string;
  label: string;
  changed: (connection: Connection) => void;
}) {
  const views = viewsOf(props.connection, props.link, (connection) => {
    history.replaceState(null, "", props.route);
    props.changed(connection);
  });
  const { running, failed, start } = useRun(async () => views?.show("home"));
  if (views?.current !== "device") return null;
  return (
    <>
      <button type="button" class="link" onClick={start} disabled={running}>
        {running ? t("working") : props.label}
      </button>
      {failed && <span role="alert"> {t("reportFailed")}</span>}
    </>
  );
}

function Failed(props: { why?: string }) {
  return props.why === undefined ? null : (
    <p class="switcher-error" role="alert">
      {props.why}
    </p>
  );
}

function Action(props: { label: string; run(): Promise<void> }) {
  const { running, failed, start } = useRun(props.run);
  return (
    <>
      <button type="button" class="switcher-item" aria-busy={running} onClick={start}>
        <span>{props.label}</span>
        {running && <span class="switcher-note">{t("working")}</span>}
      </button>
      <Failed why={failed} />
    </>
  );
}

interface ViewRow {
  view: Views["current"];
  icon: IconName;
  label: string;
}

function viewRows(views: Views, p: Privacy): ViewRow[] {
  return [
    { view: "device", icon: "computer", label: t("thisDevice") },
    { view: "home", icon: "server", label: t("homeOf", { name: p.id(views.home) }) },
  ];
}

function ViewChoice(props: { row: ViewRow; views: Views }) {
  const { row, views } = props;
  const { running, failed, start } = useRun(() => views.show(row.view));
  const privacy = usePrivacy();
  if (row.view === views.current)
    return (
      <span class="sb-view-item" aria-current="true" data-view={row.view}>
        <Icon name={row.icon} size={14} />
        <span>{row.label}</span>
        <Icon name="check" size={14} />
      </span>
    );
  let reason = plainError(failed);
  if (row.view === "home" && reason && noAnswer(failed)) {
    const host = !privacy.on && views.homeHost;
    reason = host ? t("homeFailedAt", { host, reason }) : t("homeFailed", { reason });
  }
  return (
    <>
      <button type="button" class="sb-view-item" aria-busy={running} data-view={row.view} onClick={start}>
        <Icon name={row.icon} size={14} />
        <span>{row.label}</span>
        {running && <span class="switcher-note">{t("working")}</span>}
      </button>
      <Failed why={reason} />
    </>
  );
}

export function CoreSwitcher(props: { connection: Connection; items: SwitcherItem[]; views?: Views }) {
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const { views } = props;
  const p = usePrivacy();
  const shown = views && viewRows(views, p).find((r) => r.view === views.current);
  const name = shown ? (shown.view === "home" ? t("homeView") : shown.label) : coreName(props.connection, p);
  const title = coreTitle(props.connection, p);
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
        data-view={views?.current}
        aria-label={shown ? t("view", { view: shown.label }) : t("label", { name: title })}
        title={shown?.label}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {shown && <Icon name={shown.icon} size={14} />}
        <span class="switcher-name">{name}</span>
        <Icon name="updown" size={12} />
      </button>
      <Popover anchor={anchor} open={open} onClose={close} label={views ? t("views") : t("menu")}>
        <div class="switcher-menu" data-part="core-switcher-menu">
          {views ? (
            <div class="sb-view-menu" data-part="view-menu">
              {viewRows(views, p).map((row) => (
                <ViewChoice key={row.view} row={row} views={views} />
              ))}
            </div>
          ) : (
            <p class="switcher-title">{title}</p>
          )}
          {props.items.map((item) =>
            item.kind === "address" ? (
              <Address key={`a:${item.value}`} value={item.value} home={views?.home} />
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
