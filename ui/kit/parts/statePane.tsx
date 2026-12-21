import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { Button as BaseButton } from "../base";
import { Icon, type IconName } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { formatTime } from "../time";
import { BUSY_SHOWS_AFTER_MS, Button, type Loaded, Notice } from "../ui";

const t = strings("parts.statePane", {
  tryAgain: "Try again",
  refresh: "Refresh",
  details: "Details",
  stale: "Could not refresh. Showing what pluxy said at {time}.",
});

export const tryAgainWord = () => t("tryAgain");

export function RefreshButton(props: { onClick: () => unknown; disabled?: boolean }) {
  return (
    <span class="refresh-action">
      <BaseButton
        size="small"
        variant="ghost"
        icon="refresh"
        onClick={props.onClick}
        disabled={props.disabled}
      >
        {t("refresh")}
      </BaseButton>
    </span>
  );
}

export interface PaneAction {
  label: string;
  onClick?: () => unknown;
  href?: string;
  disabled?: boolean;
}

function PaneButton(props: { action: PaneAction; variant: "primary" | "quiet" }) {
  const a = props.action;
  if (a.href !== undefined) {
    return (
      <a class="btn" data-part="button" data-variant={props.variant} href={a.href}>
        {a.label}
      </a>
    );
  }
  return (
    <Button variant={props.variant} onClick={a.onClick} disabled={a.disabled}>
      {a.label}
    </Button>
  );
}

export function useShownAfter(ms: number) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setShown(true), ms);
    return () => clearTimeout(timer);
  }, [ms]);
  return shown;
}

export function Placeholder(props: { rows?: number }) {
  const shown = useShownAfter(BUSY_SHOWS_AFTER_MS);
  if (!shown) return null;
  return (
    <div class="placeholder" aria-hidden="true">
      {Array.from({ length: props.rows ?? 3 }, (_, i) => (
        <i key={i} />
      ))}
    </div>
  );
}

export function StatePane(props: {
  kind: "loading" | "empty" | "failed";
  title: string;
  children?: ComponentChildren;
  details?: string;
  primary?: PaneAction;
  secondary?: PaneAction;
  mark?: IconName;
  rows?: number;
}) {
  const p = usePrivacy();
  const mark = props.mark ?? (props.kind === "failed" ? "needsYou" : undefined);
  return (
    <section
      class="state-pane"
      data-part="state-pane"
      data-kind={props.kind}
      role={props.kind === "loading" ? "status" : props.kind === "failed" ? "alert" : undefined}
      aria-busy={props.kind === "loading" ? "true" : undefined}
    >
      <div class="state-pane-head">
        {mark && (
          <span class="state-pane-mark">
            <Icon name={mark} />
          </span>
        )}
        <h2 class="state-pane-title">{props.title}</h2>
      </div>
      {props.children && <div class="state-pane-text">{props.children}</div>}
      {props.details && (
        <details class="state-pane-details">
          <summary>{t("details")}</summary>
          <pre class="mono">{p.text(props.details)}</pre>
        </details>
      )}
      {(props.primary || props.secondary) && (
        <div class="state-pane-actions">
          {props.primary && <PaneButton action={props.primary} variant="primary" />}
          {props.secondary && <PaneButton action={props.secondary} variant="quiet" />}
        </div>
      )}
      {props.kind === "loading" && <Placeholder rows={props.rows} />}
    </section>
  );
}

export const staleWords = (at?: number) =>
  t("stale", { time: at === undefined ? "?" : formatTime(at, "clock") });

export function StaleNotice(props: { at?: number; error?: string; onRetry: () => unknown }) {
  const p = usePrivacy();
  return (
    <div class="stale-notice" title={p.text(props.error)}>
      <Notice tone="warn">
        {staleWords(props.at)} <Button onClick={props.onRetry}>{t("tryAgain")}</Button>
      </Notice>
    </div>
  );
}

export function Phases<T>(props: {
  load: Loaded<T>;
  loading: string;
  failed: { title: string; help?: ComponentChildren };
  isEmpty: (data: T) => boolean;
  empty: ComponentChildren;
  rows?: number;
  children: (data: T) => ComponentChildren;
}) {
  const l = props.load;
  const seen = useRef<{ data?: T; at?: number }>({});
  if (l.phase === "ready" && seen.current.data !== l.data) seen.current = { data: l.data, at: Date.now() };
  if (l.phase === "loading") return <StatePane kind="loading" title={props.loading} rows={props.rows} />;
  if (l.phase === "failed" && (l.data === undefined || props.isEmpty(l.data))) {
    return (
      <StatePane
        kind="failed"
        title={props.failed.title}
        details={l.error}
        primary={{ label: t("tryAgain"), onClick: l.reload }}
      >
        {props.failed.help}
      </StatePane>
    );
  }
  if (l.data === undefined) return <>{props.empty}</>;
  return (
    <>
      {l.phase === "failed" && <StaleNotice at={seen.current.at} error={l.error} onRetry={l.reload} />}
      {props.isEmpty(l.data) ? props.empty : props.children(l.data)}
    </>
  );
}
