import type { AppliedPrice, UsageEvent } from "../api/usageEvents";
import { strings } from "../strings";

const t = strings("parts.cost", {
  under: "<{amount}",
  perMillion: "{input} in · {output} out per million tokens",
  perMillionCache: "{input} in · {output} out · {cached} cached per million tokens",
  above: "the rate for prompts over {tokens} tokens",
  from: "from {source}",
});

const usd = (digits: Intl.NumberFormatOptions) =>
  new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", ...digits });

const whole = usd({ maximumFractionDigits: 0 });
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
  if (amount >= 1000) return whole.format(amount);
  if (amount >= 1) return cents.format(amount);
  return smallMoney(amount);
}

export const exactMoney = (amount: number): string => exact.format(amount);

export type RequestCost =
  | { kind: "charged"; usd: number }
  | { kind: "subscription"; usd: number }
  | { kind: "unpriced" }
  | { kind: "none" };

export function requestCost(e: Pick<UsageEvent, "cost_usd" | "cost_missing" | "account_kind">): RequestCost {
  if (e.cost_usd !== undefined)
    return e.account_kind === "oauth"
      ? { kind: "subscription", usd: e.cost_usd }
      : { kind: "charged", usd: e.cost_usd };
  return e.cost_missing === "no_price" ? { kind: "unpriced" } : { kind: "none" };
}

export function priceText(p: AppliedPrice): string {
  const base =
    p.cache_read !== undefined
      ? t("perMillionCache", {
          input: rate.format(p.input),
          output: rate.format(p.output),
          cached: rate.format(p.cache_read),
        })
      : t("perMillion", { input: rate.format(p.input), output: rate.format(p.output) });
  const tier = p.above_tokens ? `, ${t("above", { tokens: p.above_tokens.toLocaleString() })}` : "";
  return `${base}${tier}, ${t("from", { source: p.source })}`;
}
