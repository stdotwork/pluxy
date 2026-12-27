import type { ModelPrice } from "../api/settings";

export const MAX_RATE = 1_000_000;

export interface PriceForm {
  model: string;
  input: string;
  output: string;
  cache_read: string;
  cache_write: string;
  cache_write_1h: string;
  reasoning: string;
}

export const EMPTY_PRICE_FORM: PriceForm = {
  model: "",
  input: "",
  output: "",
  cache_read: "",
  cache_write: "",
  cache_write_1h: "",
  reasoning: "",
};

export type PriceField = keyof PriceForm;

export type ParsedPrice = { ok: true; model: string; price: ModelPrice } | { ok: false; field: PriceField };

const rate = (text: string): number | undefined | null => {
  const s = text.trim();
  if (s === "") return undefined;
  const n = Number(s);
  return Number.isFinite(n) && n >= 0 && n <= MAX_RATE ? n : null;
};

export function parsePriceForm(form: PriceForm): ParsedPrice {
  const model = form.model.trim();
  if (model === "") return { ok: false, field: "model" };
  const input = rate(form.input);
  if (input === undefined || input === null) return { ok: false, field: "input" };
  const output = rate(form.output);
  if (output === undefined || output === null) return { ok: false, field: "output" };
  const read = rate(form.cache_read);
  if (read === null) return { ok: false, field: "cache_read" };
  const write = rate(form.cache_write);
  if (write === null) return { ok: false, field: "cache_write" };
  const hour = rate(form.cache_write_1h);
  if (hour === null) return { ok: false, field: "cache_write_1h" };
  const thinking = rate(form.reasoning);
  if (thinking === null) return { ok: false, field: "reasoning" };
  return {
    ok: true,
    model,
    price: {
      input,
      output,
      ...(read === undefined ? {} : { cache_read: read }),
      ...(write === undefined ? {} : { cache_write: write }),
      ...(hour === undefined ? {} : { cache_write_1h: hour }),
      ...(thinking === undefined ? {} : { reasoning: thinking }),
    },
  };
}

const key = (model: string) =>
  model
    .trim()
    .toLowerCase()
    .replace(/^models\//, "");

export function missingPrices(prices: Record<string, ModelPrice>, models: readonly string[]) {
  const priced = new Set(Object.keys(prices).map(key));
  return models.filter((model) => !priced.has(key(model)));
}

export function withPrice(
  prices: Record<string, ModelPrice>,
  model: string,
  price: ModelPrice,
): Record<string, ModelPrice> {
  const kept = Object.entries(prices).filter(([name]) => key(name) !== key(model));
  return Object.fromEntries([...kept, [model, price]]);
}

export function withoutPrice(prices: Record<string, ModelPrice>, model: string): Record<string, ModelPrice> {
  return Object.fromEntries(Object.entries(prices).filter(([name]) => name !== model));
}

export function formFor(model: string, price?: ModelPrice): PriceForm {
  return {
    model,
    input: price ? String(price.input) : "",
    output: price ? String(price.output) : "",
    cache_read: price?.cache_read === undefined ? "" : String(price.cache_read),
    cache_write: price?.cache_write === undefined ? "" : String(price.cache_write),
    cache_write_1h: price?.cache_write_1h === undefined ? "" : String(price.cache_write_1h),
    reasoning: price?.reasoning === undefined ? "" : String(price.reasoning),
  };
}
