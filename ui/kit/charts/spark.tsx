const W = 100;
const PAD = 2;

export function sparkLine(values: readonly number[], top: number, height: number): string {
  const step = values.length > 1 ? W / (values.length - 1) : 0;
  const at = values.map((v) => height - PAD - (Math.max(0, v) / Math.max(top, 1e-9)) * (height - PAD * 2));
  const rise = at.map((y, i) => {
    const before = y - (at[i - 1] ?? y);
    const after = (at[i + 1] ?? y) - y;
    return before * after <= 0 ? 0 : (2 * before * after) / (before + after);
  });
  const n = (v: number) => v.toFixed(2);
  return at
    .map((y, i) => {
      if (i === 0) return `M0.00,${n(y)}`;
      const x = i * step;
      const from = (at[i - 1] ?? y) + (rise[i - 1] ?? 0) / 3;
      return `C${n(x - (step * 2) / 3)},${n(from)} ${n(x - step / 3)},${n(y - (rise[i] ?? 0) / 3)} ${n(x)},${n(y)}`;
    })
    .join("");
}

export function Spark(props: {
  values: readonly number[];
  before?: readonly number[];
  label: string;
  colour?: string;
  height?: number;
}) {
  const height = props.height ?? 36;
  const top = Math.max(0, ...props.values, ...(props.before ?? []));
  const line = sparkLine(props.values, top, height);
  const slots = Math.max(props.values.length, props.before?.length ?? 0);
  const share = slots > 1 ? (props.values.length - 1) / (slots - 1) : 1;
  return (
    <svg
      class="ch-spark"
      data-part="chart-spark"
      viewBox={`0 0 ${W} ${height}`}
      height={height}
      preserveAspectRatio="none"
      role="img"
      aria-label={props.label}
      style={props.colour ? { "--ch-colour": props.colour } : undefined}
    >
      {props.before && props.before.length > 1 && (
        <path class="ch-spark-before" d={sparkLine(props.before, top, height)} />
      )}
      {props.values.length > 1 && (
        <g transform={`scale(${share.toFixed(4)} 1)`}>
          <path class="ch-spark-area" d={`${line}L${W},${height}L0,${height}Z`} />
          <path class="ch-spark-line" d={line} />
        </g>
      )}
    </svg>
  );
}
