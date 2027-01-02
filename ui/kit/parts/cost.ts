import type { AppliedPrice, UsageEvent } from "../api/usageEvents";
import { strings } from "../strings";

const t = strings("parts.cost", {
  under: "<{amount}",
  perMillion: "{rates} per million tokens",
  rateIn: "{rate} in",
  rateOut: "{rate} out",
  rateCached: "{rate} cached",
  rateCacheWrite: "{rate} cache writes",
  rateHour: "{rate} one-hour cache writes",
  tools: "{amount} for tools",
  media: "{amount} for media above the text rate",
  multiplier: "{factor}× service rate",
  rateReasoning: "{rate} thinking",
  above: "the rate for prompts over {tokens} tokens",
  from: "from {source}",
  reported: "the cost the upstream reported",
});

const usd = (digits: Intl.NumberFormatOptions) =>
  new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", ...digits });

const cents = usd({ minimumFractionDigits: 2, maximumFractionDigits: 2 });
const small = usd({ maximumSignificantDigits: 2 });
const smallMoney = (amount: number) =>
  small.format(amount).replace(/\.(\d)$/, (_, digit: string) => `.${digit}0`);
const exact = usd({ minimumFractionDigits: 2, maximumFractionDigits: 9 });
const rate = usd({ minimumFractionDigits: 2, maximumFractionDigits: 4 });

const SMALLEST = 0.0001;

export function money(amount: number): string {
  if (amount === 0) return cents.format(0);
  if (amount < SMALLEST) return t("under", { amount: smallMoney(SMALLEST) });
  if (amount >= 0.01) return cents.format(amount);
  return smallMoney(amount);
}

export const exactMoney = (amount: number): string => exact.format(amount);

export type RequestCost =
  | { kind: "charged"; usd: number }
  | { kind: "subscription"; usd: number }
  | { kind: "unpriced" }
  | { kind: "none" };

export const coveredByPlan = (e: Pick<UsageEvent, "account_kind" | "paid_extra">) =>
  e.account_kind === "oauth" && !e.paid_extra;

export function requestCost(
  e: Pick<UsageEvent, "cost_usd" | "cost_missing" | "account_kind" | "paid_extra">,
): RequestCost {
  if (e.cost_usd !== undefined)
    return coveredByPlan(e)
      ? { kind: "subscription", usd: e.cost_usd }
      : { kind: "charged", usd: e.cost_usd };
  return e.cost_missing === "no_price" ? { kind: "unpriced" } : { kind: "none" };
}

export const estimatedCost = (e: UsageEvent) =>
  e.cost_usd !== undefined && !e.cost_source && (e.cost_estimated || !!e.price);

export function noTokens(e: UsageEvent): boolean {
  const tokens = e.tokens ?? {};
  if (Object.values(tokens).some((n) => n > 0)) return false;
  return (
    e.cost_missing === "no_tokens" ||
    tokens.total_tokens === 0 ||
    (tokens.input_tokens === 0 && tokens.output_tokens === 0)
  );
}

export function priceLine(e: Pick<UsageEvent, "price" | "cost_source">): string | undefined {
  if (e.price) return priceText(e.price);
  return e.cost_source === "upstream" ? t("reported") : undefined;
}

export function priceText(p: AppliedPrice): string {
  const rates = [t("rateIn", { rate: rate.format(p.input) }), t("rateOut", { rate: rate.format(p.output) })];
  if (p.cache_read !== undefined) rates.push(t("rateCached", { rate: rate.format(p.cache_read) }));
  if (p.cache_write !== undefined) rates.push(t("rateCacheWrite", { rate: rate.format(p.cache_write) }));
  if (p.cache_write_1h !== undefined) rates.push(t("rateHour", { rate: rate.format(p.cache_write_1h) }));
  if (p.reasoning !== undefined) rates.push(t("rateReasoning", { rate: rate.format(p.reasoning) }));
  const base = t("perMillion", { rates: rates.join(" · ") });
  const tier = p.above_tokens ? `, ${t("above", { tokens: p.above_tokens.toLocaleString() })}` : "";
  return [
    `${base}${tier}, ${t("from", { source: p.source })}`,
    p.multiplier && t("multiplier", { factor: p.multiplier }),
    p.media_usd && t("media", { amount: exactMoney(p.media_usd) }),
    p.tools_usd && t("tools", { amount: exactMoney(p.tools_usd) }),
  ]
    .filter(Boolean)
    .join(" · ");
}
