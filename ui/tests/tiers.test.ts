import { describe, expect, test } from "bun:test";
import { planLook, stepForPrice, TIER_STEPS, type TierStep } from "../kit/base/tiers";

describe("the price ladder", () => {
  test("each step's own price lands on it", () => {
    expect([500, 200, 100, 80, 50, 30, 20, 10, 3, 0].map((price) => [price, stepForPrice(price)])).toEqual([
      [500, "500"],
      [200, "200"],
      [100, "100"],
      [80, "80"],
      [50, "50"],
      [30, "30"],
      [20, "20"],
      [10, "10"],
      [3, "3"],
      [0, "free"],
    ]);
  });

  test("a price between steps rounds to the nearest, and a tie goes up", () => {
    expect(stepForPrice(17)).toBe("20");
    expect(stepForPrice(24)).toBe("20");
    expect(stepForPrice(25)).toBe("30");
    expect(stepForPrice(64)).toBe("50");
    expect(stepForPrice(66)).toBe("80");
    expect(stepForPrice(150)).toBe("200");
    expect(stepForPrice(140)).toBe("100");
    expect(stepForPrice(6)).toBe("3");
    expect(stepForPrice(7)).toBe("10");
    expect(stepForPrice(1)).toBe("free");
    expect(stepForPrice(1.5)).toBe("3");
    expect(stepForPrice(2000)).toBe("500");
  });

  test("a price that is not a price has no step", () => {
    expect(stepForPrice(-5)).toBeUndefined();
    expect(stepForPrice(Number.NaN)).toBeUndefined();
    expect(stepForPrice(Number.POSITIVE_INFINITY)).toBeUndefined();
  });

  test("the steps run from fanciest to grey", () => {
    expect(TIER_STEPS).toEqual(["500", "200", "api", "100", "80", "50", "30", "20", "10", "3", "free"]);
  });
});

describe("a plan's look from its provider and name", () => {
  const cases: [provider: string, plan: string, name: string, step: TierStep, about: string][] = [
    ["pluxy/claude", "Free", "Free", "free", "Claude Free: a free plan"],
    ["pluxy/claude", "Pro", "Pro", "20", "Claude Pro: a subscription of about US$20 a month"],
    [
      "pluxy/claude",
      "Max",
      "Max",
      "100",
      "Claude Max: a subscription of about US$100 a month, with 5 times Pro's usage",
    ],
    [
      "pluxy/claude",
      "Max 5x",
      "Max",
      "100",
      "Claude Max: a subscription of about US$100 a month, with 5 times Pro's usage",
    ],
    [
      "pluxy/claude",
      "max_5x",
      "Max",
      "100",
      "Claude Max: a subscription of about US$100 a month, with 5 times Pro's usage",
    ],
    [
      "pluxy/claude",
      "Claude Max 5x",
      "Max",
      "100",
      "Claude Max: a subscription of about US$100 a month, with 5 times Pro's usage",
    ],
    [
      "pluxy/claude",
      "max  20x",
      "Ultra",
      "200",
      "Claude Ultra: a subscription of about US$200 a month, with 20 times Pro's usage",
    ],
    [
      "pluxy/claude",
      "Max 20x",
      "Ultra",
      "200",
      "Claude Ultra: a subscription of about US$200 a month, with 20 times Pro's usage",
    ],
    [
      "pluxy/claude",
      "max_20x",
      "Ultra",
      "200",
      "Claude Ultra: a subscription of about US$200 a month, with 20 times Pro's usage",
    ],
    [
      "pluxy/claude",
      "Ultra",
      "Ultra",
      "200",
      "Claude Ultra: a subscription of about US$200 a month, with 20 times Pro's usage",
    ],
    ["pluxy/claude", "Team", "Team", "30", "Claude Team: a subscription of about US$30 a month"],
    ["pluxy/claude", "API", "API", "api", "Claude API: paid per use, with an API key"],
    ["pluxy/codex", "free", "Free", "free", "ChatGPT Free: a free plan"],
    ["pluxy/codex", "plus", "Plus", "20", "ChatGPT Plus: a subscription of about US$20 a month"],
    ["pluxy/codex", "pro", "Pro", "200", "ChatGPT Pro: a subscription of about US$200 a month"],
    ["pluxy/codex", "Pro 100", "Pro", "100", "ChatGPT Pro: a subscription of about US$100 a month"],
    ["pluxy/codex", "prolite", "Pro Lite", "100", "ChatGPT Pro Lite: a subscription of about US$100 a month"],
    ["pluxy/codex", "promax", "Pro Max", "500", "ChatGPT Pro Max: a subscription of about US$500 a month"],
    ["pluxy/codex", "go", "Go", "10", "ChatGPT Go: a subscription of about US$8 a month"],
    ["pluxy/codex", "free_workspace", "Free", "free", "ChatGPT Free: a free plan"],
    ["pluxy/codex", "guest", "Free", "free", "ChatGPT Free: a free plan"],
    ["pluxy/codex", "business", "Business", "30", "ChatGPT Business: a subscription of about US$30 a month"],
    [
      "pluxy/codex",
      "self_serve_business_usage_based",
      "Business",
      "30",
      "ChatGPT Business: a subscription of about US$30 a month",
    ],
    ["pluxy/codex", "team", "Team", "30", "ChatGPT Team: a subscription of about US$30 a month"],
    ["pluxy/codex", "API", "API", "api", "ChatGPT API: paid per use, with an API key"],
    ["pluxy/gemini", "free", "Free", "free", "Gemini Free: a free plan"],
    ["pluxy/gemini", "paid", "API", "api", "Gemini API: paid per use, with an API key"],
    ["pluxy/gemini", "API", "API", "api", "Gemini API: paid per use, with an API key"],
    ["pluxy/antigravity", "Free", "Free", "free", "Gemini Free: a free plan"],
    ["pluxy/antigravity", "Pro", "Pro", "20", "Gemini Pro: a subscription of about US$20 a month"],
    [
      "pluxy/antigravity",
      "Ultra Lite",
      "Ultra Lite",
      "100",
      "Gemini Ultra Lite: a subscription of about US$100 a month",
    ],
    ["pluxy/antigravity", "Ultra", "Ultra", "200", "Gemini Ultra: a subscription of about US$200 a month"],
  ];
  for (const [provider, plan, name, step, about] of cases) {
    test(`${provider} "${plan}" shows ${name} on step ${step}`, () => {
      expect(planLook({ provider, plan })).toEqual({ name, step, about });
    });
  }

  test("the pill never shows a price", () => {
    for (const [provider, plan] of cases)
      expect(planLook({ provider, plan }).name).not.toMatch(/\$|\d+\s*\/|USD|AUD/);
  });

  test("an unknown plan takes its step from a known price, and has none without one", () => {
    expect(planLook({ provider: "pluxy/claude", plan: "Enterprise" })).toEqual({ name: "Enterprise" });
    expect(planLook({ provider: "pluxy/claude", plan: "Enterprise", price: 60 })).toEqual({
      name: "Enterprise",
      step: "50",
      about: "Claude Enterprise: a subscription of about US$60 a month",
    });
    expect(planLook({ provider: "pluxy/kimi", plan: "Moderato", price: 19 })).toEqual({
      name: "Moderato",
      step: "20",
      about: "Moderato: a subscription of about US$19 a month",
    });
    expect(planLook({ provider: "pluxy/xai", plan: "Premium+" })).toEqual({ name: "Premium+" });
    expect(planLook({ provider: "pluxy/xai", plan: "Pay as you go", price: "api" })).toEqual({
      name: "Pay as you go",
      step: "api",
      about: "Grok Pay as you go: paid per use, with an API key",
    });
  });

  test("a plan name from one provider does not borrow another provider's step", () => {
    expect(planLook({ provider: "pluxy/gemini", plan: "Plus" })).toEqual({ name: "Plus" });
    expect(planLook({ provider: "pluxy/claude", plan: "Plus" })).toEqual({ name: "Plus" });
  });
});

describe("a plan's step from core and its explanation", () => {
  test("core's tier wins over the step guessed from the name or the price", () => {
    expect(planLook({ provider: "pluxy/claude", plan: "Pro", tier: "200" })).toEqual({
      name: "Pro",
      step: "200",
      about: "Claude Pro: a subscription of about US$200 a month",
    });
    expect(planLook({ provider: "pluxy/claude", plan: "Enterprise", price: 60, tier: "500" })).toEqual({
      name: "Enterprise",
      step: "500",
      about: "Claude Enterprise: a subscription of about US$500 a month",
    });
    expect(planLook({ provider: "pluxy/kimi", plan: "Moderato", tier: "api" })).toEqual({
      name: "Moderato",
      step: "api",
      about: "Moderato: paid per use, with an API key",
    });
    expect(planLook({ provider: "pluxy/codex", plan: "plus", tier: "free" })).toEqual({
      name: "Plus",
      step: "free",
      about: "ChatGPT Plus: a free plan",
    });
  });

  test("a tier that is not on the ladder is ignored", () => {
    expect(planLook({ provider: "pluxy/claude", plan: "Pro", tier: "999" })).toEqual({
      name: "Pro",
      step: "20",
      about: "Claude Pro: a subscription of about US$20 a month",
    });
    expect(planLook({ provider: "pluxy/kimi", plan: "Moderato", tier: "999" })).toEqual({
      name: "Moderato",
    });
  });

  test("a paid, an API and a free plan are explained without a service name when the service is unknown", () => {
    expect(planLook({ provider: "acme/other", plan: "Gold", price: 80 }).about).toBe(
      "Gold: a subscription of about US$80 a month",
    );
    expect(planLook({ provider: "acme/other", plan: "api key" })).toEqual({
      name: "API",
      step: "api",
      about: "API: paid per use, with an API key",
    });
    expect(planLook({ provider: "acme/other", plan: "paid" })).toEqual({
      name: "API",
      step: "api",
      about: "API: paid per use, with an API key",
    });
    expect(planLook({ provider: "acme/other", plan: "free" })).toEqual({
      name: "Free",
      step: "free",
      about: "Free: a free plan",
    });
  });

  test("Claude Ultra, ChatGPT Pro 500, Gemini's plans and the SuperGrok plans have their steps", () => {
    const looks = [
      ["pluxy/claude", "Ultra"],
      ["pluxy/codex", "pro 500"],
      ["pluxy/gemini", "Google AI Ultra"],
      ["pluxy/gemini", "Pro"],
      ["pluxy/xai", "SuperGrok"],
      ["pluxy/xai", "SuperGrok Heavy"],
    ].map(([provider = "", plan = ""]) => planLook({ provider, plan }));
    expect(looks).toEqual([
      {
        name: "Ultra",
        step: "200",
        about: "Claude Ultra: a subscription of about US$200 a month, with 20 times Pro's usage",
      },
      { name: "Pro", step: "500", about: "ChatGPT Pro: a subscription of about US$500 a month" },
      { name: "Ultra", step: "200", about: "Gemini Ultra: a subscription of about US$200 a month" },
      { name: "Pro", step: "20", about: "Gemini Pro: a subscription of about US$20 a month" },
      { name: "SuperGrok", step: "30", about: "Grok SuperGrok: a subscription of about US$30 a month" },
      {
        name: "SuperGrok Heavy",
        step: "200",
        about: "Grok SuperGrok Heavy: a subscription of about US$300 a month",
      },
    ]);
  });
});

test("a price tier core names that has no step of its own takes the nearest step and keeps its price", () => {
  const look = (provider: string, plan: string, tier: string) => planLook({ provider, plan, tier });
  expect(look("pluxy/meta", "Everyday Usage", "5")).toEqual({
    name: "Everyday Usage",
    step: "3",
    about: "Everyday Usage: a subscription of about US$5 a month",
  });
  expect(look("pluxy/meta", "High Usage", "15")).toEqual({
    name: "High Usage",
    step: "20",
    about: "High Usage: a subscription of about US$15 a month",
  });
  expect(look("pluxy/codex", "go", "8")).toEqual({
    name: "Go",
    step: "10",
    about: "ChatGPT Go: a subscription of about US$8 a month",
  });
  expect(look("pluxy/antigravity", "Plus", "5")).toEqual({
    name: "Plus",
    step: "3",
    about: "Gemini Plus: a subscription of about US$5 a month",
  });
});

test("the explanation keeps a plan's own price when core's tier agrees, and takes the tier when it does not", () => {
  expect(planLook({ provider: "pluxy/xai", plan: "SuperGrok Heavy", tier: "200" }).about).toBe(
    "Grok SuperGrok Heavy: a subscription of about US$300 a month",
  );
  expect(planLook({ provider: "pluxy/xai", plan: "SuperGrok Heavy", tier: "100" })).toEqual({
    name: "SuperGrok Heavy",
    step: "100",
    about: "Grok SuperGrok Heavy: a subscription of about US$100 a month",
  });
});
