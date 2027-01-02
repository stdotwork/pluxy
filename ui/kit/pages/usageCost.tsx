import type { UsageGroup } from "../api";
import { exactMoney } from "../parts/cost";
import { strings } from "../strings";
import { figure } from "./usageNames";
import { amountOf } from "./usageView";

const t = strings("usage.cost", {
  unpriced: "{count} unpriced",
  covered: "{amount} at API prices. Your subscriptions cover it, so you do not pay this.",
});

type Cost = "perUse" | "inPlan";
type Totals = Omit<UsageGroup, "name">;

export function unpricedNote(group: Totals, measure: Cost) {
  const plan = group.unpriced_subscription_requests ?? 0;
  const count = measure === "perUse" ? (group.unpriced_requests ?? 0) - plan : plan;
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
