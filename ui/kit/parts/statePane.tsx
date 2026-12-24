import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { Button, EmptyRecipe, LinkButton, SkeletonBars } from "../base";
import { Icon, type IconName } from "../icons";
import { usePrivacy } from "../privacy";
import type { ReadName } from "../reads";
import { useSaidInHeader } from "../refresh";
import { strings } from "../strings";
import { clockText } from "../time";
import { BUSY_SHOWS_AFTER_MS, type Loaded, Notice } from "../ui";

const t = strings("parts.statePane", {
  tryAgain: "Try again",
  details: "Details",
  stale: "Could not refresh. Showing what pluxy said at {time}.",
});

export const tryAgainWord = () => t("tryAgain");

export interface PaneAction {
  label: string;
  onClick?: () => unknown;
  href?: string;
  disabled?: boolean;
}

function PaneButton(props: { action: PaneAction; variant: "primary" | "secondary" }) {
  const a = props.action;
  if (a.href !== undefined) {
    return (
      <LinkButton size="small" variant={props.variant} href={a.href}>
        {a.label}
      </LinkButton>
    );
  }
  return (
    <Button size="small" variant={props.variant} onClick={a.onClick} disabled={a.disabled}>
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
  return <SkeletonBars rows={props.rows ?? 3} />;
}

type PaneProps = {
  kind: "loading" | "empty" | "failed";
  title: string;
  children?: ComponentChildren;
  details?: string;
  primary?: PaneAction;
  secondary?: PaneAction;
  mark?: IconName;
  rows?: number;
};

function LoadingPane(props: PaneProps) {
  const shown = useShownAfter(BUSY_SHOWS_AFTER_MS);
  return (
    <section class="state-pane" data-part="state-pane" data-kind="loading" role="status" aria-busy="true">
      <span class="b-hidden">{props.title}</span>
      {props.children && <div class="state-pane-text">{props.children}</div>}
      {shown && (props.rows ?? 3) > 0 && <SkeletonBars rows={props.rows ?? 3} />}
    </section>
  );
}

export function StatePane(props: PaneProps) {
  const p = usePrivacy();
  if (props.kind === "loading") return <LoadingPane {...props} />;
  const actions = (props.primary || props.secondary) && (
    <div class="state-pane-actions">
      {props.primary && <PaneButton action={props.primary} variant="primary" />}
      {props.secondary && <PaneButton action={props.secondary} variant="secondary" />}
    </div>
  );
  const details = props.details && (
    <details class="state-pane-details">
      <summary>{t("details")}</summary>
      <pre class="mono">{p.text(props.details)}</pre>
    </details>
  );
  if (props.kind === "empty") {
    return (
      <EmptyRecipe
        class="state-pane"
        part="state-pane"
        kind="empty"
        icon={props.mark}
        heading="h2"
        title={props.title}
        line={props.children}
        more={details}
        action={actions}
      />
    );
  }
  const mark = props.mark ?? "needsYou";
  return (
    <section class="state-pane" data-part="state-pane" data-kind="failed" role="alert">
      <div class="state-pane-head">
        <span class="state-pane-mark">
          <Icon name={mark} />
        </span>
        <h2 class="state-pane-title">{props.title}</h2>
      </div>
      {props.children && <div class="state-pane-text">{props.children}</div>}
      {details}
      {actions}
    </section>
  );
}

export const staleWords = (at?: number) =>
  t("stale", { time: at === undefined ? "?" : clockText(at, Date.now()) });

export function StaleNotice(props: {
  of?: readonly { what?: ReadName }[];
  at?: number;
  error?: string;
  onRetry: () => unknown;
}) {
  const p = usePrivacy();
  const whats = (props.of ?? []).map((read) => read.what);
  const said = useSaidInHeader(whats.filter((what) => what !== undefined));
  if (said && !whats.includes(undefined)) return null;
  return (
    <div class="stale-notice" title={p.text(props.error)}>
      <Notice tone="warn">
        {staleWords(props.at)}{" "}
        <Button size="small" onClick={props.onRetry}>
          {t("tryAgain")}
        </Button>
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
      {l.phase === "failed" && (
        <StaleNotice of={[l]} at={seen.current.at} error={l.error} onRetry={l.reload} />
      )}
      {props.isEmpty(l.data) ? props.empty : props.children(l.data)}
    </>
  );
}
