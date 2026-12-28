export const count = (n: number) => n.toLocaleString("en");

export function Hours(props: { hourly: readonly number[]; top: number }) {
  return (
    <span class="dnet-hours" aria-hidden="true">
      {props.hourly.map((n, i) => (
        <span
          key={i}
          data-empty={n === 0 ? "" : undefined}
          style={{ height: `${n === 0 ? 0 : Math.max(8, (n / Math.max(1, props.top)) * 100)}%` }}
        />
      ))}
    </span>
  );
}
