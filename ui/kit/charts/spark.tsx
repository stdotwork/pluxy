const W = 100;
const PAD = 2;

export function sparkLine(values: readonly number[], top: number, height: number): string {
  const step = values.length > 1 ? W / (values.length - 1) : 0;
  return values
    .map((v, i) => {
      const y = height - PAD - (Math.max(0, v) / Math.max(top, 1e-9)) * (height - PAD * 2);
      return `${i === 0 ? "M" : "L"}${(i * step).toFixed(2)},${y.toFixed(2)}`;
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
