export type SkeletonShape = "block" | "line" | "card" | "round";

export function Skeleton(props: { width?: string; height?: string; shape?: SkeletonShape }) {
  const style: Record<string, string> = {};
  if (props.width) style["--b-sk-w"] = props.width;
  if (props.height) style["--b-sk-h"] = props.height;
  return (
    <i class="b-skeleton" data-part="skeleton" data-shape={props.shape} style={style} aria-hidden="true" />
  );
}

export interface SkeletonColumn {
  width: string;
  shape?: "round" | "line";
  end?: boolean;
}

export const LIST_COLUMNS: readonly SkeletonColumn[] = [
  { width: "16px", shape: "round" },
  { width: "72px" },
  { width: "min(180px, 40%)" },
  { width: "40px", end: true },
  { width: "40px", end: true },
  { width: "40px", end: true },
];

export const ROW_COLUMNS: readonly SkeletonColumn[] = [
  { width: "24px", shape: "round" },
  { width: "min(220px, 45%)" },
  { width: "56px", end: true },
];

const WAVE = [1, 0.8, 0.9, 0.7];

export function SkeletonBars(props: {
  rows: number;
  columns?: readonly SkeletonColumn[];
  header?: boolean;
  height?: string;
}) {
  const columns = props.columns ?? ROW_COLUMNS;
  const row = (key: number, scale: number, head?: boolean) => (
    <span key={key} class="b-skeleton-row" data-head={head ? "" : undefined}>
      {columns.map((c, i) => (
        <span key={i} class="b-skeleton-cell" data-end={c.end ? "" : undefined}>
          <Skeleton
            width={c.shape === "round" || c.end ? c.width : `calc(${c.width} * ${scale})`}
            height={c.shape === "round" ? c.width : head ? "8px" : "10px"}
            shape={c.shape ?? "line"}
          />
        </span>
      ))}
    </span>
  );
  return (
    <span
      class="b-skeleton-bars"
      aria-hidden="true"
      style={props.height ? { "--b-sk-row": props.height } : undefined}
    >
      {props.header && row(-1, 0.6, true)}
      {Array.from({ length: props.rows }, (_, i) => row(i, WAVE[i % WAVE.length] ?? 1))}
    </span>
  );
}

export function SkeletonRows(props: {
  rows: number;
  label: string;
  height?: string;
  columns?: readonly SkeletonColumn[];
  header?: boolean;
  bars?: boolean;
}) {
  return (
    <div
      class="b-skeleton-rows"
      data-part="skeleton-rows"
      role="status"
      aria-busy="true"
      aria-label={props.label}
    >
      <span class="b-hidden">{props.label}</span>
      {props.bars !== false && (
        <SkeletonBars rows={props.rows} columns={props.columns} header={props.header} height={props.height} />
      )}
    </div>
  );
}
