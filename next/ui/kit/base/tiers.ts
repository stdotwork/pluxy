export const TIER_STEPS = ["500", "200", "api", "100", "80", "50", "30", "20", "10", "3", "free"] as const;

export type TierStep = (typeof TIER_STEPS)[number];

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

interface KnownPlan {
  match: RegExp;
  name: string;
  price: PlanPrice;
}

export type PlanProvider = "claude" | "chatgpt" | "gemini";

const PLANS: Readonly<Record<PlanProvider, readonly KnownPlan[]>> = {
  claude: [
    { match: /^(claude\s+)?free$/, name: "Free", price: 0 },
    { match: /^(claude\s+)?pro$/, name: "Pro", price: 20 },
    { match: /^(claude\s+)?max$/, name: "Max", price: 100 },
    { match: /^(claude\s+)?max\s*5x$/, name: "Max 5x", price: 100 },
    { match: /^(claude\s+)?max\s*20x$/, name: "Max 20x", price: 200 },
    { match: /^(claude\s+)?team$/, name: "Team", price: 30 },
    { match: /^api(\s+key)?$/, name: "API", price: "api" },
  ],
  chatgpt: [
    { match: /^(chatgpt\s+)?free$/, name: "Free", price: 0 },
    { match: /^(chatgpt\s+)?plus$/, name: "Plus", price: 20 },
    { match: /^(chatgpt\s+)?pro\s*100$/, name: "Pro", price: 100 },
    { match: /^(chatgpt\s+)?pro(\s*200)?$/, name: "Pro", price: 200 },
    { match: /^(chatgpt\s+)?team$/, name: "Team", price: 30 },
    { match: /^api(\s+key)?$/, name: "API", price: "api" },
  ],
  gemini: [
    { match: /^free$/, name: "Free", price: 0 },
    { match: /^(paid|api(\s+key)?)$/, name: "API", price: "api" },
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
};

export function planProvider(provider: string): PlanProvider | undefined {
  const own = provider.slice(provider.lastIndexOf("/") + 1).toLowerCase();
  return Object.hasOwn(PROVIDER_ALIASES, own) ? PROVIDER_ALIASES[own] : undefined;
}

export interface PlanLook {
  name: string;
  step?: TierStep;
}

const normal = (plan: string) => plan.trim().toLowerCase().replace(/\s+/g, " ");

export function planLook(input: { provider: string; plan: string; price?: PlanPrice }): PlanLook {
  const plan = normal(input.plan);
  const own = planProvider(input.provider);
  const known = own ? PLANS[own].find((p) => p.match.test(plan)) : undefined;
  if (known) return { name: known.name, step: priceStep(known.price) };
  const name = input.plan.trim();
  if (input.price === undefined) return { name };
  return { name, step: priceStep(input.price) };
}

function priceStep(price: PlanPrice): TierStep | undefined {
  return price === "api" ? "api" : stepForPrice(price);
}
