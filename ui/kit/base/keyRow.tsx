import type { ComponentChildren } from "preact";
import { Icon } from "../icons";
import { strings } from "../strings";
import { useRowTag } from "./group";
import { MenuButton, type MenuItem } from "./menu";

const t = strings("base.keyRow", {
  actions: "Actions for {name}",
  week: { one: "{count} request in the last 7 days", other: "{count} requests in the last 7 days" },
});

const SPARK_W = 64;
const SPARK_H = 16;

export function sparkPoints(days: readonly number[]): string {
  if (days.length === 0) return "";
  const top = Math.max(1, ...days);
  const step = days.length > 1 ? (SPARK_W - 2) / (days.length - 1) : 0;
  return days
    .map((n, i) => {
      const x = 1 + i * step;
      const y = SPARK_H - 1 - (Math.max(0, n) / top) * (SPARK_H - 2);
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
}

export function Sparkline(props: { days: readonly number[] }) {
  return (
    <svg
      class="b-spark"
      data-part="sparkline"
      width={SPARK_W}
      height={SPARK_H}
      viewBox={`0 0 ${SPARK_W} ${SPARK_H}`}
      aria-hidden="true"
    >
      <polyline points={sparkPoints(props.days)} />
    </svg>
  );
}

export function KeyRow(props: {
  name: string;
  masked?: string;
  lastUsed?: ComponentChildren;
  days?: readonly number[];
  actions: readonly MenuItem[];
  end?: ComponentChildren;
}) {
  const Tag = useRowTag();
  const total = props.days?.reduce((sum, n) => sum + n, 0);
  return (
    <Tag class="b-row b-key-row" data-part="key-row">
      <span class="b-key-tile" aria-hidden="true">
        <Icon name="key" size={14} />
      </span>
      <span class="b-row-main">
        <span class="b-key-name">{props.name}</span>
        {(props.masked !== undefined || props.lastUsed !== undefined) && (
          <span class="b-key-line">
            {props.masked !== undefined && <span class="b-key-masked mono">{props.masked}</span>}
            {props.lastUsed !== undefined && <span class="b-key-used">{props.lastUsed}</span>}
          </span>
        )}
      </span>
      {props.days !== undefined && total !== undefined && (
        <span class="b-key-week" title={t("week", { count: total })}>
          <Sparkline days={props.days} />
          <span class="b-key-count b-num" aria-hidden="true">
            {total.toLocaleString()}
          </span>
          <span class="b-hidden">{t("week", { count: total })}</span>
        </span>
      )}
      {props.end}
      <MenuButton label={t("actions", { name: props.name })} items={props.actions} />
    </Tag>
  );
}
