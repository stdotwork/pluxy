import { money } from "../parts/cost";
import { strings } from "../strings";
import { requestsHref } from "./activity";
import type { UsageRead } from "./usageRead";
import { costDriver, hourName, spanFilters, unpricedCount } from "./usageView";

const t = strings("usage.costDriver", {
  title: "What drove the cost",
  higher: "{model} had the biggest estimated increase, up {extra} to {amount} compared with the day before.",
  highest: "{model} accounted for {amount} of the {total} in estimated API costs.",
  partial: "Using known prices, {model} cost about {amount}.",
  peak: "Estimated costs across all models peaked at {amount} from {hour}.",
  peakSelected: "Estimated costs peaked at {amount} from {hour}.",
  missing: { one: "One request has no price.", other: "{count} requests have no price." },
  inspect: "See the model’s requests",
});

export function CostDriver({ read, compared }: { read: UsageRead; compared: boolean }) {
  const u = read.now;
  const missing = unpricedCount(u, "perUse");
  const before = compared && !missing && !unpricedCount(read.before, "perUse") ? read.before : undefined;
  const driver = costDriver(u, before);
  if (!driver) return null;
  const { model, amount, increase, peak } = driver;
  const hour = u.series[peak];
  return (
    <section class="usage-driver" data-part="cost-driver">
      <h2>{t("title")}</h2>
      <p>
        {missing > 0
          ? t("partial", { model, amount: money(amount) })
          : increase !== undefined
            ? t("higher", { model, amount: money(amount), extra: money(increase) })
            : t("highest", { model, amount: money(amount), total: money(u.cost_usd ?? 0) })}{" "}
        {!missing &&
          hour &&
          t(read.view.picks.model ? "peakSelected" : "peak", {
            hour: hourName(read.span.starts[peak] ?? new Date(hour.start)),
            amount: money(hour.cost_usd ?? 0),
          })}{" "}
        {missing > 0 && t("missing", { count: missing })}
      </p>
      <a href={requestsHref({ ...spanFilters(read.view, read.span), model })}>{t("inspect")}</a>
    </section>
  );
}
