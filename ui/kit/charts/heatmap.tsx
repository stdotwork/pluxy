import { useRef, useState } from "preact/hooks";
import { strings } from "../strings";
import { ChartTip, IncompleteKey, Numbers, useNumbers, useWidth } from "./frame";
import { heatLevel } from "./scale";

const t = strings("charts.heatmap", {
  cell: "{row}, {column}: {value}",
  less: "Less",
  more: "More",
});

export interface HeatAxis {
  key: string;
  name: string;
  tick?: string;
}

const LEVELS = [0, 1, 2, 3, 4] as const;

export function Heatmap(props: {
  label: string;
  corner: string;
  rows: readonly HeatAxis[];
  columns: readonly HeatAxis[];
  values: readonly (readonly number[])[];
  incomplete?: { label: string; counts: readonly (readonly number[])[] };
  format: (value: number, row: number, column: number) => string;
  hrefOf?: (row: number, column: number) => string | undefined;
}) {
  const { rows, columns, values, format } = props;
  const [box, width] = useWidth(720);
  const cells = useRef(new Map<string, HTMLElement>());
  const [stop, setStop] = useState<[number, number]>([0, 0]);
  const [at, setAt] = useState<{ row: number; column: number; x: number; y: number }>();
  const numbers = useNumbers();
  const top = Math.max(0, ...values.flat());
  const show = (row: number, column: number) => {
    const el = cells.current.get(`${row}:${column}`);
    if (el)
      setAt({ row, column, x: el.offsetLeft + el.offsetWidth / 2, y: el.offsetTop + el.offsetHeight + 6 });
  };
  const move = (row: number, column: number) => {
    const to = cells.current.get(`${row}:${column}`);
    if (to) to.focus();
  };
  const shown = at && {
    row: rows[at.row],
    column: columns[at.column],
    value: values[at.row]?.[at.column] ?? 0,
  };
  return (
    <div class="ch-heat" data-part="chart-heatmap">
      <div class="ch-box" ref={box}>
        <fieldset
          class="ch-heat-grid"
          aria-label={props.label}
          style={{ "--ch-columns": columns.length }}
          onPointerLeave={() => setAt(undefined)}
        >
          {rows.map((row, r) => (
            <div class="ch-heat-row" key={row.key}>
              <span class="ch-heat-name" aria-hidden="true">
                {row.tick ?? row.name}
              </span>
              {columns.map((column, c) => {
                const value = values[r]?.[c] ?? 0;
                const incomplete = (props.incomplete?.counts[r]?.[c] ?? 0) > 0;
                const href = value > 0 || incomplete ? props.hrefOf?.(r, c) : undefined;
                return (
                  <button
                    type="button"
                    role={href ? "link" : undefined}
                    data-href={href}
                    key={column.key}
                    ref={(el) => {
                      if (el) cells.current.set(`${r}:${c}`, el);
                    }}
                    class="ch-heat-cell"
                    data-incomplete={incomplete ? "" : undefined}
                    data-level={heatLevel(value, top)}
                    data-active={at?.row === r && at.column === c ? "" : undefined}
                    tabindex={stop[0] === r && stop[1] === c ? 0 : -1}
                    aria-label={t("cell", { row: row.name, column: column.name, value: format(value, r, c) })}
                    onClick={() => {
                      if (href) location.hash = href;
                    }}
                    onPointerMove={() => show(r, c)}
                    onFocus={() => {
                      setStop([r, c]);
                      show(r, c);
                    }}
                    onBlur={() => setAt(undefined)}
                    onKeyDown={(e) => {
                      if (e.key === "ArrowRight") move(r, c + 1);
                      else if (e.key === "ArrowLeft") move(r, c - 1);
                      else if (e.key === "ArrowDown") move(r + 1, c);
                      else if (e.key === "ArrowUp") move(r - 1, c);
                      else if (e.key === "Home") move(r, 0);
                      else if (e.key === "End") move(r, columns.length - 1);
                      else return;
                      e.preventDefault();
                    }}
                  />
                );
              })}
            </div>
          ))}
          <div class="ch-heat-row" aria-hidden="true">
            <span class="ch-heat-name" />
            {columns.map((column) => (
              <span class="ch-heat-tick" key={column.key}>
                {column.tick}
              </span>
            ))}
          </div>
        </fieldset>
        {at && shown?.row && shown.column && (
          <ChartTip
            title={`${shown.row.name}, ${shown.column.name}`}
            rows={[
              { id: "value", name: props.label, value: format(shown.value, at.row, at.column), strong: true },
            ]}
            x={at.x}
            y={at.y}
            width={width}
          />
        )}
      </div>
      <div class="ch-foot">
        <span class="ch-heat-scale" aria-hidden="true">
          {t("less")}
          {LEVELS.map((level) => (
            <i key={level} class="ch-heat-cell" data-level={level} />
          ))}
          {t("more")}
        </span>
        {props.incomplete && <IncompleteKey label={props.incomplete.label} />}
        {numbers.toggle}
      </div>
      {numbers.shown && (
        <Numbers
          head={props.corner}
          columns={rows.map((row) => row.name)}
          rows={columns.map((column, c) => ({
            key: column.key,
            name: column.name,
            cells: rows.map((_, r) => format(values[r]?.[c] ?? 0, r, c)),
          }))}
        />
      )}
    </div>
  );
}
