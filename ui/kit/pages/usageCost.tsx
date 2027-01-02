import type { UsageGroup } from "../api";
import { exactMoney } from "../parts/cost";
import { strings } from "../strings";
import { figure } from "./usageNames";
import { amountOf, type Measure, unpricedCount } from "./usageView";

const t = strings("usage.cost", {
  unpriced: "{count} unpriced",
  missing: "Missing prices",
  partial: "{amount} · {note}",
  covered: "{amount} at API prices. Your subscriptions cover it, so you do not pay this.",
});

type Cost = "perUse" | "inPlan";
type Totals = Omit<UsageGroup, "name">;

export const missingPricesLabel = () => t("missing");

export function priceLabel(amount: number, measure: Measure, missing: number) {
  if (!missing) return;
  const note = t("unpriced", { count: missing.toLocaleString() });
  return amount ? t("partial", { amount: figure(amount, measure), note }) : note;
}

export function unpricedNote(group: Totals, measure: Cost) {
  const count = unpricedCount(group, measure);
  return count > 0 ? t("unpriced", { count: count.toLocaleString() }) : "";
}

export function UsageCost({
  group,
  measure,
  showZero,
}: {
  group: Totals;
  measure: Cost;
  showZero?: boolean;
}) {
  const amount = amountOf(group, measure);
  const note = unpricedNote(group, measure);
  if (!amount && !note && !showZero) return <>—</>;
  const exact = exactMoney(amount);
  const title = measure === "inPlan" ? t("covered", { amount: exact }) : exact;
  return (
    <span>
      {(amount > 0 || !note) && <span title={title}>{figure(amount, measure)}</span>}
      {note && <small class="usage-unpriced-count">{note}</small>}
    </span>
  );
}
