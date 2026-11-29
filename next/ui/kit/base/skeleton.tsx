import type { ComponentChildren } from "preact";
import { strings } from "../strings";
import { type Timers, useDelayedLoading } from "./loading";

const t = strings("base.skeleton", { loading: "Loading" });

export function Skeleton(props: { lines?: number; width?: string }) {
  const lines = Math.max(1, props.lines ?? 1);
  return (
    <span class="b-skeleton" data-part="skeleton" aria-hidden="true">
      {Array.from({ length: lines }, (_, i) => (
        <span
          class="b-skeleton-line"
          style={{ width: i === lines - 1 && lines > 1 ? "62%" : (props.width ?? "100%") }}
        />
      ))}
    </span>
  );
}

export function Loading(props: {
  loading: boolean;
  placeholder?: ComponentChildren;
  timers?: Timers;
  children: ComponentChildren;
}) {
  const shown = useDelayedLoading(props.loading, props.timers);
  if (shown)
    return (
      <div class="b-loading" role="status" aria-label={t("loading")}>
        {props.placeholder ?? <Skeleton lines={3} />}
      </div>
    );
  if (props.loading) return <div class="b-loading" aria-busy="true" />;
  return <>{props.children}</>;
}
