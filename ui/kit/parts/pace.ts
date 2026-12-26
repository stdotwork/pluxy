import type { Account, QuotaLimit } from "../api";
import { strings } from "../strings";
import { clockText } from "../time";

const t = strings("quotaPace", {
  enough: "Should last until reset",
  short: "May run out around {when}",
  estimate: "Estimate · {outlook}",
});

export function quotaPace(account: Account, limit: QuotaLimit, now: number) {
  const q = account.quota;
  const at = q?.estimated_depletion?.[limit.id];
  if (!q || !at || !limit.resets_at || account.disabled || account.no_quota) return;
  const read = Date.parse(q.fetched_at);
  if (!(read <= now && now - read <= 30 * 60_000)) return;
  const current = q.quota.limits.find((l) => l.id === limit.id);
  if (current?.resets_at !== limit.resets_at || current.used_percent !== limit.used_percent) return;
  const reset = limit.resets_at * 1000;
  const end = at * 1000;
  if (reset <= now || end <= now) return;
  const short = end < reset;
  const outlook = short ? t("short", { when: clockText(end, now) }) : t("enough");
  return { short, end, reset, outlook, estimate: t("estimate", { outlook }) };
}
