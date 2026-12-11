import { useEffect, useId, useState } from "preact/hooks";
import { problem } from "../api";
import type { CoreSettings, ModelPrice } from "../api/settings";
import { exactMoney } from "../parts/cost";
import { strings } from "../strings";
import { Button, Notice, useKit } from "../ui";
import { changeSettingGuarded } from "./settingsWrite.rules";
import {
  EMPTY_PRICE_FORM,
  formFor,
  type PriceField,
  type PriceForm,
  parsePriceForm,
  withoutPrice,
  withPrice,
} from "./usagePrices.rules";

const t = strings("usage.prices", {
  title: "Prices you set",
  about:
    "A model pluxy has no price for shows no cost. Enter what it costs, in US dollars per million tokens: requests sent from now on are priced with it, and requests already recorded keep the cost they have.",
  loading: "Reading your prices…",
  loadFailed: "Could not read your prices.",
  model: "Model",
  input: "Input",
  output: "Output",
  cacheRead: "Cached input",
  cacheWrite: "Cache writes",
  thinking: "Thinking output",
  optional: "optional",
  save: "Save price",
  edit: "Edit",
  editLabel: "Edit the price of {model}",
  remove: "Remove",
  removeLabel: "Remove the price of {model}",
  none: "You have not set a price for any model.",
  needModel: "Enter the model's name as Usage shows it.",
  needRate: "{field} must be a number from 0 to 1,000,000.",
  saved: "Saved. Requests to {model} from now on are priced.",
  rates: "{input} in, {output} out per million tokens",
  ratesMore: "{input} in, {output} out, {more} per million tokens",
  cached: "{rate} cached",
  written: "{rate} cache writes",
  thought: "{rate} thinking",
  changedElsewhere:
    "Your prices changed somewhere else while you were editing. They are shown as they are now; enter yours again.",
});

const FIELD_NAME: Record<Exclude<PriceField, "model">, string> = {
  input: t("input"),
  output: t("output"),
  cache_read: t("cacheRead"),
  cache_write: t("cacheWrite"),
  reasoning: t("thinking"),
};

const ratesText = (p: ModelPrice) => {
  const more = [
    p.cache_read === undefined ? "" : t("cached", { rate: exactMoney(p.cache_read) }),
    p.cache_write === undefined ? "" : t("written", { rate: exactMoney(p.cache_write) }),
    p.reasoning === undefined ? "" : t("thought", { rate: exactMoney(p.reasoning) }),
  ].filter(Boolean);
  const input = exactMoney(p.input);
  const output = exactMoney(p.output);
  return more.length
    ? t("ratesMore", { input, output, more: more.join(", ") })
    : t("rates", { input, output });
};

type Prices = CoreSettings["models"]["prices"];

export function UsagePrices(props: { unpriced: readonly string[]; onSaved: () => void }) {
  const { api, unauthorized } = useKit();
  const [settings, setSettings] = useState<CoreSettings>();
  const [loadError, setLoadError] = useState<string>();
  const [form, setForm] = useState<PriceForm>(EMPTY_PRICE_FORM);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<string>();
  const [saving, setSaving] = useState(false);
  const list = useId();
  const prices = settings?.models.prices ?? (settings ? {} : undefined);

  useEffect(() => {
    let live = true;
    void api.coreSettings().then((r) => {
      if (!live) return;
      if (r.status === 401) return unauthorized();
      const why = problem(r);
      if (why === undefined && r.body) setSettings(r.body);
      else setLoadError(why ?? t("loadFailed"));
    });
    return () => {
      live = false;
    };
  }, [api, unauthorized]);

  const write = async (next: Prices, said?: string): Promise<boolean> => {
    setSaving(true);
    setError(undefined);
    setDone(undefined);
    const { reply: r, fresh } = await changeSettingGuarded(api, settings, "models.prices", next, {
      changedElsewhere: t("changedElsewhere"),
    });
    setSaving(false);
    if (fresh) setSettings(fresh);
    if (r.status === 401) {
      unauthorized();
      return false;
    }
    const why = problem(r);
    if (why !== undefined || !r.body) {
      setError(why ?? t("loadFailed"));
      return false;
    }
    setSettings(r.body);
    setDone(said);
    props.onSaved();
    return true;
  };

  const save = async () => {
    const parsed = parsePriceForm(form);
    if (!parsed.ok) {
      return setError(
        parsed.field === "model"
          ? t("needModel")
          : t("needRate", { field: FIELD_NAME[parsed.field as Exclude<PriceField, "model">] }),
      );
    }
    if (
      await write(withPrice(prices ?? {}, parsed.model, parsed.price), t("saved", { model: parsed.model }))
    ) {
      setForm(EMPTY_PRICE_FORM);
    }
  };

  if (loadError) return <Notice tone="danger">{loadError}</Notice>;
  if (!prices) return <p class="usage-unpriced">{t("loading")}</p>;
  const entries = Object.entries(prices).sort(([a], [b]) => a.localeCompare(b));
  const field = (name: PriceField, label: string, optional: boolean) => (
    <label class="usage-price-field">
      <span>
        {label}
        {optional && <span class="usage-price-optional"> ({t("optional")})</span>}
      </span>
      <input
        type={name === "model" ? "text" : "number"}
        data-slot="input"
        class={name === "model" ? "mono" : undefined}
        list={name === "model" ? list : undefined}
        min={name === "model" ? undefined : 0}
        step={name === "model" ? undefined : "any"}
        spellcheck={false}
        value={form[name]}
        onInput={(e) => setForm({ ...form, [name]: e.currentTarget.value })}
      />
    </label>
  );
  return (
    <section class="usage-prices" data-part="usage-prices" aria-label={t("title")}>
      <h2>{t("title")}</h2>
      <p class="usage-unpriced">{t("about")}</p>
      {entries.length === 0 ? (
        <p class="usage-unpriced">{t("none")}</p>
      ) : (
        <ul class="usage-price-list" data-part="usage-price-list">
          {entries.map(([model, price]) => (
            <li key={model}>
              <span class="mono">{model}</span>
              <span class="usage-unpriced">{ratesText(price)}</span>
              <Button
                variant="ghost"
                label={t("editLabel", { model })}
                onClick={() => setForm(formFor(model, price))}
              >
                {t("edit")}
              </Button>
              <Button
                variant="ghost"
                label={t("removeLabel", { model })}
                disabled={saving}
                onClick={() => void write(withoutPrice(prices, model))}
              >
                {t("remove")}
              </Button>
            </li>
          ))}
        </ul>
      )}
      <datalist id={list}>
        {props.unpriced.map((name) => (
          <option key={name} value={name} />
        ))}
      </datalist>
      <div class="usage-price-form" data-part="usage-price-form">
        {field("model", t("model"), false)}
        {field("input", t("input"), false)}
        {field("output", t("output"), false)}
        {field("cache_read", t("cacheRead"), true)}
        {field("cache_write", t("cacheWrite"), true)}
        {field("reasoning", t("thinking"), true)}
        <Button variant="primary" busy={saving} onClick={() => void save()}>
          {t("save")}
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {done && (
        <p class="usage-unpriced" role="status">
          {done}
        </p>
      )}
    </section>
  );
}
