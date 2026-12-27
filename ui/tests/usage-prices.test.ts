import { expect, test } from "bun:test";
import {
  EMPTY_PRICE_FORM,
  formFor,
  missingPrices,
  parsePriceForm,
  withoutPrice,
  withPrice,
} from "../kit/pages/usagePrices.rules";

const form = (fields: Partial<typeof EMPTY_PRICE_FORM>) => ({ ...EMPTY_PRICE_FORM, ...fields });

test("a price needs a model name and an input and output rate", () => {
  expect(parsePriceForm(form({ input: "1", output: "2" }))).toEqual({ ok: false, field: "model" });
  expect(parsePriceForm(form({ model: "m", output: "2" }))).toEqual({ ok: false, field: "input" });
  expect(parsePriceForm(form({ model: "m", input: "1" }))).toEqual({ ok: false, field: "output" });
});

test("a rate is a number from 0 to 1,000,000", () => {
  for (const bad of ["-1", "abc", "1000001", "Infinity"]) {
    expect(parsePriceForm(form({ model: "m", input: bad, output: "2" }))).toEqual({
      ok: false,
      field: "input",
    });
  }
  expect(parsePriceForm(form({ model: "m", input: "1", output: "2", cache_read: "x" }))).toEqual({
    ok: false,
    field: "cache_read",
  });
  expect(parsePriceForm(form({ model: "m", input: "1", output: "2", cache_write: "-0.1" }))).toEqual({
    ok: false,
    field: "cache_write",
  });
  expect(parsePriceForm(form({ model: "m", input: "0", output: "1000000" }))).toEqual({
    ok: true,
    model: "m",
    price: { input: 0, output: 1_000_000 },
  });
});

test("the optional rates are left out when blank and kept when given", () => {
  expect(parsePriceForm(form({ model: " my-model ", input: "2", output: "8", cache_read: "0.5" }))).toEqual({
    ok: true,
    model: "my-model",
    price: { input: 2, output: 8, cache_read: 0.5 },
  });
});

test("setting a price replaces the entry for the same model in any letter case", () => {
  const prices = { "GPT-4o": { input: 1, output: 2 }, other: { input: 3, output: 4 } };
  expect(withPrice(prices, "gpt-4o", { input: 5, output: 6 })).toEqual({
    other: { input: 3, output: 4 },
    "gpt-4o": { input: 5, output: 6 },
  });
  expect(withoutPrice(prices, "GPT-4o")).toEqual({ other: { input: 3, output: 4 } });
});

test("a saved price covers historical model names with different case, spacing or models/ prefix", () => {
  const prices = { "models/Foo": { input: 1, output: 2 }, " BAR ": { input: 0, output: 0 } };
  expect(missingPrices(prices, ["foo", " Models/Bar ", "other/foo", "Unpriced"])).toEqual([
    "other/foo",
    "Unpriced",
  ]);
});

test("a thinking rate goes through the form and back", () => {
  const form = formFor("m", { input: 2, output: 8, reasoning: 12 });
  expect(form.reasoning).toBe("12");
  expect(parsePriceForm(form)).toEqual({
    ok: true,
    model: "m",
    price: { input: 2, output: 8, reasoning: 12 },
  });
  expect(parsePriceForm({ ...form, reasoning: "x" })).toEqual({ ok: false, field: "reasoning" });
});

test("editing a price fills the form with its rates", () => {
  expect(formFor("m", { input: 2, output: 8, cache_write: 2.5 })).toEqual({
    model: "m",
    input: "2",
    output: "8",
    cache_read: "",
    cache_write: "2.5",
    cache_write_1h: "",
    reasoning: "",
  });
});
