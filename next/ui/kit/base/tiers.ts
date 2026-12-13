import { strings } from "../strings";

const t = strings("tiers", {
  paid: "{plan}: a subscription of about {price} a month",
  paidOf: "{service} {plan}: a subscription of about {price} a month",
  // biome-ignore lint/suspicious/noTemplateCurlyInString: {amount} is a strings() placeholder after a dollar sign, not a template
  dollars: "US${amount}",
  api: "{plan}: paid per use, with an API key",
  apiOf: "{service} {plan}: paid per use, with an API key",
  free: "{plan}: a free plan",
  freeOf: "{service} {plan}: a free plan",
  usage: "{about}, with {times} times Pro's usage",
});

export const TIER_STEPS = ["500", "200", "api", "100", "80", "50", "30", "20", "10", "3", "free"] as const;

export type TierStep = (typeof TIER_STEPS)[number];

const BETWEEN_STEPS: readonly string[] = ["15", "8", "5"];

const LADDER: readonly { price: number; step: TierStep }[] = [
  { price: 500, step: "500" },
  { price: 200, step: "200" },
  { price: 100, step: "100" },
  { price: 80, step: "80" },
  { price: 50, step: "50" },
  { price: 30, step: "30" },
  { price: 20, step: "20" },
  { price: 10, step: "10" },
  { price: 3, step: "3" },
  { price: 0, step: "free" },
];

export function isTierStep(value: unknown): value is TierStep {
  return (TIER_STEPS as readonly unknown[]).includes(value);
}

export function stepForPrice(monthly: number): TierStep | undefined {
  if (!Number.isFinite(monthly) || monthly < 0) return undefined;
  let best: { price: number; step: TierStep } | undefined;
  for (const rung of LADDER) {
    const gap = Math.abs(rung.price - monthly);
    const bestGap = best === undefined ? Number.POSITIVE_INFINITY : Math.abs(best.price - monthly);
    if (gap < bestGap || (gap === bestGap && best !== undefined && rung.price > best.price)) best = rung;
  }
  return best?.step;
}

export type PlanPrice = number | "api";

interface ProUsage {
  times: number;
}

interface KnownPlan {
  match: RegExp;
  name: string;
  price: PlanPrice;
  pro?: ProUsage;
}

export type PlanProvider = "claude" | "chatgpt" | "gemini" | "grok";

const ANY_PLAN: readonly KnownPlan[] = [
  { match: /^free$/, name: "Free", price: 0 },
  { match: /^(paid|api(\s+key)?)$/, name: "API", price: "api" },
];

const PLANS: Readonly<Record<PlanProvider, readonly KnownPlan[]>> = {
  claude: [
    { match: /^(claude\s+)?free$/, name: "Free", price: 0 },
    { match: /^(claude\s+)?pro$/, name: "Pro", price: 20 },
    { match: /^(claude\s+)?max$/, name: "Max", price: 100, pro: { times: 5 } },
    { match: /^(claude\s+)?max\s*5x$/, name: "Max 5x", price: 100, pro: { times: 5 } },
    { match: /^(claude\s+)?(ultra|max\s*20x)$/, name: "Max 20x", price: 200, pro: { times: 20 } },
    { match: /^(claude\s+)?team$/, name: "Team", price: 30 },
    { match: /^api(\s+key)?$/, name: "API", price: "api" },
  ],
  chatgpt: [
    { match: /^(chatgpt[\s_]+)?(free|guest|free[\s_]workspace)$/, name: "Free", price: 0 },
    { match: /^(chatgpt[\s_]+)?go$/, name: "Go", price: 8 },
    { match: /^(chatgpt[\s_]+)?plus$/, name: "Plus", price: 20 },
    { match: /^(chatgpt[\s_]+)?pro[\s_]*100$/, name: "Pro", price: 100 },
    { match: /^(chatgpt[\s_]+)?pro[\s_]*lite$/, name: "Pro Lite", price: 100 },
    { match: /^(chatgpt[\s_]+)?pro[\s_]*500$/, name: "Pro", price: 500 },
    { match: /^(chatgpt[\s_]+)?pro[\s_]*max$/, name: "Pro Max", price: 500 },
    { match: /^(chatgpt[\s_]+)?pro([\s_]*200)?$/, name: "Pro", price: 200 },
    { match: /^(chatgpt[\s_]+)?team$/, name: "Team", price: 30 },
    {
      match: /^(chatgpt[\s_]+)?(self[\s_]serve[\s_])?business([\s_]usage[\s_]based)?$/,
      name: "Business",
      price: 30,
    },
    { match: /^api(\s+key)?$/, name: "API", price: "api" },
  ],
  gemini: [
    { match: /^free$/, name: "Free", price: 0 },
    { match: /^(google\s+ai\s+)?pro$/, name: "Pro", price: 20 },
    { match: /^(google\s+ai\s+)?ultra$/, name: "Ultra", price: 200 },
    { match: /^(google\s+ai\s+)?ultra\s+lite$/, name: "Ultra Lite", price: 100 },
    { match: /^(paid|api(\s+key)?)$/, name: "API", price: "api" },
  ],
  grok: [
    { match: /^free$/, name: "Free", price: 0 },
    { match: /^supergrok$/, name: "SuperGrok", price: 30 },
    { match: /^supergrok\s+heavy$/, name: "SuperGrok Heavy", price: 300 },
    { match: /^api(\s+key)?$/, name: "API", price: "api" },
  ],
};

const PROVIDER_ALIASES: Readonly<Record<string, PlanProvider>> = {
  claude: "claude",
  anthropic: "claude",
  codex: "chatgpt",
  chatgpt: "chatgpt",
  openai: "chatgpt",
  gemini: "gemini",
  "gemini-cli": "gemini",
  "ai-studio": "gemini",
  aistudio: "gemini",
  vertex: "gemini",
  antigravity: "gemini",
  xai: "grok",
  grok: "grok",
};

export function planProvider(provider: string): PlanProvider | undefined {
  const own = provider.slice(provider.lastIndexOf("/") + 1).toLowerCase();
  return Object.hasOwn(PROVIDER_ALIASES, own) ? PROVIDER_ALIASES[own] : undefined;
}

const SERVICE: Readonly<Record<PlanProvider, string>> = {
  claude: "Claude",
  chatgpt: "ChatGPT",
  gemini: "Gemini",
  grok: "Grok",
};

export interface PlanLook {
  name: string;
  step?: TierStep;
  about?: string;
}

const normal = (plan: string) => plan.trim().toLowerCase().replace(/\s+/g, " ");

export function planAbout(input: { service?: string; plan: string; price: PlanPrice | TierStep }): string {
  const { service, plan, price } = input;
  const vars: Record<string, string> = service ? { service, plan } : { plan };
  if (price === "api") return t(service ? "apiOf" : "api", vars);
  if (price === "free" || price === 0) return t(service ? "freeOf" : "free", vars);
  return t(service ? "paidOf" : "paid", { ...vars, price: dollars(price) });
}

export const dollars = (amount: number | string): string => t("dollars", { amount });

function looked(args: {
  name: string;
  price?: PlanPrice;
  told?: TierStep;
  own?: PlanProvider;
  pro?: ProUsage;
}): PlanLook {
  const { name, price, told, own, pro } = args;
  const guessed = price === undefined ? undefined : priceStep(price);
  const step = told ?? guessed;
  if (step === undefined) return { name };
  const shown = price !== undefined && guessed === step ? price : step;
  const plain = planAbout({ service: own && SERVICE[own], plan: name, price: shown });
  const about = pro ? t("usage", { about: plain, times: pro.times }) : plain;
  return { name, step, about };
}

export function planLook(input: {
  provider: string;
  plan: string;
  price?: PlanPrice;
  tier?: string;
}): PlanLook {
  const plan = normal(input.plan);
  const own = planProvider(input.provider);
  const told = isTierStep(input.tier) ? input.tier : undefined;
  const toldPrice =
    input.tier !== undefined && BETWEEN_STEPS.includes(input.tier) ? Number(input.tier) : undefined;
  const known = (own ? PLANS[own] : ANY_PLAN).find((p) => p.match.test(plan));
  if (known) return looked({ name: known.name, price: known.price, told, own, pro: known.pro });
  return looked({ name: input.plan.trim(), price: input.price ?? toldPrice, told, own });
}

function priceStep(price: PlanPrice): TierStep | undefined {
  return price === "api" ? "api" : stepForPrice(price);
}
