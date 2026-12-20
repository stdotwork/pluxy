export type SkeletonShape = "block" | "line" | "card" | "round";

export function Skeleton(props: { width?: string; height?: string; shape?: SkeletonShape }) {
  const style: Record<string, string> = {};
  if (props.width) style["--b-sk-w"] = props.width;
  if (props.height) style["--b-sk-h"] = props.height;
  return (
    <i class="b-skeleton" data-part="skeleton" data-shape={props.shape} style={style} aria-hidden="true" />
  );
}

export function SkeletonRows(props: { rows: number; height?: string; label: string }) {
  return (
    <div class="b-skeleton-rows" role="status" aria-busy="true" aria-label={props.label}>
      {Array.from({ length: props.rows }, (_, i) => (
        <Skeleton key={i} height={props.height ?? "36px"} />
      ))}
    </div>
  );
}
