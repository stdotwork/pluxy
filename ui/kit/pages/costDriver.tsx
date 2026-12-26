import { exactMoney } from "../parts/cost";
import { strings } from "../strings";
import { hourRange } from "../time";
import { requestsHref } from "./activity";
import type { UsageRead } from "./usageRead";
import { costDriver, spanFilters } from "./usageView";

const t = strings("usage.costDriver", {
  title: "What drove the cost",
  higher: "{model} had the biggest increase, up {extra} to {amount} compared with the day before.",
  highest: "{model} accounted for {amount} of the {total} in estimated API costs.",
  peak: "Spending across all models peaked at {amount} from {hour}.",
  peakSelected: "Spending peaked at {amount} from {hour}.",
  missing: { one: "One request has no price.", other: "{count} requests have no price." },
  inspect: "See the model’s requests",
});

export function CostDriver({ read, compared }: { read: UsageRead; compared: boolean }) {
  const u = read.now;
  const missing = Math.max(0, (u.unpriced_requests ?? 0) - (u.unpriced_subscription_requests ?? 0));
  const before =
    compared &&
    read.before &&
    (read.before.unpriced_requests ?? 0) === (read.before.unpriced_subscription_requests ?? 0) &&
    !missing
      ? read.before
      : undefined;
  const driver = costDriver(u, before);
  if (!driver) return null;
  const { model, amount, increase, peak } = driver;
  const hour = u.series[peak];
  return (
    <section class="usage-driver" data-part="cost-driver">
      <h2>{t("title")}</h2>
      <p>
        {increase !== undefined
          ? t("higher", { model, amount: exactMoney(amount), extra: exactMoney(increase) })
          : t("highest", { model, amount: exactMoney(amount), total: exactMoney(u.cost_usd ?? 0) })}{" "}
        {hour &&
          t(read.view.picks.model ? "peakSelected" : "peak", {
            hour: hourRange(new Date(hour.start)),
            amount: exactMoney(hour.cost_usd ?? 0),
          })}{" "}
        {missing > 0 && t("missing", { count: missing })}
      </p>
      <a href={requestsHref({ ...spanFilters(read.view, read.span), model })}>{t("inspect")}</a>
    </section>
  );
}
