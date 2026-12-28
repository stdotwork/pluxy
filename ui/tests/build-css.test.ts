import { expect, test } from "bun:test";
import { dedupeSelectors } from "../perf/selectors";

const layer = (rules: string) => `@layer kit{${rules}}`;
const webkit = ".row:-webkit-any(.a,.b){display:grid}";
const moz = ".row:-moz-any(.a,.b){display:grid}";
const standard = ".row:is(.a,.b){display:grid}";
const triple = webkit + moz + standard;

test("the panel keeps one standard rule for each adjacent set of identical :is() rules", () => {
  expect(dedupeSelectors(layer(triple + triple))).toBe(layer(standard + standard));
});

test("the panel keeps incomplete sets, different rules and type selectors", () => {
  for (const rules of [
    webkit + moz,
    webkit + standard,
    webkit + moz + standard.replace("grid", "flex"),
    webkit + moz.replace(".row", ".card") + standard,
    `${webkit}${moz}.other{display:flex}${standard}`,
    triple.replaceAll(".a,.b", "a,button"),
  ])
    expect(dedupeSelectors(layer(rules))).toBe(layer(rules));
});
