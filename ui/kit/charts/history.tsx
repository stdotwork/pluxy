import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { useWidth } from "./frame";

export interface HistoryPoint {
  at: number;
  value: number;
}

const PAD = 2;

export function historyPath(
  points: readonly HistoryPoint[],
  x: (at: number) => number,
  y: (value: number) => number,
  to: number,
): string {
  const parts = points.map((p, i) => {
    const before = points[i - 1];
    const px = x(p.at).toFixed(1);
    const py = y(p.value).toFixed(1);
    if (!before) return `M${px},${py}`;
    return p.value > before.value ? `H${px}V${py}` : `L${px},${py}`;
  });
  const last = points.at(-1);
  if (last && last.at < to) parts.push(`H${x(to).toFixed(1)}`);
  return parts.join("");
}

export function heldAt(points: readonly HistoryPoint[], at: number): HistoryPoint | undefined {
  return points.filter((p) => p.at <= at).at(-1) ?? points[0];
}

export function HistoryLine(props: {
  points: readonly HistoryPoint[];
  from: number;
  to: number;
  top: number;
  label: string;
  start: ComponentChildren;
  end: ComponentChildren;
  read: (point: HistoryPoint) => string;
  height?: number;
}) {
  const { points, from, to } = props;
  const H = props.height ?? 40;
  const [box, W] = useWidth(300, 80);
  const [at, setAt] = useState<number>();
  const x = (v: number) => ((v - from) / Math.max(1, to - from)) * W;
  const y = (v: number) => H - PAD - (Math.max(0, Math.min(v, props.top)) / props.top) * (H - PAD * 2);
  const line = historyPath(points, x, y, to);
  const first = points[0];
  if (!first) return null;
  const held = at === undefined ? undefined : heldAt(points, at);
  return (
    <div class="ch-history" data-part="chart-history">
      <div class="ch-history-plot" ref={box}>
        <svg
          viewBox={`0 0 ${W} ${H}`}
          width={W}
          height={H}
          role="img"
          aria-label={props.label}
          onPointerMove={(e) => {
            const rect = e.currentTarget.getBoundingClientRect();
            setAt(from + ((e.clientX - rect.left) / Math.max(1, rect.width)) * (to - from));
          }}
          onPointerLeave={() => setAt(undefined)}
        >
          <line class="ch-axis" x1={0} x2={W} y1={H - 0.5} y2={H - 0.5} />
          <path class="ch-history-area" d={`${line}V${H}H${x(first.at).toFixed(1)}Z`} />
          <path class="ch-history-line" d={line} />
          {held && at !== undefined && (
            <>
              <line class="ch-history-at" x1={x(at)} x2={x(at)} y1={0} y2={H} />
              <circle class="ch-history-dot" cx={x(at)} cy={y(held.value)} r={3} />
            </>
          )}
        </svg>
      </div>
      <p class="ch-history-foot" aria-hidden="true">
        {held ? (
          <span class="ch-history-read">{props.read(held)}</span>
        ) : (
          <>
            <span>{props.start}</span>
            <span>{props.end}</span>
          </>
        )}
      </p>
    </div>
  );
}
