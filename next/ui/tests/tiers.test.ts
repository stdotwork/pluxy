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
  const cases: [provider: string, plan: string, name: string, step: TierStep][] = [
    ["pluxy/claude", "Free", "Free", "free"],
    ["pluxy/claude", "Pro", "Pro", "20"],
    ["pluxy/claude", "Max", "Max", "100"],
    ["pluxy/claude", "Max 5x", "Max 5x", "100"],
    ["pluxy/claude", "max  20x", "Max 20x", "200"],
    ["pluxy/claude", "Team", "Team", "30"],
    ["pluxy/claude", "API", "API", "api"],
    ["pluxy/codex", "free", "Free", "free"],
    ["pluxy/codex", "plus", "Plus", "20"],
    ["pluxy/codex", "pro", "Pro", "200"],
    ["pluxy/codex", "Pro 100", "Pro", "100"],
    ["pluxy/codex", "team", "Team", "30"],
    ["pluxy/codex", "API", "API", "api"],
    ["pluxy/gemini", "free", "Free", "free"],
    ["pluxy/gemini", "paid", "API", "api"],
    ["pluxy/gemini", "API", "API", "api"],
  ];
  for (const [provider, plan, name, step] of cases) {
    test(`${provider} "${plan}" shows ${name} on step ${step}`, () => {
      expect(planLook({ provider, plan })).toEqual({ name, step });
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
    });
    expect(planLook({ provider: "pluxy/kimi", plan: "Moderato", price: 19 })).toEqual({
      name: "Moderato",
      step: "20",
    });
    expect(planLook({ provider: "pluxy/xai", plan: "SuperGrok" })).toEqual({ name: "SuperGrok" });
    expect(planLook({ provider: "pluxy/xai", plan: "Pay as you go", price: "api" })).toEqual({
      name: "Pay as you go",
      step: "api",
    });
  });

  test("a plan name from one provider does not borrow another provider's step", () => {
    expect(planLook({ provider: "pluxy/gemini", plan: "Pro" })).toEqual({ name: "Pro" });
    expect(planLook({ provider: "pluxy/claude", plan: "Plus" })).toEqual({ name: "Plus" });
  });
});
